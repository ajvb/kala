package storagetest

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/ajvb/kala/v2/model"
	"github.com/ajvb/kala/v2/storage"
)

var runCases = []testCase{
	{"create stores a run and rejects bad or duplicate records", func(t *testing.T, s storage.Store) {
		ctx := context.Background()
		rec := newRun("r1", "a")
		mustCreateRun(t, s, rec)
		if got := mustGetRun(t, s, "r1"); !sameRun(got, rec) {
			t.Fatalf("GetRun() = %+v, want %+v", got, rec)
		}
		if err := s.CreateRun(ctx, rec); !isErr(err, storage.ErrAlreadyExists) {
			t.Errorf("duplicate = %v, want ErrAlreadyExists", err)
		}
		bad := map[string]model.RunRecord{
			"no ID":         {JobID: "a", Trigger: model.TriggerManual, State: model.RunQueued},
			"no job ID":     {ID: "x", Trigger: model.TriggerManual, State: model.RunQueued},
			"bad trigger":   {ID: "x", JobID: "a", Trigger: "nope", State: model.RunQueued},
			"bad state":     {ID: "x", JobID: "a", Trigger: model.TriggerManual, State: "nope"},
			"empty trigger": {ID: "x", JobID: "a", State: model.RunQueued},
		}
		for name := range bad {
			if err := s.CreateRun(ctx, bad[name]); !isErr(err, model.ErrValidation) {
				t.Errorf("%s = %v, want ErrValidation", name, err)
			}
		}
		if _, err := s.GetRun(ctx, "missing"); !isErr(err, storage.ErrNotFound) {
			t.Errorf("GetRun(missing) = %v, want ErrNotFound", err)
		}
	}},
	{"every record field round-trips, times to the millisecond", func(t *testing.T, s storage.Store) {
		rec := model.RunRecord{
			ID: "r1", JobID: "a", ParentRunID: "r0", Trigger: model.TriggerDependency, State: model.RunSkipped,
			Reason: "queue full", QueuedAt: testTime(0), StartedAt: testTime(time.Second),
			EndedAt: testTime(2 * time.Second), Attempts: 3, OutputRef: "ref", Migrated: true,
		}
		mustCreateRun(t, s, rec)
		if got := mustGetRun(t, s, "r1"); !sameRun(got, rec) {
			t.Fatalf("GetRun() = %+v, want %+v", got, rec)
		}
	}},
	{"a run does not need a stored job", func(t *testing.T, s storage.Store) {
		mustCreateRun(t, s, newRun("r1", "no-such-job"))
		if got := strings.Join(listAllRuns(t, s, "no-such-job", 0), ""); got != "r1" {
			t.Fatalf("listed %q, want r1", got)
		}
	}},
	{"update accepts any move until a terminal state, which is frozen", func(t *testing.T, s storage.Store) {
		ctx := context.Background()
		mustCreateRun(t, s, newRun("r1", "a"))
		rec := newRun("r1", "a")
		rec.State = model.RunRunning
		rec.Attempts = 1
		rec.StartedAt = testTime(0)
		if err := s.UpdateRun(ctx, rec); err != nil {
			t.Fatalf("queued to running = %v", err)
		}
		rec.State = model.RunSucceeded
		rec.EndedAt = testTime(time.Minute)
		if err := s.UpdateRun(ctx, rec); err != nil {
			t.Fatalf("running to succeeded = %v", err)
		}
		if got := mustGetRun(t, s, "r1"); !sameRun(got, rec) {
			t.Fatalf("GetRun() = %+v, want %+v", got, rec)
		}
		if err := s.UpdateRun(ctx, rec); !isErr(err, storage.ErrConflict) {
			t.Errorf("identical update of a terminal run = %v, want ErrConflict", err)
		}
		rec.State = model.RunFailed
		if err := s.UpdateRun(ctx, rec); !isErr(err, storage.ErrConflict) {
			t.Errorf("change of a terminal run = %v, want ErrConflict", err)
		}
		if got := mustGetRun(t, s, "r1"); got.State != model.RunSucceeded {
			t.Fatalf("state = %s, want succeeded", got.State)
		}
	}},
	{"update rejects another job ID, unknown runs and invalid records", func(t *testing.T, s storage.Store) {
		ctx := context.Background()
		mustCreateRun(t, s, newRun("r1", "a"))
		if err := s.UpdateRun(ctx, newRun("r1", "b")); !isErr(err, storage.ErrConflict) {
			t.Errorf("job change = %v, want ErrConflict", err)
		}
		if err := s.UpdateRun(ctx, newRun("missing", "a")); !isErr(err, storage.ErrNotFound) {
			t.Errorf("unknown run = %v, want ErrNotFound", err)
		}
		if err := s.UpdateRun(ctx, model.RunRecord{ID: "r1"}); !isErr(err, model.ErrValidation) {
			t.Errorf("invalid = %v, want ErrValidation", err)
		}
	}},
	{"list returns one job's runs in reverse creation order across pages", func(t *testing.T, s storage.Store) {
		for _, id := range []string{"r1", "r3", "r2", "r5", "r4"} {
			mustCreateRun(t, s, newRun(id, "a"))
			mustCreateRun(t, s, newRun("other-"+id, "b"))
		}
		if got := strings.Join(listAllRuns(t, s, "a", 2), ","); got != "r4,r5,r2,r3,r1" {
			t.Fatalf("listed %q, want r4,r5,r2,r3,r1", got)
		}
		_, _, err := s.ListRuns(context.Background(), "a", storage.Page{Cursor: "!bad!"})
		if !isErr(err, storage.ErrInvalidCursor) {
			t.Errorf("bad cursor = %v, want ErrInvalidCursor", err)
		}
		runs, next, err := s.ListRuns(context.Background(), "none", storage.Page{})
		if err != nil || len(runs) != 0 || next != "" {
			t.Errorf("unknown job = %v, %q, %v, want an empty page", runs, next, err)
		}
	}},
	{"a run list cursor still works after its run is deleted", func(t *testing.T, s storage.Store) {
		ctx := context.Background()
		for _, id := range []string{"r1", "r2", "r3"} {
			mustCreateRun(t, s, newRun(id, "a"))
		}
		_, next, err := s.ListRuns(ctx, "a", storage.Page{Limit: 1})
		if err != nil || next == "" {
			t.Fatalf("first page cursor = %q, %v", next, err)
		}
		if err := s.DeleteRuns(ctx, "a"); err != nil {
			t.Fatal(err)
		}
		mustCreateRun(t, s, newRun("r4", "a"))
		if _, _, err := s.ListRuns(ctx, "a", storage.Page{Cursor: next}); err != nil {
			t.Fatalf("ListRuns() with a stale cursor = %v, want nil", err)
		}
	}},
	{"output is appended in order and read back", func(t *testing.T, s storage.Store) {
		ctx := context.Background()
		mustCreateRun(t, s, newRun("r1", "a"))
		if got := readOutput(t, s, "r1"); got != "" {
			t.Fatalf("output of a new run = %q, want empty", got)
		}
		for _, part := range []string{"hello ", "", "world"} {
			if err := s.AppendOutput(ctx, "r1", []byte(part)); err != nil {
				t.Fatalf("AppendOutput(%q) = %v", part, err)
			}
		}
		if got := readOutput(t, s, "r1"); got != "hello world" {
			t.Fatalf("output = %q, want %q", got, "hello world")
		}
		if err := s.AppendOutput(ctx, "missing", []byte("x")); !isErr(err, storage.ErrNotFound) {
			t.Errorf("AppendOutput(missing) = %v, want ErrNotFound", err)
		}
		if _, err := s.ReadOutput(ctx, "missing"); !isErr(err, storage.ErrNotFound) {
			t.Errorf("ReadOutput(missing) = %v, want ErrNotFound", err)
		}
	}},
	{"a reader keeps the output it was opened on", func(t *testing.T, s storage.Store) {
		ctx := context.Background()
		mustCreateRun(t, s, newRun("r1", "a"))
		if err := s.AppendOutput(ctx, "r1", []byte("one")); err != nil {
			t.Fatal(err)
		}
		r, err := s.ReadOutput(ctx, "r1")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = r.Close() }()
		if err := s.AppendOutput(ctx, "r1", []byte("two")); err != nil {
			t.Fatal(err)
		}
		buf := make([]byte, 16)
		n, _ := r.Read(buf)
		if got := string(buf[:n]); got != "one" {
			t.Fatalf("reader returned %q, want one", got)
		}
	}},
	{"output stops at the cap and the truncated flag sticks", func(t *testing.T, s storage.Store) {
		ctx := context.Background()
		mustCreateRun(t, s, newRun("r1", "a"))
		fill := strings.Repeat("x", outputCap-2)
		if err := s.AppendOutput(ctx, "r1", []byte(fill+"yy")); err != nil {
			t.Fatal(err)
		}
		if mustGetRun(t, s, "r1").Truncated {
			t.Fatal("Truncated set when the output exactly fills the cap")
		}
		for _, more := range []string{"zzzz", "zzzz"} {
			if err := s.AppendOutput(ctx, "r1", []byte(more)); err != nil {
				t.Fatal(err)
			}
		}
		if got := readOutput(t, s, "r1"); got != fill+"yy" {
			t.Fatalf("output = %q, want %q", got, fill+"yy")
		}
		if !mustGetRun(t, s, "r1").Truncated {
			t.Fatal("Truncated not set after the cap was exceeded")
		}
		rec := newRun("r1", "a")
		rec.State = model.RunRunning
		if err := s.UpdateRun(ctx, rec); err != nil {
			t.Fatal(err)
		}
		if !mustGetRun(t, s, "r1").Truncated {
			t.Fatal("Truncated was cleared by an update")
		}
	}},
	{"output can be appended to a finished run", func(t *testing.T, s storage.Store) {
		ctx := context.Background()
		rec := newRun("r1", "a")
		rec.State = model.RunFailed
		mustCreateRun(t, s, rec)
		if err := s.AppendOutput(ctx, "r1", []byte("late")); err != nil {
			t.Fatalf("AppendOutput() on a terminal run = %v, want nil", err)
		}
		if got := readOutput(t, s, "r1"); got != "late" {
			t.Fatalf("output = %q, want late", got)
		}
	}},
	{"delete removes a job's runs and output only", func(t *testing.T, s storage.Store) {
		ctx := context.Background()
		mustCreateRun(t, s, newRun("r1", "a"))
		mustCreateRun(t, s, newRun("r2", "b"))
		if err := s.AppendOutput(ctx, "r1", []byte("out")); err != nil {
			t.Fatal(err)
		}
		if err := s.DeleteRuns(ctx, "a"); err != nil {
			t.Fatalf("DeleteRuns() = %v", err)
		}
		if _, err := s.GetRun(ctx, "r1"); !isErr(err, storage.ErrNotFound) {
			t.Errorf("GetRun(r1) = %v, want ErrNotFound", err)
		}
		if _, err := s.ReadOutput(ctx, "r1"); !isErr(err, storage.ErrNotFound) {
			t.Errorf("ReadOutput(r1) = %v, want ErrNotFound", err)
		}
		mustGetRun(t, s, "r2")
		if err := s.DeleteRuns(ctx, "none"); err != nil {
			t.Errorf("DeleteRuns(none) = %v, want nil", err)
		}
	}},
}
