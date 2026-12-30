package build

import (
	"archive/tar"
	"context"
	"errors"
	"io"
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
)

type sourceRevision struct {
	Alias  string `json:"alias"`
	Commit string `json:"commit"`
}

var sourceAlias = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)

func validRevisions(revisions []sourceRevision) bool {
	if len(revisions) > 8 {
		return false
	}
	for i, revision := range revisions {
		if !sourceAlias.MatchString(revision.Alias) || !gitCommit.MatchString(revision.Commit) ||
			i > 0 && revision.Alias <= revisions[i-1].Alias {
			return false
		}
	}
	return true
}

// The merged archive commits to both the primary revision and the ordered
// auxiliary manifest. Never attach a different manifest to those same bytes.
func (s sourceBinding) matchesManifest(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	hdr, err := tar.NewReader(io.LimitReader(f, 4096)).Next()
	if err != nil || hdr.Typeflag != tar.TypeXGlobalHeader || hdr.PAXRecords["devops.sources"] == "" {
		return len(s.Extras) == 0
	}
	var inside []sourceRevision
	return len(s.Extras) > 0 && hdr.PAXRecords["comment"] == s.Commit &&
		readCommand(strings.NewReader(hdr.PAXRecords["devops.sources"]), &inside) == nil && slices.Equal(inside, s.Extras)
}

type binding struct {
	input
	sha       string
	extras    []sourceRevision
	overrides map[string]binding
}

func (b binding) bound() bool { return b.Template != "" }

// Coordinate admission with the CLI's exclusive lock, even before a binding
// row exists. Negative project IDs reserve a distinct advisory-lock namespace.
func current(ctx context.Context, tx pgx.Tx, project int64) (binding, error) {
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock_shared($1)", -project); err != nil {
		return binding{}, err
	}
	var kind, commit, sha string
	var extras []sourceRevision
	err := tx.QueryRow(ctx, "SELECT kind,git_commit,archive_sha,extra_sources FROM local_source WHERE project_id=$1", project).Scan(&kind, &commit, &sha, &extras)
	if errors.Is(err, pgx.ErrNoRows) {
		return binding{}, nil
	}
	return binding{input: input{"local-" + kind + "@1", "git@" + commit}, sha: sha, extras: extras}, err
}

func (b binding) names() (string, string) {
	switch b.Template {
	case "local-archive@1":
		return "Archive CI", "Git · " + b.Source[4:16]
	case "local-stack@1":
		return "Kubernetes CI", "Git · " + b.Source[4:16]
	case "local-site@1":
		return "HTML / ZIP CI", "Git · " + b.Source[4:16]
	default:
		return "", ""
	}
}
