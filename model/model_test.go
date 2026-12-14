package model_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ajvb/kala/v2/model"
)

func TestModelTypesArePlainData(t *testing.T) {
	types := []reflect.Type{
		reflect.TypeFor[model.JobDefinition](),
		reflect.TypeFor[model.RemoteConfig](),
		reflect.TypeFor[model.JobState](),
		reflect.TypeFor[model.RunRecord](),
	}
	for _, root := range types {
		t.Run(root.Name(), func(t *testing.T) {
			assertPlainData(t, root, root.Name(), map[reflect.Type]bool{})
		})
	}
}

func assertPlainData(t *testing.T, typ reflect.Type, path string, seen map[reflect.Type]bool) {
	t.Helper()
	for typ.Kind() == reflect.Pointer || typ.Kind() == reflect.Slice || typ.Kind() == reflect.Array {
		typ = typ.Elem()
	}
	if typ.Kind() == reflect.Map {
		assertPlainData(t, typ.Key(), path+"[key]", seen)
		assertPlainData(t, typ.Elem(), path+"[val]", seen)
		return
	}
	assert.NotEqual(t, reflect.Chan, typ.Kind(), "%s must not contain channels", path)
	assert.NotEqual(t, reflect.Func, typ.Kind(), "%s must not contain functions", path)
	assert.NotEqual(t, reflect.Interface, typ.Kind(), "%s must not contain interfaces", path)

	pkg := typ.PkgPath()
	assert.False(t, pkg == "sync" || strings.HasPrefix(pkg, "sync/"), "%s must not contain sync type %s", path, typ)
	assert.False(t, pkg == "time" && (typ.Name() == "Timer" || typ.Name() == "Ticker"), "%s must not contain %s", path, typ)

	if typ == reflect.TypeFor[time.Time]() || typ.Kind() != reflect.Struct || seen[typ] {
		return
	}
	seen[typ] = true
	for i := range typ.NumField() {
		f := typ.Field(i)
		assert.True(t, f.IsExported(), "%s.%s must be exported plain data", path, f.Name)
		assertPlainData(t, f.Type, path+"."+f.Name, seen)
	}
}

func TestJobDefinitionAndJobStateAreSeparateTypes(t *testing.T) {
	defType := reflect.TypeFor[model.JobDefinition]()
	stateType := reflect.TypeFor[model.JobState]()

	assert.NotEqual(t, defType, stateType)
	for _, stateField := range []string{
		"Revision",
		"NextOccurrence",
		"StartedRuns",
		"CurrentRunID",
		"HasStarted",
		"Completed",
		"ValidationError",
		"SuccessCount",
		"FailureCount",
		"LastSuccess",
		"LastFailure",
		"LastAttempt",
	} {
		_, inDef := defType.FieldByName(stateField)
		_, inState := stateType.FieldByName(stateField)
		assert.False(t, inDef, "JobDefinition must not hold runtime state field %s", stateField)
		assert.True(t, inState, "JobState must hold runtime state field %s", stateField)
	}
}

func TestJobDefinitionCloneIsIndependent(t *testing.T) {
	orig := model.JobDefinition{
		ID:      "job-1",
		Name:    "backup",
		Type:    model.JobTypeRemote,
		Parents: []string{"p1", "p2"},
		Env:     map[string]string{"A": "1"},
		Remote: &model.RemoteConfig{
			URL:                 "https://example.com/hook",
			Method:              "POST",
			Headers:             map[string]string{"X-Token": "secret"},
			ExpectedStatusCodes: []int{200, 201},
		},
	}

	cloned := orig.Clone()
	cloned.Parents[0] = "changed"
	cloned.Env["A"] = "2"
	cloned.Remote.Headers["X-Token"] = "other"
	cloned.Remote.ExpectedStatusCodes[0] = 500

	assert.Equal(t, []string{"p1", "p2"}, orig.Parents)
	assert.Equal(t, map[string]string{"A": "1"}, orig.Env)
	assert.Equal(t, map[string]string{"X-Token": "secret"}, orig.Remote.Headers)
	assert.Equal(t, []int{200, 201}, orig.Remote.ExpectedStatusCodes)

	var nilRemote *model.RemoteConfig
	assert.Nil(t, nilRemote.Clone())
}

