// Package storage defines the persistence interfaces used by the scheduler:
// one for job definitions and state, one for run records and run output.
//
// Every method takes a context. Before doing anything else a method returns
// the context's error if it is cancelled, then ErrClosed if the store is
// closed; arguments are validated after that. Values passed in and returned are
// copies, so callers may modify them without affecting stored data. Times are
// stored with at least millisecond precision and compared with time.Time.Equal.
package storage

import (
	"context"
	"errors"
	"io"

	"github.com/ajvb/kala/v2/model"
)

// Sentinel errors returned by stores. Callers match them with errors.Is.
var (
	// ErrNotFound reports that the requested job or run does not exist.
	ErrNotFound = errors.New("not found")
	// ErrAlreadyExists reports that a job or run with the same ID exists.
	ErrAlreadyExists = errors.New("already exists")
	// ErrConflict reports a stale revision or a forbidden change. A stale
	// revision is reported as ErrConflict and ErrStaleRevision together.
	ErrConflict = errors.New("conflict")
	// ErrStaleRevision reports that an update named a revision other than the
	// stored one. Retrying with a fresh read can succeed.
	ErrStaleRevision = errors.New("stale revision")
	// ErrParentNotFound reports that a job names a parent that is not stored.
	// It is returned together with ErrNotFound.
	ErrParentNotFound = errors.New("parent job not found")
	// ErrClosed reports that the store has been closed.
	ErrClosed = errors.New("store closed")
	// ErrInvalidCursor reports a pagination cursor the store did not issue.
	ErrInvalidCursor = errors.New("invalid cursor")
)

const (
	// DefaultPageLimit is the page size used when Page.Limit is not positive.
	DefaultPageLimit = 100
	// MaxPageLimit is the largest page size a store returns.
	MaxPageLimit = 1000
)

// Page selects one page of a listing. An empty Cursor starts at the beginning.
type Page struct {
	Limit  int
	Cursor string
}

// EffectiveLimit returns the page size to use: DefaultPageLimit when Limit is
// not positive, and at most MaxPageLimit.
func (p Page) EffectiveLimit() int {
	switch {
	case p.Limit <= 0:
		return DefaultPageLimit
	case p.Limit > MaxPageLimit:
		return MaxPageLimit
	default:
		return p.Limit
	}
}

// Job is a stored job: its definition and its scheduler-managed state.
type Job struct {
	Definition model.JobDefinition
	State      model.JobState
}

// JobStore persists job definitions and job state.
//
// The definition revision starts at 1 and increases by one on every
// successful UpdateJob. Saving state never changes the revision.
type JobStore interface {
	// CreateJob validates and stores def with a new state at revision 1.
	// It returns model.ErrValidation if def is invalid or has no ID,
	// ErrAlreadyExists if the ID is taken, and ErrParentNotFound (with
	// ErrNotFound) if a parent job does not exist. Nothing is stored when it
	// fails.
	CreateJob(ctx context.Context, def model.JobDefinition) (Job, error)

	// GetJob returns the job with the given ID, or ErrNotFound.
	GetJob(ctx context.Context, id string) (Job, error)

	// UpdateJob replaces the definition of def.ID if the stored revision
	// equals revision, and returns the job with the new revision. It returns
	// ErrStaleRevision (with ErrConflict) on a stale revision, ErrNotFound if
	// the job does not exist, ErrParentNotFound (with ErrNotFound) if a parent
	// that def newly adds does not exist, and model.ErrValidation if def is
	// invalid. The job type cannot change (ErrConflict). Parents already
	// listed by the stored definition are not checked again, so a job whose
	// parent was deleted can still be updated.
	UpdateJob(ctx context.Context, def model.JobDefinition, revision uint64) (Job, error)

	// SaveState replaces the scheduler-managed state of state.JobID without
	// changing the definition or its revision. The stored Revision field wins
	// over the one in state. It returns ErrNotFound if the job does not exist.
	// The last save wins, so one component must own all state writes.
	SaveState(ctx context.Context, state model.JobState) error

	// DeleteJob removes the job and its state. Runs are not removed; use
	// RunStore.DeleteRuns. Children that list the job as a parent are not
	// changed.
	DeleteJob(ctx context.Context, id string) error

	// ListJobs returns jobs ordered by ID, and the cursor of the next page
	// (empty when there is none).
	ListJobs(ctx context.Context, page Page) ([]Job, string, error)

	// ListChildren returns the jobs that list parentID as a parent, ordered
	// by ID.
	ListChildren(ctx context.Context, parentID string) ([]Job, error)
}

// RunStore persists run records and their captured output. A run need not
// refer to a stored job, and deleting a job does not delete its runs.
type RunStore interface {
	// CreateRun stores a new record. It returns model.ErrValidation when the
	// ID or job ID is empty or the trigger or state is not valid, and
	// ErrAlreadyExists if the run ID is taken.
	CreateRun(ctx context.Context, rec model.RunRecord) error

	// UpdateRun replaces the record with the same ID. The job ID cannot
	// change, and a record in a terminal state is frozen (even an identical
	// update); both return ErrConflict. No other transition is checked. Once
	// Truncated is set it stays set. It returns ErrNotFound for an unknown ID.
	UpdateRun(ctx context.Context, rec model.RunRecord) error

	// GetRun returns the record with the given ID, or ErrNotFound.
	GetRun(ctx context.Context, id string) (model.RunRecord, error)

	// ListRuns returns the runs of a job, most recently created first (the
	// order of CreateRun calls, not any time field), and the cursor of the
	// next page (empty when there is none).
	ListRuns(ctx context.Context, jobID string, page Page) ([]model.RunRecord, string, error)

	// DeleteRuns removes every run of a job together with its output.
	DeleteRuns(ctx context.Context, jobID string) error

	// AppendOutput adds data to the run's output, whatever the run's state.
	// Once the store's output cap is reached the excess is dropped and the
	// record's Truncated flag is set. It returns ErrNotFound for an unknown
	// run.
	AppendOutput(ctx context.Context, runID string, data []byte) error

	// ReadOutput returns a reader over a snapshot of the run's output; appends
	// made after it is opened do not change it. The caller must close it. It
	// returns ErrNotFound for an unknown run.
	ReadOutput(ctx context.Context, runID string) (io.ReadCloser, error)
}

// Store is a complete storage backend.
type Store interface {
	JobStore
	RunStore

	// Ping reports whether the store can serve requests.
	Ping(ctx context.Context) error

	// Close releases the store's resources. It is safe to call more than
	// once; calls made after the first Close have no effect.
	Close() error
}
