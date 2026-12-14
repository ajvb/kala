package model

import "time"

// RunTrigger describes what initiated a job run.
type RunTrigger string

// Supported RunTrigger values.
const (
	TriggerSchedule   RunTrigger = "schedule"
	TriggerManual     RunTrigger = "manual"
	TriggerDependency RunTrigger = "dependency"
	TriggerUnknown    RunTrigger = "unknown"
)

// Valid reports whether t is a known run trigger.
func (t RunTrigger) Valid() bool {
	switch t {
	case TriggerSchedule, TriggerManual, TriggerDependency, TriggerUnknown:
		return true
	default:
		return false
	}
}

// RunState describes the lifecycle state of a single job run.
type RunState string

// Supported RunState values.
const (
	RunQueued      RunState = "queued"
	RunRunning     RunState = "running"
	RunSucceeded   RunState = "succeeded"
	RunFailed      RunState = "failed"
	RunSkipped     RunState = "skipped"
	RunInterrupted RunState = "interrupted"
	RunCancelled   RunState = "cancelled" //nolint:misspell // run state wire value uses "cancelled"
)

// Valid reports whether s is a known run state.
func (s RunState) Valid() bool {
	switch s {
	case RunQueued, RunRunning, RunSucceeded, RunFailed, RunSkipped, RunInterrupted, RunCancelled:
		return true
	default:
		return false
	}
}

// IsTerminal reports whether s is a final run state that cannot transition further.
func (s RunState) IsTerminal() bool {
	switch s {
	case RunSucceeded, RunFailed, RunSkipped, RunInterrupted, RunCancelled:
		return true
	default:
		return false
	}
}

// RunRecord captures the lifecycle and metadata of one execution of a job.
type RunRecord struct {
	ID          string
	JobID       string
	ParentRunID string
	Trigger     RunTrigger
	State       RunState
	Reason      string
	QueuedAt    time.Time
	StartedAt   time.Time
	EndedAt     time.Time
	Attempts    int
	Truncated   bool
	OutputRef   string
	Migrated    bool
}
