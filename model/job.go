package model

import (
	"maps"
	"path"
	"slices"
	"strings"
	"time"
)

const (
	delimiterPartCount = 2
	minHTTPStatus      = 100
	maxHTTPStatus      = 599
	fieldRemote        = "remote"
	fieldParents       = "parents"
	errMustNotBeNeg    = "must not be negative"
	errLocalOnlyOnRem  = "not allowed for remote jobs"
)

// JobType identifies how a job executes.
type JobType string

// Supported JobType values.
const (
	JobTypeLocal  JobType = "local"
	JobTypeRemote JobType = "remote"
)

// Valid reports whether t is a known job type.
func (t JobType) Valid() bool {
	return t == JobTypeLocal || t == JobTypeRemote
}

// MisfirePolicy controls how missed scheduled occurrences are handled.
type MisfirePolicy string

// Supported MisfirePolicy values.
const (
	MisfireRunOnce MisfirePolicy = "run_once"
	MisfireSkip    MisfirePolicy = "skip"
)

// Valid reports whether p is a known misfire policy.
func (p MisfirePolicy) Valid() bool {
	return p == MisfireRunOnce || p == MisfireSkip
}

// OverlapPolicy controls what happens when a job triggers while already running.
type OverlapPolicy string

// Supported OverlapPolicy values.
const (
	OverlapSkip  OverlapPolicy = "skip"
	OverlapAllow OverlapPolicy = "allow"
)

// Valid reports whether p is a known overlap policy.
func (p OverlapPolicy) Valid() bool {
	return p == OverlapSkip || p == OverlapAllow
}

// RetryBackoff selects how retry delays grow between attempts.
type RetryBackoff string

// Supported RetryBackoff values.
const (
	RetryBackoffFixed             RetryBackoff = "fixed"
	RetryBackoffExponentialJitter RetryBackoff = "exponential_jitter"
)

// Valid reports whether b is a known retry backoff strategy.
func (b RetryBackoff) Valid() bool {
	return b == RetryBackoffFixed || b == RetryBackoffExponentialJitter
}

// RemoteConfig holds HTTP request settings for a remote job.
type RemoteConfig struct {
	URL                 string
	Method              string
	Headers             map[string]string
	Body                string
	Timeout             time.Duration
	ExpectedStatusCodes []int
	FollowRedirects     bool
}

// Clone returns a deep copy of r, or nil if r is nil.
func (r *RemoteConfig) Clone() *RemoteConfig {
	if r == nil {
		return nil
	}
	cp := *r
	cp.Headers = maps.Clone(r.Headers)
	cp.ExpectedStatusCodes = slices.Clone(r.ExpectedStatusCodes)
	return &cp
}

// JobDefinition is the user-configured specification of a job.
// It is plain data with no locks, timers, or runtime state.
type JobDefinition struct {
	ID                 string
	Name               string
	Owner              string
	Type               JobType
	Command            string
	Remote             *RemoteConfig
	Schedule           string
	Cron               string
	Timezone           string
	Misfire            MisfirePolicy
	Timeout            time.Duration
	Overlap            OverlapPolicy
	Retries            int
	RetryDelay         time.Duration
	RetryBackoff       RetryBackoff
	RetryMaxDelay      time.Duration
	Epsilon            time.Duration
	Env                map[string]string
	WorkingDir         string
	RunAsUser          string
	Parents            []string
	OnFailureJob       string
	Disabled           bool
	TemplateDelimiters string
}

// Clone returns a deep copy of d with independent maps, slices, and remote config.
func (d JobDefinition) Clone() JobDefinition {
	cp := d
	cp.Remote = d.Remote.Clone()
	cp.Env = maps.Clone(d.Env)
	cp.Parents = slices.Clone(d.Parents)
	return cp
}

// Validate checks structural invariants on d and returns a *ValidationErrors
// wrapping ErrValidation if any field is invalid.
func (d JobDefinition) Validate() error {
	var errs ValidationErrors
	if strings.TrimSpace(d.Name) == "" {
		errs.Add("name", "", "is required")
	}
	d.validateType(&errs)
	d.validateSchedule(&errs)
	d.validateExecution(&errs)
	d.validateContext(&errs)
	return errs.Err()
}

func (d JobDefinition) validateType(errs *ValidationErrors) {
	switch d.Type {
	case JobTypeLocal:
		if strings.TrimSpace(d.Command) == "" {
			errs.Add("command", "", "is required for local jobs")
		}
		if d.Remote != nil {
			errs.Add(fieldRemote, "", "not allowed for local jobs")
		}
	case JobTypeRemote:
		if strings.TrimSpace(d.Command) != "" {
			errs.Add("command", "", errLocalOnlyOnRem)
		}
		d.validateRemote(errs)
	default:
		errs.Add("type", "", "must be local or remote")
	}
}

