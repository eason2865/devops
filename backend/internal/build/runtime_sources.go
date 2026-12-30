package build

import (
	"context"
	"errors"

	"devops/internal/api"
	"github.com/jackc/pgx/v5"
)

// Store identifiers and immutable object names, never a URL or Git credential.
type runtimeSources struct {
	RepositoryID int64 `json:"repository_id,string"`
	remoteRef
	Extra []repositorySource `json:"extra_sources"`
}

func (s runtimeSources) matches(source string, extras []sourceRevision) bool {
	if s.RepositoryID < 1 || !s.remoteRef.valid() || source != "git@"+s.Commit ||
		!validRevisions(extras) || len(s.Extra) != len(extras) || s.Extra == nil {
		return false
	}
	seen := map[int64]bool{s.RepositoryID: true}
	for i, pin := range s.Extra {
		if pin.RepositoryID < 1 || seen[pin.RepositoryID] || !pin.remoteRef.valid() ||
			pin.Alias != extras[i].Alias || pin.Commit != extras[i].Commit {
			return false
		}
		seen[pin.RepositoryID] = true
	}
	return true
}

// Check exactly the repositories of the effective binding. A run may change
// a ref, but not the sources a task can read. Resolve URLs under the shared
// binding lock both on admission and when the Worker prepares the archive.
func resolveRuntimeSources(ctx context.Context, tx pgx.Tx, project int64, pid string, baseSHA string, s runtimeSources) (remoteWork, error) {
	var w remoteWork
	pipeline, ok := repositoryPipeline(pid)
	if !ok || !sourceDigest.MatchString(baseSHA) || !s.remoteRef.valid() || s.RepositoryID <= 0 || s.Extra == nil || len(s.Extra) > 8 {
		return w, api.Fail(422, "invalid_input", "请为每个仓库选择已探测的分支或标签")
	}
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock_shared($1)", -project); err != nil {
		return w, err
	}
	b, err := readRepositoryBinding(ctx, tx, project, pipeline)
	if err == nil && b == nil && pipeline != 0 {
		b, err = readRepositoryBinding(ctx, tx, project, 0)
	}
	if err != nil {
		return w, err
	}
	changed := api.Fail(409, "source_changed", "流水线的仓库或源码绑定已改变，请刷新后重新选择")
	if b == nil || b.SHA != baseSHA || b.RepositoryID != s.RepositoryID || len(b.Extra) != len(s.Extra) {
		return w, changed
	}
	// pinSources canonicalizes the submitted aliases for both the archive
	// manifest and the saved run. The binding is stored in the same order.
	pins, err := pinSources(ctx, tx, project, s.RepositoryID, s.Extra)
	if err != nil {
		return w, err
	}
	for i, pin := range s.Extra {
		if b.Extra[i].Alias != pin.Alias || b.Extra[i].RepositoryID != pin.RepositoryID {
			return w, changed
		}
	}
	err = tx.QueryRow(ctx, `SELECT url,version,kind FROM project_repository
        WHERE project_id=$1 AND id=$2 AND enabled AND state<>'pending' AND refs @> $3::jsonb`,
		project, s.RepositoryID, []remoteRef{s.remoteRef}).Scan(&w.URL, &w.Version, &w.Kind)
	if errors.Is(err, pgx.ErrNoRows) {
		return w, api.Fail(409, "ref_changed", "主仓库不可用或引用已变更，请重新探测并选择")
	}
	if err != nil {
		return w, err
	}
	w.ID, w.Project, w.Pipeline, w.Operation = s.RepositoryID, project, pipeline, "sync"
	w.remoteRef, w.Sources = s.remoteRef, pins
	return w, nil
}
