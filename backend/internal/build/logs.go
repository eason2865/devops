package build

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"devops/internal/api"
	"github.com/jackc/pgx/v5"
)

const (
	stageTailBytes = 16 << 10
	liveLogBytes   = 17 << 10
	// A Job uploads at most this many bytes per task after finishing.
	finalLogBytes = 128 << 10
)

type stageLog struct {
	Stage     string    `json:"stage"`
	Content   string    `json:"content"`
	Truncated bool      `json:"truncated"`
	Extended  bool      `json:"extended"`
	Complete  bool      `json:"complete"`
	Updated   time.Time `json:"updated_at"`
}

type runLog struct {
	Status string     `json:"status"`
	Items  []stageLog `json:"items"`
}

func logs(r *http.Request, tx pgx.Tx, actor api.Actor) (any, error) {
	id, _, _, err := authorize(r, tx, actor)
	if err != nil {
		return nil, err
	}
	views, supplied := r.URL.Query()["view"]
	if supplied && (len(views) != 1 || views[0] != "retained") {
		return nil, api.Fail(400, "invalid_view", "日志视图无效")
	}
	// One snapshot of the run and only its current attempt, in pipeline order.
	// A run predating log capture still has a status and an empty item list.
	var result runLog
	err = tx.QueryRow(r.Context(), `SELECT b.status, coalesce(jsonb_agg(jsonb_build_object(
		'stage',l.stage,'content',CASE WHEN $3 THEN coalesce(l.retained_prefix,'') || l.content ELSE l.content END,
        'extended',NOT $3 AND l.retained_prefix IS NOT NULL,
        'truncated',CASE WHEN $3 AND l.retained_prefix IS NOT NULL THEN l.earlier_truncated ELSE l.truncated END,
		'complete',l.complete,'updated_at',l.updated_at)
		ORDER BY array_position(array_prepend('prepare',array_append(b.stages,'archive')),l.stage)) FILTER (WHERE l.stage IS NOT NULL),'[]'::jsonb)
		FROM build_run b LEFT JOIN build_run_log l ON
			(l.project_id,l.run_id,l.attempt)=(b.project_id,b.id,b.attempt)
		WHERE b.project_id=$1 AND b.id=$2 GROUP BY b.id`, id, r.PathValue("run_id"), supplied).
		Scan(&result.Status, &result.Items)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, api.Fail(404, "not_found", "运行不存在或不可见")
	}
	return result, err
}

var terminalCodes = regexp.MustCompile(`\x1b\[[0-?]*[ -/]*[@-~]|[\x00-\x08\x0b-\x1f\x7f-\x9f\x{202a}-\x{202e}\x{2066}-\x{2069}]`)
var logCredentials = regexp.MustCompile(`(?i)pat_[a-z0-9_-]{43}|bearer[ \t]+[^\s]+`)

// Keep the display text valid for PostgreSQL and browsers. Mask known credentials
// before taking a byte-limited tail so the cutoff does not split a secret.
func (c *controller) displayLog(key jobKey, attempt int, data []byte) string {
	text := strings.ToValidUTF8(string(data), "�")
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = terminalCodes.ReplaceAllString(strings.ReplaceAll(text, "\r", "\n"), "")
	if c.secret != "" {
		text = strings.NewReplacer(c.secret, "[redacted]", c.token(key, attempt), "[redacted]").Replace(text)
	}
	return logCredentials.ReplaceAllString(text, "[redacted]")
}

func logTail(text string, limit int) string {
	start := max(0, len(text)-limit)
	for start < len(text) && !utf8.RuneStart(text[start]) {
		start++
	}
	return text[start:]
}

func (c *controller) logParts(key jobKey, attempt int, content []byte, complete bool) (string, bool, string, bool) {
	sanitized := c.displayLog(key, attempt, content)
	uploadLimit := liveLogBytes
	if complete {
		uploadLimit = finalLogBytes
	}
	// The Job sends a rolling buffer. If it is full, the first bytes may be
	// part of a credential. Never expose that boundary, even after sanitization.
	cut := len(content) >= uploadLimit
	if cut {
		sanitized = logTail(sanitized, max(0, len(sanitized)-1024))
	}
	tail := logTail(sanitized, stageTailBytes)
	truncated := cut || len(tail) < len(sanitized)
	if !complete || len(sanitized) == len(tail) {
		return tail, truncated, "", false
	}
	retained := logTail(sanitized, finalLogBytes)
	return tail, truncated, retained[:len(retained)-len(tail)], cut || len(retained) < len(sanitized)
}

// Both snapshots and final uploads use the Job's existing stage header. Read
// before locking, then check the lease and grants again after the upload.
func (c *controller) receiveLog(ctx context.Context, key jobKey, attempt int, body io.Reader, complete bool) error {
	const limit = 1 << 20
	data, err := io.ReadAll(io.LimitReader(body, limit+1))
	if err != nil || len(data) > limit {
		return errors.New("invalid log upload")
	}
	return pgx.BeginFunc(ctx, c.db, func(tx pgx.Tx) error {
		var author int64
		var rerun, temporary bool
		var states map[string]string
		err := tx.QueryRow(ctx, `SELECT created_by,rerun_of IS NOT NULL,runtime_sources IS NOT NULL,stage_status FROM build_run
			WHERE project_id=$1 AND id=$2 AND attempt=$3 AND status='running'
			AND lease_until>clock_timestamp() FOR UPDATE`, key.Project, key.Run, attempt).
			Scan(&author, &rerun, &temporary, &states)
		if err != nil {
			return err
		}
		access, err := membership(ctx, tx, key.Project, author)
		if err != nil || !access.canExecute(rerun, temporary) {
			return errors.New("build permission no longer available")
		}
		var current string
		for stage, status := range states {
			if status == "running" && bytes.HasPrefix(data, []byte("\n=== "+stage+" ===\n")) {
				current = stage
				break
			}
		}
		if current != "" {
			content := data[len("\n=== "+current+" ===\n"):]
			text, truncated, prefix, earlierTruncated := c.logParts(key, attempt, content, complete)
			tag, err := tx.Exec(ctx, `INSERT INTO build_run_log(project_id,run_id,attempt,stage,content,truncated,complete,retained_prefix,earlier_truncated)
                VALUES($1,$2,$3,$4,$5,$6,$7,NULLIF($8,''),$9)
				ON CONFLICT(project_id,run_id,attempt,stage) DO UPDATE SET
					content=excluded.content,truncated=excluded.truncated,complete=excluded.complete,
					retained_prefix=excluded.retained_prefix, earlier_truncated=excluded.earlier_truncated,
                    updated_at=clock_timestamp() WHERE NOT build_run_log.complete`,
				key.Project, key.Run, attempt, current, text, truncated, complete, prefix, earlierTruncated)
			if err != nil {
				return err
			}
			if tag.RowsAffected() != 1 {
				return errors.New("stage log already complete")
			}
		} else if !complete || bytes.HasPrefix(data, []byte("\n=== ")) {
			return errors.New("no stage is running")
		}
		if complete {
			// Preserve the existing operator-only file and pre-stage diagnostics.
			return appendLog(c.output(key, "build.log"), bytes.NewReader(data))
		}
		return nil
	})
}
