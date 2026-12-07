package job

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ajvb/kala/v2/internal/fakecommands"
)

// A local job's command is parsed and handed to the CommandRunner of the cache
// the job was added to.
func TestJobRunsItsCommandWithTheCachesCommandRunner(t *testing.T) {
	clk := newTestClock()
	cmds := fakecommands.New()
	cache := NewMockCache(WithClock(clk), WithCommandRunner(cmds))

	j := GetMockJobWithGenericSchedule(clk.Now())
	j.Command = `echo "hello world" again`
	j.ranChan = make(chan struct{}, 1)
	require.NoError(t, j.Init(cache))
	j.Run(cache)
	awaitJobRan(t, j)

	assert.Equal(t, [][]string{{"echo", "hello world", "again"}}, cmds.Ran())
	j.lock.RLock()
	defer j.lock.RUnlock()
	assert.Equal(t, uint(1), j.Metadata.SuccessCount)
}

// A cache keeps ExecRunner when given a nil runner; a cache that carries no
// runner, and a job that was never added to a cache, use ExecRunner too.
func TestExecRunnerIsTheDefault(t *testing.T) {
	assert.Equal(t, ExecRunner{}, NewLockFreeJobCache(&MockDB{}, WithCommandRunner(nil)).CommandRunner())
	assert.Equal(t, ExecRunner{}, NewMemoryJobCache(&MockDB{}, WithCommandRunner(nil)).CommandRunner())
	assert.Equal(t, ExecRunner{}, commandRunnerOf(cacheWithoutRunner{}))
	assert.Equal(t, ExecRunner{}, (&Job{}).commandRunner())
}

// cacheWithoutRunner is a JobCache that carries no CommandRunner.
type cacheWithoutRunner struct{ JobCache }

// Jobs loaded by a cache's Start run on the cache's clock and execute their
// commands with the cache's CommandRunner.
func TestMemoryCacheStartGivesLoadedJobsItsClockAndRunner(t *testing.T) {
	startLoaded := map[string]func(*MockDBGetAll, ...CacheOption){
		"memory": func(db *MockDBGetAll, opts ...CacheOption) {
			NewMemoryJobCache(db, opts...).Start(0)
		},
		"lock-free": func(db *MockDBGetAll, opts ...CacheOption) {
			NewLockFreeJobCache(db, opts...).Start(0, -1)
		},
	}
	for name, start := range startLoaded {
		t.Run(name, func(t *testing.T) {
			clk := newTestClock()
			cmds := fakecommands.New()
			j := GetMockJobWithGenericSchedule(clk.Now())
			j.Id = "loaded"
			j.Command = "echo loaded ok"
			require.NoError(t, j.InitDelayDuration(false))
			j.ranChan = make(chan struct{})
			db := &MockDBGetAll{response: []*Job{j}}

			start(db, WithClock(clk), WithCommandRunner(cmds))

			clk.Advance(5 * time.Minute)
			awaitJobRan(t, j)

			assert.Equal(t, [][]string{{"echo", "loaded", "ok"}}, cmds.Ran())
			j.lock.RLock()
			successes := j.Metadata.SuccessCount
			j.lock.RUnlock()
			assert.Equal(t, uint(1), successes)
		})
	}
}

// JobRunner.runCmd wraps the error returned by the CommandRunner and includes
// the trimmed command output.
func TestJobRunnerWrapsCommandErrorWithOutput(t *testing.T) {
	sentinel := errors.New("command failed")
	cmds := fakecommands.New()
	cmds.Handle("fail", func([]string) (string, error) {
		return "  partial output\n", sentinel
	})
	clk := newTestClock()
	cache := NewMockCache(WithClock(clk), WithCommandRunner(cmds))
	j := GetMockJobWithGenericSchedule(clk.Now())
	j.Command = "fail arg"
	require.NoError(t, j.Init(cache))

	runner := &JobRunner{job: j, meta: j.Metadata}
	_, err := runner.runCmd()
	require.ErrorIs(t, err, sentinel)
	assert.Contains(t, err.Error(), "partial output")
}