func (d JobDefinition) validateRemote(errs *ValidationErrors) {
	if d.Remote == nil {
		errs.Add(fieldRemote, "", "is required for remote jobs")
		return
	}
	if strings.TrimSpace(d.Remote.URL) == "" {
		errs.Add(fieldRemote, "url", "is required")
	}
	if d.Remote.Timeout < 0 {
		errs.Add(fieldRemote, "timeout", errMustNotBeNeg)
	}
	for k := range d.Remote.Headers {
		if strings.TrimSpace(k) == "" {
			errs.Add(fieldRemote, "headers", "header names must not be empty")
			break
		}
	}
	for _, code := range d.Remote.ExpectedStatusCodes {
		if code < minHTTPStatus || code > maxHTTPStatus {
			errs.Add(fieldRemote, "expected_status_codes", "status codes must be between 100 and 599")
			break
		}
	}
}

func (d JobDefinition) validateSchedule(errs *ValidationErrors) {
	hasSchedule := strings.TrimSpace(d.Schedule) != ""
	hasCron := strings.TrimSpace(d.Cron) != ""
	if hasSchedule && hasCron {
		errs.Add("cron", "", "cannot be set together with schedule")
	}
	if strings.TrimSpace(d.Timezone) != "" && !hasCron {
		errs.Add("timezone", "", "can only be set with a cron expression")
	}
	if len(d.Parents) > 0 && (hasSchedule || hasCron) {
		errs.Add(fieldParents, "", "cannot be combined with a schedule or cron expression")
	}
	d.validateRelations(errs)
	if d.Misfire != "" && !d.Misfire.Valid() {
		errs.Add("misfire", "", "must be run_once or skip")
	}
}

func (d JobDefinition) validateRelations(errs *ValidationErrors) {
	seen := make(map[string]struct{}, len(d.Parents))
	for _, p := range d.Parents {
		if strings.TrimSpace(p) == "" {
			errs.Add(fieldParents, "", "parent IDs must not be empty")
			break
		}
		if d.ID != "" && p == d.ID {
			errs.Add(fieldParents, "", "cannot reference the job itself")
			break
		}
		if _, dup := seen[p]; dup {
			errs.Add(fieldParents, "", "must not contain duplicate parent IDs")
			break
		}
		seen[p] = struct{}{}
	}
	if d.OnFailureJob != "" && strings.TrimSpace(d.OnFailureJob) == "" {
		errs.Add("on_failure_job", "", "must not be whitespace")
	} else if d.ID != "" && d.OnFailureJob == d.ID {
		errs.Add("on_failure_job", "", "cannot reference the job itself")
	}
}

func (d JobDefinition) validateExecution(errs *ValidationErrors) {
	if d.Overlap != "" && !d.Overlap.Valid() {
		errs.Add("overlap", "", "must be skip or allow")
	}
	if d.RetryBackoff != "" && !d.RetryBackoff.Valid() {
		errs.Add("retry_backoff", "", "must be fixed or exponential_jitter")
	}
	if d.Retries < 0 {
		errs.Add("retries", "", errMustNotBeNeg)
	}
	if d.Timeout < 0 {
		errs.Add("timeout", "", errMustNotBeNeg)
	}
	if d.RetryDelay < 0 {
		errs.Add("retry_delay", "", errMustNotBeNeg)
	}
	if d.RetryMaxDelay < 0 {
		errs.Add("retry_max_delay", "", errMustNotBeNeg)
	}
	if d.RetryDelay > 0 && d.RetryMaxDelay > 0 && d.RetryMaxDelay < d.RetryDelay {
		errs.Add("retry_max_delay", "", "must not be less than retry_delay")
	}
	if d.Epsilon < 0 {
		errs.Add("epsilon", "", errMustNotBeNeg)
	}
}

func (d JobDefinition) validateContext(errs *ValidationErrors) {
	switch d.Type {
	case JobTypeRemote:
		if len(d.Env) > 0 {
			errs.Add("env", "", errLocalOnlyOnRem)
		}
		if d.WorkingDir != "" {
			errs.Add("working_dir", "", errLocalOnlyOnRem)
		}
		if d.RunAsUser != "" {
			errs.Add("run_as_user", "", errLocalOnlyOnRem)
		}
	case JobTypeLocal:
		for k := range d.Env {
			if k == "" || strings.ContainsRune(k, '=') {
				errs.Add("env", "", "variable names must be non-empty and must not contain '='")
				break
			}
		}
		if d.WorkingDir != "" && !path.IsAbs(d.WorkingDir) {
			errs.Add("working_dir", "", "must be an absolute path")
		}
	}
	if d.TemplateDelimiters != "" {
		parts := strings.Split(d.TemplateDelimiters, " ")
		if len(parts) != delimiterPartCount || parts[0] == "" || parts[1] == "" {
			errs.Add("template_delimiters", "", "must be two space-separated non-empty tokens")
		}
	}
}

// JobState holds scheduler-managed runtime state for a job.
// It is stored separately from JobDefinition so running a job never changes
// the definition's revision.
type JobState struct {
	JobID           string
	Revision        uint64
	NextOccurrence  time.Time
	StartedRuns     int64
	CurrentRunID    string
	HasStarted      bool
	Completed       bool
	ValidationError string
	SuccessCount    int64
	FailureCount    int64
	LastSuccess     time.Time
	LastFailure     time.Time
	LastAttempt     time.Time
}
