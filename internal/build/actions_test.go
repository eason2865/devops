package build

import (
	"net/http"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"devops/internal/api"
)

func TestCancelAndRerun(t *testing.T) {
	db := setup(t)
	ctx := t.Context()
	orig := enqueue(t, db)
	do := func(user int64, id string, rerun bool, body, want string) run {
		t.Helper()
		h := func(r *http.Request, tx pgx.Tx, a api.Actor) (any, error) {
			r.SetPathValue("run_id", id)
			return action(rerun)(r, tx, a)
		}
		result, err := call(t, db, h, user, "POST", body, "runs/"+id)
		if want != "" {
			if err == nil || err.Error() != want {
				t.Fatalf("want %s, got %v", want, err)
			}
			return run{}
		}
		if err != nil {
			t.Fatal(err)
		}
		return result.(run)
	}
	latest := func(user int64) run {
		t.Helper()
		result, err := call(t, db, list, user, "GET", "", "runs")
		if err != nil {
			t.Fatal(err)
		}
		return result.(map[string]any)["items"].([]run)[0]
	}
	const reason = `{"reason":"  重新检查  "}`
	if !latest(1).CanCancel || latest(2).CanCancel {
		t.Fatal("incorrect pending permissions")
	}
	do(1, orig.ID, false, `{"reason":"  "}`, "invalid_reason")
	do(1, orig.ID, true, `{"reason":"`+strings.Repeat("界", 501)+`"}`, "invalid_reason")
	do(1, orig.ID, true, reason, "cannot_rerun")
	do(2, orig.ID, false, reason, "forbidden")
	if _, err := db.Exec(ctx, "UPDATE member SET roles='{developer}' WHERE principal_id=2"); err != nil {
		t.Fatal(err)
	}
	do(2, orig.ID, false, reason, "forbidden")
	if latest(2).CanCancel {
		t.Fatal("other developer may cancel")
	}
	j, err := claim(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	canceled := do(1, orig.ID, false, reason, "")
	if canceled.Status != "canceled" || canceled.Reason != "重新检查" || canceled.CanCancel || !canceled.CanRerun {
		t.Fatalf("cancel: %+v", canceled)
	}
	data, err := render()
	if err != nil {
		t.Fatal(err)
	}
	if err := finish(ctx, db, j, data, ""); err != nil {
		t.Fatal(err)
	}
	if got := latest(1); got.Status != "canceled" || got.Digest != "" {
		t.Fatalf("late write: %+v", got)
	}
	do(1, orig.ID, false, reason, "cannot_cancel")
	retry := do(2, orig.ID, true, reason, "")
	if retry.ID == orig.ID || retry.RerunOf != orig.ID || retry.input != orig.input || retry.SHA != orig.SHA || retry.Status != "pending" || retry.Reason != "重新检查" || !retry.CanCancel || retry.CanRerun {
		t.Fatalf("rerun: %+v", retry)
	}
	do(2, retry.ID, false, reason, "")
	do(1, retry.ID, true, reason, "")
	if err := process(ctx, db); err != nil {
		t.Fatal(err)
	}
	if got := latest(1); got.Status != "succeeded" || !got.CanRerun || got.CanCancel || got.RerunOf != retry.ID {
		t.Fatalf("rerun result: %+v", got)
	}
	if _, err := db.Exec(ctx, "UPDATE member SET roles='{observer}' WHERE principal_id=2"); err != nil {
		t.Fatal(err)
	}
	if latest(2).CanRerun {
		t.Fatal("observer may rerun")
	}
	do(2, orig.ID, true, reason, "forbidden")
	if _, err := db.Exec(ctx, "UPDATE build_run SET sha='unavailable' WHERE id=$1", orig.ID); err != nil {
		t.Fatal(err)
	}
	do(1, orig.ID, true, reason, "cannot_rerun")
}
