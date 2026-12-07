// Tests for scheduling code.
package job

import (
	"testing"
	"time"

	log "github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var getWaitDurationTableTests = []struct {
	Job              *Job
	JobFunc          func() *Job
	ExpectedDuration time.Duration
	Name             string
}{
	{
		JobFunc: func() *Job {
			return &Job{
				// Schedule time is passed
				Schedule: "R/2015-10-17T11:44:54.389361-07:00/PT10S",
				Metadata: Metadata{
					LastAttemptedRun: time.Now(),
				},
			}
		},
		ExpectedDuration: 10 * time.Second,
		Name:             "Passed time, 10 seconds",
	},
	{
		JobFunc: func() *Job {
			return &Job{
				// Schedule time is passed
				Schedule: "R/2015-10-17T11:44:54.389361-07:00/PT1M",
				Metadata: Metadata{
					LastAttemptedRun: time.Now(),
				},
			}
		},
		ExpectedDuration: time.Minute,
		Name:             "Passed time, 1 minute",
	},
	{
		JobFunc: func() *Job {
			return &Job{
				// Schedule time is passed, no repetitions
				Schedule: "R0/2015-10-17T11:44:54.389361-07:00/",
				Metadata: Metadata{
					LastAttemptedRun: time.Time{},
				},
			}
		},
		ExpectedDuration: 0 * time.Second,
		Name:             "Passed time, 0 seconds",
	},
	{
		JobFunc: func() *Job {
			return &Job{
				// Schedule time is passed
				Schedule: "R/2015-10-17T11:44:54.389361-07:00/P1D",
				Metadata: Metadata{
					LastAttemptedRun: time.Now(),
				},
			}
		},
		ExpectedDuration: 24 * time.Hour,
		Name:             "Passed time, 1 day",
	},
}

func TestGetWatiDuration(t *testing.T) {
	for _, testStruct := range getWaitDurationTableTests {
		testStruct.Job = testStruct.JobFunc()
		err := testStruct.Job.InitDelayDuration(false)
		assert.NoError(t, err)
		actualDuration := testStruct.Job.GetWaitDuration()
		log.Warnf("LastAttempted: %s", testStruct.Job.Metadata.LastAttemptedRun)
		assert.InDelta(t, float64(testStruct.ExpectedDuration), float64(actualDuration), float64(time.Millisecond*50), "Test of "+testStruct.Name)
	}
}

// GetWaitDuration returns 0 when Now equals scheduleTime before any run, and
// advances by the interval once LastAttemptedRun is recorded even if clock
// time has not moved on.
func TestGetWaitDurationNowEqualsScheduleBoundary(t *testing.T) {
	for _, resumeAtNext := range []bool{false, true} {
		name := "from_last_run"
		if resumeAtNext {
			name = "resume_at_next_scheduled_time"
		}
		t.Run(name, func(t *testing.T) {
			clk := newTestClock()
			j := GetMockRecurringJobWithSchedule(clk.Now(), "PT10S")
			j.clk = clk
			j.ResumeAtNextScheduledTime = resumeAtNext
			require.NoError(t, j.InitDelayDuration(false))

			assert.Equal(t, time.Duration(0), j.GetWaitDuration())

			j.Metadata.LastAttemptedRun = clk.Now()
			assert.Equal(t, 10*time.Second, j.GetWaitDuration())
		})
	}
}