func TestEnumValidationAndRunStateTerminality(t *testing.T) {
	assert.True(t, model.JobTypeLocal.Valid())
	assert.True(t, model.JobTypeRemote.Valid())
	assert.False(t, model.JobType("other").Valid())

	assert.True(t, model.MisfireRunOnce.Valid())
	assert.True(t, model.MisfireSkip.Valid())
	assert.False(t, model.MisfirePolicy("retry").Valid())

	assert.True(t, model.OverlapSkip.Valid())
	assert.True(t, model.OverlapAllow.Valid())
	assert.False(t, model.OverlapPolicy("queue_one").Valid())

	assert.True(t, model.RetryBackoffFixed.Valid())
	assert.True(t, model.RetryBackoffExponentialJitter.Valid())
	assert.False(t, model.RetryBackoff("linear").Valid())

	for _, tr := range []model.RunTrigger{
		model.TriggerSchedule,
		model.TriggerManual,
		model.TriggerDependency,
		model.TriggerUnknown,
	} {
		assert.True(t, tr.Valid(), "trigger %s", tr)
	}
	assert.False(t, model.RunTrigger("cron").Valid())

	nonTerminal := []model.RunState{model.RunQueued, model.RunRunning}
	terminal := []model.RunState{
		model.RunSucceeded,
		model.RunFailed,
		model.RunSkipped,
		model.RunInterrupted,
		model.RunCancelled,
	}
	for _, s := range nonTerminal {
		assert.True(t, s.Valid(), "state %s", s)
		assert.False(t, s.IsTerminal(), "state %s should not be terminal", s)
	}
	for _, s := range terminal {
		assert.True(t, s.Valid(), "state %s", s)
		assert.True(t, s.IsTerminal(), "state %s should be terminal", s)
	}
	assert.False(t, model.RunState("unknown").Valid())
	assert.False(t, model.RunState("unknown").IsTerminal())
}

func TestValidationErrorsFormattingAndUnwrapping(t *testing.T) {
	var nilErrs *model.ValidationErrors
	assert.NoError(t, nilErrs.Err())
	assert.Equal(t, model.ErrValidation.Error(), nilErrs.Error())
	assert.Equal(t, "bad value", model.FieldError{Message: "bad value"}.Error())

	var empty model.ValidationErrors
	assert.NoError(t, empty.Err())
	assert.Equal(t, model.ErrValidation.Error(), empty.Error())

	var single model.ValidationErrors
	single.Add("schedule", "repeat", "must be R or R<number>")
	err := single.Err()
	require.Error(t, err)
	assert.ErrorIs(t, err, model.ErrValidation)
	assert.Equal(t, "schedule.repeat: must be R or R<number>", err.Error())

	var multi model.ValidationErrors
	multi.Add("name", "", "is required")
	multi.Add("schedule", "duration", "invalid ISO 8601 duration")
	err = multi.Err()
	require.Error(t, err)
	assert.ErrorIs(t, err, model.ErrValidation)
	assert.Equal(t, "name: is required; schedule.duration: invalid ISO 8601 duration", err.Error())

	var target *model.ValidationErrors
	require.True(t, errors.As(err, &target))
	require.Len(t, target.Errors, 2)
	assert.Equal(t, model.FieldError{Field: "name", Message: "is required"}, target.Errors[0])
	assert.Equal(t, model.FieldError{Field: "schedule", Part: "duration", Message: "invalid ISO 8601 duration"}, target.Errors[1])
}

