package storagetest

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ajvb/kala/v2/model"
	"github.com/ajvb/kala/v2/storage"
)

// testTime is a non-UTC time with millisecond precision, the finest precision
// every backend is required to keep.
func testTime(offset time.Duration) time.Time {
	zone := time.FixedZone("test", 5*60*60+30*60)
	return time.Date(2030, 1, 2, 3, 4, 5, 123_000_000, zone).Add(offset)
}

var jobCases = []testCase{
	{"create stores a job at revision 1", func(t *testing.T, s storage.Store) {
		got := mustCreate(t, s, localJob("a"))
		if got.State.Revision != 1 || got.State.JobID != "a" || got.Definition.ID != "a" {
			t.Fatalf("CreateJob() = %+v, want job a at revision 1", got)
		}
		again, err := s.GetJob(context.Background(), "a")
		if err != nil || again.State.Revision != 1 || again.Definition.Command != "echo a" {
			t.Fatalf("GetJob() = %+v, %v", again, err)
		}
	}},
	{"create rejects duplicates, invalid jobs and missing parents", func(t *testing.T, s storage.Store) {
		ctx := context.Background()
		mustCreate(t, s, localJob("a"))
		if _, err := s.CreateJob(ctx, localJob("a")); !isErr(err, storage.ErrAlreadyExists) {
			t.Errorf("duplicate = %v, want ErrAlreadyExists", err)
		}
		if _, err := s.CreateJob(ctx, localJob("")); !isErr(err, model.ErrValidation) {
			t.Errorf("no ID = %v, want ErrValidation", err)
		}
		bad := localJob("b")
		bad.Command = ""
		if _, err := s.CreateJob(ctx, bad); !isErr(err, model.ErrValidation) {
			t.Errorf("invalid = %v, want ErrValidation", err)
		}
		orphan := localJob("c")
		orphan.Parents = []string{"missing"}
		_, err := s.CreateJob(ctx, orphan)
		if !isErr(err, storage.ErrParentNotFound) || !isErr(err, storage.ErrNotFound) {
			t.Errorf("missing parent = %v, want ErrParentNotFound and ErrNotFound", err)
		}
		for _, id := range []string{"b", "c"} {
			if _, err := s.GetJob(ctx, id); !isErr(err, storage.ErrNotFound) {
				t.Errorf("rejected job %q was stored: %v", id, err)
			}
		}
	}},
	{"concurrent creates of one ID let exactly one win", func(t *testing.T, s storage.Store) {
		const writers = 8
		var wins, dups atomic.Int32
		var wg sync.WaitGroup
		for range writers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				switch _, err := s.CreateJob(context.Background(), localJob("a")); {
				case err == nil:
					wins.Add(1)
				case isErr(err, storage.ErrAlreadyExists):
					dups.Add(1)
				default:
					t.Errorf("CreateJob() = %v", err)
				}
			}()
		}
		wg.Wait()
		if wins.Load() != 1 || dups.Load() != writers-1 {
			t.Fatalf("wins=%d duplicates=%d, want 1 and %d", wins.Load(), dups.Load(), writers-1)
		}
	}},
	{"stored jobs are isolated from caller copies", func(t *testing.T, s storage.Store) {
		ctx := context.Background()
		mustCreate(t, s, localJob("p"))
		def := localJob("a")
		def.Env = map[string]string{"K": "v"}
		def.Parents = []string{"p"}
		created := mustCreate(t, s, def)
		def.Env["K"] = "changed input"
		def.Parents[0] = "changed input"
		created.Definition.Env["K"] = "changed output"
		created.Definition.Parents[0] = "changed output"

		got, err := s.GetJob(ctx, "a")
		if err != nil {
			t.Fatal(err)
		}
		got.Definition.Env["K"] = "changed get"
		listed, _, err := s.ListJobs(ctx, storage.Page{})
		if err != nil || len(listed) != 2 {
			t.Fatalf("ListJobs() = %d jobs, %v, want 2", len(listed), err)
		}
		listed[0].Definition.Env["K"] = "changed list"
		children, err := s.ListChildren(ctx, "p")
		if err != nil || len(children) != 1 {
			t.Fatalf("ListChildren() = %d jobs, %v, want 1", len(children), err)
		}
		children[0].Definition.Env["K"] = "changed child"

		again, err := s.GetJob(ctx, "a")
		if err != nil {
			t.Fatal(err)
		}
		if again.Definition.Env["K"] != "v" || again.Definition.Parents[0] != "p" {
			t.Fatalf("stored job changed: env=%v parents=%v", again.Definition.Env, again.Definition.Parents)
		}
	}},
	{"remote settings round-trip and are isolated", func(t *testing.T, s storage.Store) {
		ctx := context.Background()
		def := model.JobDefinition{
			ID: "r", Name: "remote", Type: model.JobTypeRemote,
			Remote: &model.RemoteConfig{
				URL: "https://example.com/hook", Method: "POST", Body: "{}",
				Headers: map[string]string{"X-A": "1"}, ExpectedStatusCodes: []int{200, 204},
				Timeout: time.Second,
			},
		}
		mustCreate(t, s, def)
		def.Remote.Headers["X-A"] = "changed"
		def.Remote.ExpectedStatusCodes[0] = 500
		got, err := s.GetJob(ctx, "r")
		if err != nil {
			t.Fatal(err)
		}
		rc := got.Definition.Remote
		if rc == nil || rc.URL != "https://example.com/hook" || rc.Method != "POST" || rc.Body != "{}" ||
			rc.Headers["X-A"] != "1" || rc.ExpectedStatusCodes[0] != 200 || rc.Timeout != time.Second {
			t.Fatalf("stored remote config = %+v", rc)
		}
	}},
	{"update bumps the revision and rejects stale revisions", func(t *testing.T, s storage.Store) {
		ctx := context.Background()
		mustCreate(t, s, localJob("a"))
		def := localJob("a")
		def.Name = "renamed"
		got, err := s.UpdateJob(ctx, def, 1)
		if err != nil || got.State.Revision != 2 || got.Definition.Name != "renamed" {
			t.Fatalf("UpdateJob() = %+v, %v, want revision 2", got, err)
		}
		_, err = s.UpdateJob(ctx, def, 1)
		if !isErr(err, storage.ErrStaleRevision) || !isErr(err, storage.ErrConflict) {
			t.Errorf("stale update = %v, want ErrStaleRevision and ErrConflict", err)
		}
		if _, err := s.UpdateJob(ctx, localJob("missing"), 1); !isErr(err, storage.ErrNotFound) {
			t.Errorf("unknown job = %v, want ErrNotFound", err)
		}
	}},
	{"update cannot change the type, break validation or add a missing parent", func(t *testing.T, s storage.Store) {
		ctx := context.Background()
		mustCreate(t, s, localJob("a"))
		remote := model.JobDefinition{
			ID: "a", Name: "a", Type: model.JobTypeRemote,
			Remote: &model.RemoteConfig{URL: "https://example.com"},
		}
		_, err := s.UpdateJob(ctx, remote, 1)
		if !isErr(err, storage.ErrConflict) || isErr(err, storage.ErrStaleRevision) {
			t.Errorf("type change = %v, want ErrConflict only", err)
		}
		invalid := localJob("a")
		invalid.Command = ""
		if _, err := s.UpdateJob(ctx, invalid, 1); !isErr(err, model.ErrValidation) {
			t.Errorf("invalid = %v, want ErrValidation", err)
		}
		orphan := localJob("a")
		orphan.Parents = []string{"missing"}
		if _, err := s.UpdateJob(ctx, orphan, 1); !isErr(err, storage.ErrParentNotFound) {
			t.Errorf("missing parent = %v, want ErrParentNotFound", err)
		}
		got, err := s.GetJob(ctx, "a")
		if err != nil || got.State.Revision != 1 || got.Definition.Command != "echo a" {
			t.Fatalf("rejected updates changed the job: %+v, %v", got, err)
		}
	}},
	{"a job whose parent was deleted can still be updated", func(t *testing.T, s storage.Store) {
		ctx := context.Background()
		mustCreate(t, s, localJob("p"))
		child := localJob("c")
		child.Parents = []string{"p"}
		mustCreate(t, s, child)
		if err := s.DeleteJob(ctx, "p"); err != nil {
			t.Fatal(err)
		}
		child.Name = "renamed"
		if _, err := s.UpdateJob(ctx, child, 1); err != nil {
			t.Fatalf("UpdateJob() with the dangling parent kept = %v, want nil", err)
		}
		child.Parents = nil
		if _, err := s.UpdateJob(ctx, child, 2); err != nil {
			t.Fatalf("UpdateJob() dropping the parent = %v, want nil", err)
		}
	}},
	{"concurrent updates from one revision let exactly one win", func(t *testing.T, s storage.Store) {
		mustCreate(t, s, localJob("a"))
		const writers = 8
		var wins, stale atomic.Int32
		var wg sync.WaitGroup
		for range writers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				switch _, err := s.UpdateJob(context.Background(), localJob("a"), 1); {
				case err == nil:
					wins.Add(1)
				case isErr(err, storage.ErrStaleRevision):
					stale.Add(1)
				default:
					t.Errorf("UpdateJob() = %v", err)
				}
			}()
		}
		wg.Wait()
		if wins.Load() != 1 || stale.Load() != writers-1 {
			t.Fatalf("wins=%d stale=%d, want 1 and %d", wins.Load(), stale.Load(), writers-1)
		}
	}},
	{"a deleted and recreated job starts again at revision 1", func(t *testing.T, s storage.Store) {
		ctx := context.Background()
		mustCreate(t, s, localJob("a"))
		if _, err := s.UpdateJob(ctx, localJob("a"), 1); err != nil {
			t.Fatal(err)
		}
		if err := s.DeleteJob(ctx, "a"); err != nil {
			t.Fatal(err)
		}
		if got := mustCreate(t, s, localJob("a")); got.State.Revision != 1 || got.State.StartedRuns != 0 {
			t.Fatalf("recreated job = %+v, want a fresh revision 1 state", got.State)
		}
	}},
	{"saving state keeps the revision and survives updates", func(t *testing.T, s storage.Store) {
		ctx := context.Background()
		mustCreate(t, s, localJob("a"))
		state := model.JobState{
			JobID: "a", Revision: 99, NextOccurrence: testTime(time.Hour), StartedRuns: 3,
			CurrentRunID: "run-1", HasStarted: true, Completed: true, ValidationError: "bad schedule",
			SuccessCount: 2, FailureCount: 1,
			LastSuccess: testTime(-time.Hour), LastFailure: testTime(-2 * time.Hour), LastAttempt: testTime(0),
		}
		if err := s.SaveState(ctx, state); err != nil {
			t.Fatalf("SaveState() = %v", err)
		}
		if err := s.SaveState(ctx, model.JobState{JobID: "missing"}); !isErr(err, storage.ErrNotFound) {
			t.Errorf("unknown job = %v, want ErrNotFound", err)
		}
		want := state
		want.Revision = 1
		got, err := s.GetJob(ctx, "a")
		if err != nil || !sameState(got.State, want) {
			t.Fatalf("state = %+v, %v, want %+v", got.State, err, want)
		}
		updated, err := s.UpdateJob(ctx, localJob("a"), 1)
		want.Revision = 2
		if err != nil || !sameState(updated.State, want) {
			t.Fatalf("after update state = %+v, %v, want %+v", updated.State, err, want)
		}
	}},
	{"delete removes the job and keeps its runs and children", func(t *testing.T, s storage.Store) {
		ctx := context.Background()
		mustCreate(t, s, localJob("a"))
		child := localJob("c")
		child.Parents = []string{"a"}
		mustCreate(t, s, child)
		mustCreateRun(t, s, newRun("r1", "a"))
		if err := s.DeleteJob(ctx, "a"); err != nil {
			t.Fatalf("DeleteJob() = %v", err)
		}
		if _, err := s.GetJob(ctx, "a"); !isErr(err, storage.ErrNotFound) {
			t.Errorf("GetJob() after delete = %v, want ErrNotFound", err)
		}
		if err := s.DeleteJob(ctx, "a"); !isErr(err, storage.ErrNotFound) {
			t.Errorf("second DeleteJob() = %v, want ErrNotFound", err)
		}
		if got, err := s.GetJob(ctx, "c"); err != nil || len(got.Definition.Parents) != 1 {
			t.Errorf("child = %+v, %v, want it unchanged", got, err)
		}
		mustGetRun(t, s, "r1")
	}},
	{"list pages through jobs in ID order", func(t *testing.T, s storage.Store) {
		for _, id := range []string{"d", "b", "e", "a", "c"} {
			mustCreate(t, s, localJob(id))
		}
		if got := strings.Join(listAllJobs(t, s, 2), ""); got != "abcde" {
			t.Fatalf("listed %q, want abcde", got)
		}
		if got := strings.Join(listAllJobs(t, s, 0), ""); got != "abcde" {
			t.Fatalf("listed with the default limit %q, want abcde", got)
		}
		_, _, err := s.ListJobs(context.Background(), storage.Page{Cursor: "!not a cursor!"})
		if !isErr(err, storage.ErrInvalidCursor) {
			t.Errorf("bad cursor = %v, want ErrInvalidCursor", err)
		}
	}},
	{"a job list cursor still works after its job is deleted", func(t *testing.T, s storage.Store) {
		ctx := context.Background()
		for _, id := range []string{"a", "b", "c", "d"} {
			mustCreate(t, s, localJob(id))
		}
		first, next, err := s.ListJobs(ctx, storage.Page{Limit: 2})
		if err != nil || len(first) != 2 || next == "" {
			t.Fatalf("first page = %d jobs, %q, %v", len(first), next, err)
		}
		if err := s.DeleteJob(ctx, "b"); err != nil {
			t.Fatal(err)
		}
		rest, more, err := s.ListJobs(ctx, storage.Page{Limit: 5, Cursor: next})
		if err != nil || len(rest) != 2 || rest[0].Definition.ID != "c" || more != "" {
			t.Fatalf("second page = %+v, %q, %v, want c and d", rest, more, err)
		}
	}},
	{"an empty store lists nothing", func(t *testing.T, s storage.Store) {
		jobs, next, err := s.ListJobs(context.Background(), storage.Page{})
		if err != nil || len(jobs) != 0 || next != "" {
			t.Fatalf("ListJobs() = %d jobs, %q, %v, want an empty page", len(jobs), next, err)
		}
	}},
	{"children are the jobs that name a parent", func(t *testing.T, s storage.Store) {
		ctx := context.Background()
		mustCreate(t, s, localJob("p"))
		for _, id := range []string{"y", "x"} {
			child := localJob(id)
			child.Parents = []string{"p"}
			mustCreate(t, s, child)
		}
		mustCreate(t, s, localJob("other"))
		kids, err := s.ListChildren(ctx, "p")
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for i := range kids {
			ids = append(ids, kids[i].Definition.ID)
		}
		if got := strings.Join(ids, ""); got != "xy" {
			t.Fatalf("children = %q, want xy", got)
		}
		if none, err := s.ListChildren(ctx, "unknown"); err != nil || len(none) != 0 {
			t.Fatalf("ListChildren(unknown) = %d jobs, %v, want none", len(none), err)
		}
	}},
}
