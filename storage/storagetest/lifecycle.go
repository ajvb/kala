package storagetest

import (
	"context"
	"testing"

	"github.com/ajvb/kala/v2/model"
	"github.com/ajvb/kala/v2/storage"
)

// calls returns one invocation of every Store method, keyed by method name.
// The arguments are invalid on purpose (empty IDs, a bad cursor) so that a
// store which validates before checking the context or its closed state is
// caught.
func calls(s storage.Store) map[string]func(ctx context.Context) error {
	return map[string]func(ctx context.Context) error{
		"CreateJob":    func(ctx context.Context) error { return errOf(s.CreateJob(ctx, model.JobDefinition{})) },
		"GetJob":       func(ctx context.Context) error { return errOf(s.GetJob(ctx, "")) },
		"UpdateJob":    func(ctx context.Context) error { return errOf(s.UpdateJob(ctx, model.JobDefinition{}, 0)) },
		"SaveState":    func(ctx context.Context) error { return s.SaveState(ctx, model.JobState{}) },
		"DeleteJob":    func(ctx context.Context) error { return s.DeleteJob(ctx, "") },
		"ListJobs":     func(ctx context.Context) error { return errOf3(s.ListJobs(ctx, storage.Page{Cursor: "!"})) },
		"ListChildren": func(ctx context.Context) error { return errOf(s.ListChildren(ctx, "")) },
		"CreateRun":    func(ctx context.Context) error { return s.CreateRun(ctx, model.RunRecord{}) },
		"UpdateRun":    func(ctx context.Context) error { return s.UpdateRun(ctx, model.RunRecord{}) },
		"GetRun":       func(ctx context.Context) error { return errOf(s.GetRun(ctx, "")) },
		"ListRuns":     func(ctx context.Context) error { return errOf3(s.ListRuns(ctx, "", storage.Page{Cursor: "!"})) },
		"DeleteRuns":   func(ctx context.Context) error { return s.DeleteRuns(ctx, "") },
		"AppendOutput": func(ctx context.Context) error { return s.AppendOutput(ctx, "", nil) },
		"ReadOutput":   func(ctx context.Context) error { return errOf(s.ReadOutput(ctx, "")) },
		"Ping":         s.Ping,
	}
}

var lifecycleCases = []testCase{
	{"ping succeeds on an open store", func(t *testing.T, s storage.Store) {
		if err := s.Ping(context.Background()); err != nil {
			t.Fatalf("Ping() = %v, want nil", err)
		}
	}},
	{"close can be called more than once", func(t *testing.T, s storage.Store) {
		for i := range 2 {
			if err := s.Close(); err != nil {
				t.Fatalf("Close() call %d = %v, want nil", i+1, err)
			}
		}
	}},
	{"every method fails with ErrClosed after Close", func(t *testing.T, s storage.Store) {
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		for name, call := range calls(s) {
			if err := call(context.Background()); !isErr(err, storage.ErrClosed) {
				t.Errorf("%s after Close = %v, want ErrClosed", name, err)
			}
		}
	}},
	{"every method fails with the context error when it is cancelled", func(t *testing.T, s storage.Store) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		for name, call := range calls(s) {
			if err := call(ctx); !isErr(err, context.Canceled) {
				t.Errorf("%s with a cancelled context = %v, want context.Canceled", name, err)
			}
		}
		if _, err := s.CreateJob(ctx, localJob("a")); !isErr(err, context.Canceled) {
			t.Fatalf("CreateJob() = %v, want context.Canceled", err)
		}
		if _, err := s.GetJob(context.Background(), "a"); !isErr(err, storage.ErrNotFound) {
			t.Fatalf("GetJob() = %v, want ErrNotFound (nothing stored)", err)
		}
	}},
}