func TestJobDefinitionValidate(t *testing.T) {
	validLocal := func() model.JobDefinition {
		return model.JobDefinition{
			ID:         "job-1",
			Name:       "daily-backup",
			Type:       model.JobTypeLocal,
			Command:    "/usr/bin/backup",
			Schedule:   "R/2030-01-01T00:00:00Z/P1D",
			Misfire:    model.MisfireRunOnce,
			Overlap:    model.OverlapSkip,
			WorkingDir: "/tmp",
			Env:        map[string]string{"MODE": "fast"},
		}
	}
	validRemote := func() model.JobDefinition {
		return model.JobDefinition{
			ID:   "job-2",
			Name: "webhook",
			Type: model.JobTypeRemote,
			Cron: "0 9 * * *",
			Remote: &model.RemoteConfig{
				URL:    "https://example.com/hook",
				Method: "POST",
			},
		}
	}

	t.Run("valid local job", func(t *testing.T) {
		assert.NoError(t, validLocal().Validate())
	})
	t.Run("valid remote job", func(t *testing.T) {
		assert.NoError(t, validRemote().Validate())
	})
	t.Run("valid one-off local job with empty policies", func(t *testing.T) {
		j := model.JobDefinition{
			Name:               "once",
			Type:               model.JobTypeLocal,
			Command:            "echo hi",
			TemplateDelimiters: "<% %>",
		}
		assert.NoError(t, j.Validate())
	})

	cases := []struct {
		name      string
		mutate    func() model.JobDefinition
		wantField string
		wantPart  string
	}{
		{
			name: "missing name",
			mutate: func() model.JobDefinition {
				j := validLocal()
				j.Name = "   "
				return j
			},
			wantField: "name",
		},
		{
			name: "invalid job type",
			mutate: func() model.JobDefinition {
				j := validLocal()
				j.Type = "script"
				return j
			},
			wantField: "type",
		},
		{
			name: "local job missing command",
			mutate: func() model.JobDefinition {
				j := validLocal()
				j.Command = ""
				return j
			},
			wantField: "command",
		},
		{
			name: "local job with remote config",
			mutate: func() model.JobDefinition {
				j := validLocal()
				j.Remote = &model.RemoteConfig{URL: "https://example.com"}
				return j
			},
			wantField: "remote",
		},
		{
			name: "remote job missing remote config",
			mutate: func() model.JobDefinition {
				j := validRemote()
				j.Remote = nil
				return j
			},
			wantField: "remote",
		},
		{
			name: "remote job missing URL",
			mutate: func() model.JobDefinition {
				j := validRemote()
				j.Remote.URL = ""
				return j
			},
			wantField: "remote",
			wantPart:  "url",
		},
		{
			name: "remote job with local-only fields",
			mutate: func() model.JobDefinition {
				j := validRemote()
				j.Env = map[string]string{"FOO": "bar"}
				return j
			},
			wantField: "env",
		},
		{
			name: "remote job with working_dir",
			mutate: func() model.JobDefinition {
				j := validRemote()
				j.WorkingDir = "/tmp"
				return j
			},
			wantField: "working_dir",
		},
		{
			name: "remote job with run_as_user",
			mutate: func() model.JobDefinition {
				j := validRemote()
				j.RunAsUser = "nobody"
				return j
			},
			wantField: "run_as_user",
		},
		{
			name: "both schedule and cron set",
			mutate: func() model.JobDefinition {
				j := validLocal()
				j.Cron = "0 * * * *"
				return j
			},
			wantField: "cron",
		},
		{
			name: "parents with schedule",
			mutate: func() model.JobDefinition {
				j := validLocal()
				j.Parents = []string{"parent-1"}
				return j
			},
			wantField: "parents",
		},
		{
			name: "self-parent reference",
			mutate: func() model.JobDefinition {
				j := validLocal()
				j.Schedule = ""
				j.Parents = []string{j.ID}
				return j
			},
			wantField: "parents",
		},
		{
			name: "invalid misfire policy",
			mutate: func() model.JobDefinition {
				j := validLocal()
				j.Misfire = "invalid"
				return j
			},
			wantField: "misfire",
		},
		{
			name: "invalid overlap policy",
			mutate: func() model.JobDefinition {
				j := validLocal()
				j.Overlap = "queue_one"
				return j
			},
			wantField: "overlap",
		},
		{
			name: "invalid retry backoff",
			mutate: func() model.JobDefinition {
				j := validLocal()
				j.RetryBackoff = "linear"
				return j
			},
			wantField: "retry_backoff",
		},
		{
			name: "negative retries",
			mutate: func() model.JobDefinition {
				j := validLocal()
				j.Retries = -1
				return j
			},
			wantField: "retries",
		},
		{
			name: "negative timeout",
			mutate: func() model.JobDefinition {
				j := validLocal()
				j.Timeout = -time.Second
				return j
			},
			wantField: "timeout",
		},
		{
			name: "relative working_dir",
			mutate: func() model.JobDefinition {
				j := validLocal()
				j.WorkingDir = "relative/path"
				return j
			},
			wantField: "working_dir",
		},
		{
			name: "env key containing equals",
			mutate: func() model.JobDefinition {
				j := validLocal()
				j.Env = map[string]string{"BAD=KEY": "1"}
				return j
			},
			wantField: "env",
		},
		{
			name: "remote job with command",
			mutate: func() model.JobDefinition {
				j := validRemote()
				j.Command = "echo hi"
				return j
			},
			wantField: "command",
		},
		{
			name: "remote job negative timeout",
			mutate: func() model.JobDefinition {
				j := validRemote()
				j.Remote.Timeout = -time.Second
				return j
			},
			wantField: "remote",
			wantPart:  "timeout",
		},
		{
			name: "negative retry_delay",
			mutate: func() model.JobDefinition {
				j := validLocal()
				j.RetryDelay = -time.Second
				return j
			},
			wantField: "retry_delay",
		},
		{
			name: "negative retry_max_delay",
			mutate: func() model.JobDefinition {
				j := validLocal()
				j.RetryMaxDelay = -time.Second
				return j
			},
			wantField: "retry_max_delay",
		},
		{
			name: "negative epsilon",
			mutate: func() model.JobDefinition {
				j := validLocal()
				j.Epsilon = -time.Second
				return j
			},
			wantField: "epsilon",
		},
		{
			name: "empty env key",
			mutate: func() model.JobDefinition {
				j := validLocal()
				j.Env = map[string]string{"": "1"}
				return j
			},
			wantField: "env",
		},
		{
			name: "remote job empty header key",
			mutate: func() model.JobDefinition {
				j := validRemote()
				j.Remote.Headers = map[string]string{" ": "v"}
				return j
			},
			wantField: "remote",
			wantPart:  "headers",
		},
		{
			name: "remote job invalid expected status code",
			mutate: func() model.JobDefinition {
				j := validRemote()
				j.Remote.ExpectedStatusCodes = []int{200, 999}
				return j
			},
			wantField: "remote",
			wantPart:  "expected_status_codes",
		},
		{
			name: "timezone without cron",
			mutate: func() model.JobDefinition {
				j := validLocal()
				j.Timezone = "America/New_York"
				return j
			},
			wantField: "timezone",
		},
		{
			name: "empty parent ID",
			mutate: func() model.JobDefinition {
				j := validLocal()
				j.Schedule = ""
				j.Parents = []string{" "}
				return j
			},
			wantField: "parents",
		},
		{
			name: "duplicate parent ID",
			mutate: func() model.JobDefinition {
				j := validLocal()
				j.Schedule = ""
				j.Parents = []string{"p1", "p1"}
				return j
			},
			wantField: "parents",
		},
		{
			name: "whitespace on_failure_job",
			mutate: func() model.JobDefinition {
				j := validLocal()
				j.OnFailureJob = "   "
				return j
			},
			wantField: "on_failure_job",
		},
		{
			name: "self on_failure_job",
			mutate: func() model.JobDefinition {
				j := validLocal()
				j.OnFailureJob = j.ID
				return j
			},
			wantField: "on_failure_job",
		},
		{
			name: "retry_max_delay less than retry_delay",
			mutate: func() model.JobDefinition {
				j := validLocal()
				j.RetryDelay = 10 * time.Second
				j.RetryMaxDelay = 5 * time.Second
				return j
			},
			wantField: "retry_max_delay",
		},
		{
			name: "invalid template delimiters trailing space",
			mutate: func() model.JobDefinition {
				j := validLocal()
				j.TemplateDelimiters = "{{ "
				return j
			},
			wantField: "template_delimiters",
		},
		{
			name: "invalid template delimiters too many tokens",
			mutate: func() model.JobDefinition {
				j := validLocal()
				j.TemplateDelimiters = "a b c"
				return j
			},
			wantField: "template_delimiters",
		},
		{
			name: "invalid template delimiters",
			mutate: func() model.JobDefinition {
				j := validLocal()
				j.TemplateDelimiters = "{{"
				return j
			},
			wantField: "template_delimiters",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.mutate().Validate()
			require.ErrorIs(t, err, model.ErrValidation)

			var ve *model.ValidationErrors
			require.True(t, errors.As(err, &ve))
			found := false
			for _, fe := range ve.Errors {
				if fe.Field == tc.wantField && fe.Part == tc.wantPart {
					found = true
					assert.NotEmpty(t, fe.Message)
				}
			}
			assert.True(t, found, "expected field error (%q, %q), got %+v", tc.wantField, tc.wantPart, ve.Errors)
		})
	}
}
