package build

import (
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"devops/internal/api"
	"github.com/jackc/pgx/v5"
)

// GitHub supplies owner/name and full refs. Never accept a URL, file path,
// shell fragment or credential as project configuration.
var (
	gitRepository = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,38}/[a-z0-9_.-]{1,100}$`)
	gitRefName    = regexp.MustCompile(`^[A-Za-z0-9_/-][A-Za-z0-9_./-]{0,199}$`)
	deliveryID    = regexp.MustCompile(`^[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12}$`)
)

type gitConfig struct {
	Repository string   `json:"repository"`
	Branches   []string `json:"branches"`
	Tags       []string `json:"tags"`
	Enabled    bool     `json:"enabled"`
	Version    int64    `json:"version,string"`
}
type gitPush struct {
	Repository string `json:"repository"`
	Ref        string `json:"ref"`
	Delivery   string `json:"delivery"`
	Event      string `json:"event_sha"`
	SHA        string `json:"archive_sha"`
	Version    int64  `json:"version,string"`
}

func refName(s string) bool {
	if !gitRefName.MatchString(s) || strings.Contains(s, "..") || strings.HasSuffix(s, ".") {
		return false
	}
	for _, part := range strings.Split(s, "/") {
		if part == "" || strings.HasPrefix(part, ".") || strings.HasSuffix(part, ".lock") {
			return false
		}
	}
	return true
}

func validPatterns(patterns []string) bool {
	if patterns == nil || len(patterns) > 16 {
		return false
	}
	for i, p := range patterns {
		name := p
		if strings.HasSuffix(p, "*") {
			name = strings.TrimSuffix(p, "*") + "x"
		}
		if slices.Contains(patterns[:i], p) || !refName(name) {
			return false
		}
	}
	return true
}

func (c gitConfig) matches(ref string) bool {
	kind, name, ok := strings.Cut(strings.TrimPrefix(ref, "refs/"), "/")
	if !ok || !strings.HasPrefix(ref, "refs/") || !refName(name) {
		return false
	}
	patterns := c.Branches
	if kind == "tags" {
		patterns = c.Tags
	} else if kind != "heads" {
		return false
	}
	for _, p := range patterns {
		if p == name || strings.HasSuffix(p, "*") && strings.HasPrefix(name, strings.TrimSuffix(p, "*")) {
			return true
		}
	}
	return false
}

func gitSettings(r *http.Request, tx pgx.Tx, a api.Actor) (any, error) {
	ctx := r.Context()
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	access, err := api.ProjectGrants(ctx, tx, id, a.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, api.Fail(404, "not_found", "项目不存在或不可见")
	}
	if err != nil {
		return nil, err
	}
	if !slices.Contains(access, "project.manage") && (r.Method == http.MethodPatch || !grants(access).canDispatch(false)) {
		return nil, api.Fail(403, "forbidden", "当前账号没有操作权限。")
	}
	if r.Method == http.MethodPatch {
		var c struct {
			Repository string   `json:"repository"`
			Branches   []string `json:"branches"`
			Tags       []string `json:"tags"`
			Enabled    *bool    `json:"enabled"`
			Version    *int64   `json:"version,string"`
		}
		if err := api.Decode(r, &c); err != nil {
			return nil, err
		}
		c.Repository = strings.ToLower(strings.TrimSpace(c.Repository))
		_, name, _ := strings.Cut(c.Repository, "/")
		if c.Version == nil || *c.Version < 0 || c.Enabled == nil ||
			!gitRepository.MatchString(c.Repository) || name == "." || name == ".." ||
			!validPatterns(c.Branches) || !validPatterns(c.Tags) || *c.Enabled && len(c.Branches)+len(c.Tags) == 0 {
			return nil, api.Fail(422, "invalid_git", "请检查 GitHub 仓库、分支和标签规则")
		}
		args := []any{id, c.Repository, c.Branches, c.Tags, *c.Enabled, a.ID}
		stmt := `INSERT INTO project_git(project_id,repository,branches,tags,enabled,updated_by,version)
   VALUES($1,$2,$3,$4,$5,$6,1) ON CONFLICT DO NOTHING`
		if *c.Version != 0 {
			stmt = `UPDATE project_git SET repository=$2,branches=$3,tags=$4,enabled=$5,updated_by=$6,version=version+1
       WHERE project_id=$1 AND version=$7`
			args = append(args, *c.Version)
		}
		tag, err := tx.Exec(ctx, stmt, args...)
		if err != nil {
			return nil, err
		}
		if tag.RowsAffected() != 1 {
			return nil, api.Fail(409, "git_changed", "数据已变化，请刷新后重新确认。")
		}
	}
	var out struct {
		gitConfig
		Paused   bool   `json:"paused"`
		LastRef  string `json:"last_ref"`
		LastRun  string `json:"last_run"`
		Received string `json:"received_run"`
	}
	err = tx.QueryRow(ctx, `SELECT coalesce(c.repository,''),coalesce(c.branches,'{}'),coalesce(c.tags,'{}'),
  coalesce(c.enabled,false),coalesce(c.version,0),p.builds_paused,coalesce(h.ref,''),coalesce(h.run_id::text,'')
  FROM project p LEFT JOIN project_git c ON c.project_id=p.id
  LEFT JOIN LATERAL (SELECT ref,run_id FROM git_push WHERE project_id=p.id AND repository=c.repository
   ORDER BY run_id DESC LIMIT 1) h ON true WHERE p.id=$1`, id).
		Scan(&out.Repository, &out.Branches, &out.Tags, &out.Enabled, &out.Version, &out.Paused, &out.LastRef, &out.LastRun)
	if err != nil {
		return nil, err
	}
	if r.Method == http.MethodGet {
		q := r.URL.Query()
		if q.Has("delivery") || q.Has("event_sha") {
			if !deliveryID.MatchString(q.Get("delivery")) || !sourceDigest.MatchString(q.Get("event_sha")) {
				return nil, api.Fail(422, "invalid_push", "推送标识无效")
			}
			err = tx.QueryRow(ctx, `SELECT coalesce(max(run_id)::text,'') FROM git_push
    WHERE project_id=$1 AND (delivery=$2 OR event_sha=$3)`, id, q.Get("delivery"), q.Get("event_sha")).Scan(&out.Received)
		}
	}
	return out, err
}

// Validate operator-supplied metadata against the live filter and pinned
// archive before the run and its receipt commit together.
func (p gitPush) record(r *http.Request, tx pgx.Tx, project int64, run run) error {
	var c gitConfig
	err := tx.QueryRow(r.Context(), `SELECT repository,branches,tags,enabled,version
  FROM project_git WHERE project_id=$1 FOR SHARE`, project).Scan(&c.Repository, &c.Branches, &c.Tags, &c.Enabled, &c.Version)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if !c.Enabled || c.Repository != p.Repository || c.Version != p.Version || !c.matches(p.Ref) || run.SHA != p.SHA {
		return api.Fail(409, "git_changed", "数据已变化，请刷新后重新确认。")
	}
	if !deliveryID.MatchString(p.Delivery) || !sourceDigest.MatchString(p.Event) {
		return api.Fail(422, "invalid_push", "推送标识无效")
	}
	tag, err := tx.Exec(r.Context(), `INSERT INTO git_push(project_id,delivery,event_sha,repository,ref,run_id)
  VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT DO NOTHING`, project, p.Delivery, p.Event, p.Repository, p.Ref, run.ID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return api.Fail(409, "duplicate_push", "该推送已触发构建")
	}
	return nil
}
