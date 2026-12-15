package storagetest

import (
	"context"
	"errors"
	"io"
	"testing"

	"github.com/ajvb/kala/v2/model"
	"github.com/ajvb/kala/v2/storage"
)

func errOf[T any](_ T, err error) error { return err }

func errOf3[A, B any](_ A, _ B, err error) error { return err }

func isErr(err, target error) bool { return errors.Is(err, target) }

func localJob(id string) model.JobDefinition {
	return model.JobDefinition{
		ID:      id,
		Name:    "job " + id,
		Type:    model.JobTypeLocal,
		Command: "echo " + id,
	}
}

func newRun(id, jobID string) model.RunRecord {
	return model.RunRecord{
		ID:      id,
		JobID:   jobID,
		Trigger: model.TriggerManual,
		State:   model.RunQueued,
	}
}

func mustCreate(t *testing.T, s storage.Store, def model.JobDefinition) storage.Job {
	t.Helper()
	job, err := s.CreateJob(context.Background(), def)
	if err != nil {
		t.Fatalf("CreateJob(%q) = %v", def.ID, err)
	}
	return job
}

func mustCreateRun(t *testing.T, s storage.Store, rec model.RunRecord) {
	t.Helper()
	if err := s.CreateRun(context.Background(), rec); err != nil {
		t.Fatalf("CreateRun(%q) = %v", rec.ID, err)
	}
}

func mustGetRun(t *testing.T, s storage.Store, id string) model.RunRecord {
	t.Helper()
	rec, err := s.GetRun(context.Background(), id)
	if err != nil {
		t.Fatalf("GetRun(%q) = %v", id, err)
	}
	return rec
}

func readOutput(t *testing.T, s storage.Store, id string) string {
	t.Helper()
	r, err := s.ReadOutput(context.Background(), id)
	if err != nil {
		t.Fatalf("ReadOutput(%q) = %v", id, err)
	}
	defer func() { _ = r.Close() }()
	b, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// listAllJobs pages through every job with the given page size.
func listAllJobs(t *testing.T, s storage.Store, limit int) []string {
	t.Helper()
	var ids []string
	cursor := ""
	for range 100 {
		jobs, next, err := s.ListJobs(context.Background(), storage.Page{Limit: limit, Cursor: cursor})
		if err != nil {
			t.Fatalf("ListJobs() = %v", err)
		}
		for i := range jobs {
			ids = append(ids, jobs[i].Definition.ID)
		}
		if next == "" {
			return ids
		}
		cursor = next
	}
	t.Fatal("job listing did not end")
	return nil
}

// listAllRuns pages through every run of a job with the given page size.
func listAllRuns(t *testing.T, s storage.Store, jobID string, limit int) []string {
	t.Helper()
	var ids []string
	cursor := ""
	for range 100 {
		runs, next, err := s.ListRuns(context.Background(), jobID, storage.Page{Limit: limit, Cursor: cursor})
		if err != nil {
			t.Fatalf("ListRuns() = %v", err)
		}
		for i := range runs {
			ids = append(ids, runs[i].ID)
		}
		if next == "" {
			return ids
		}
		cursor = next
	}
	t.Fatal("run listing did not end")
	return nil
}

func sameRun(a, b model.RunRecord) bool {
	return a.ID == b.ID && a.JobID == b.JobID && a.ParentRunID == b.ParentRunID &&
		a.Trigger == b.Trigger && a.State == b.State && a.Reason == b.Reason &&
		a.QueuedAt.Equal(b.QueuedAt) && a.StartedAt.Equal(b.StartedAt) && a.EndedAt.Equal(b.EndedAt) &&
		a.Attempts == b.Attempts && a.Truncated == b.Truncated && a.OutputRef == b.OutputRef &&
		a.Migrated == b.Migrated
}

func sameState(a, b model.JobState) bool {
	return a.JobID == b.JobID && a.Revision == b.Revision && a.NextOccurrence.Equal(b.NextOccurrence) &&
		a.StartedRuns == b.StartedRuns && a.CurrentRunID == b.CurrentRunID && a.HasStarted == b.HasStarted &&
		a.Completed == b.Completed && a.ValidationError == b.ValidationError &&
		a.SuccessCount == b.SuccessCount && a.FailureCount == b.FailureCount &&
		a.LastSuccess.Equal(b.LastSuccess) && a.LastFailure.Equal(b.LastFailure) &&
		a.LastAttempt.Equal(b.LastAttempt)
}
