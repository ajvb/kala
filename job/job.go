package job

import (
	"bytes"
	"encoding/gob"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ajvb/kala/v2/clock"
	"github.com/ajvb/kala/v2/utils/iso8601"

	uuid "github.com/nu7hatch/gouuid"
	log "github.com/sirupsen/logrus"
)

const BASE_10 = 10

var (
	RFC3339WithoutTimezone = "2006-01-02T15:04:05"

	ErrInvalidJob       = errors.New("invalid local job: jobs must contain a name and a command field")
	ErrInvalidRemoteJob = errors.New("invalid remote job: jobs must contain a name and a url field")
	ErrInvalidJobType   = errors.New("invalid job type: supported types are 0 for local and 1 for remote")
)

type Job struct {
	Name string `json:"name"`
	Id   string `json:"id"`

	// Command to run
	// e.g. "bash /path/to/my/script.sh"
	Command string `json:"command"`

	// Email of the owner of this job
	// e.g. "admin@example.com"
	Owner string `json:"owner"`

	// Is this job disabled?
	Disabled bool `json:"disabled"`

	// Jobs that are dependent upon this one will be run after this job runs.
	DependentJobs []string `json:"dependent_jobs"`

	// List of ids of jobs that this job is dependent upon.
	ParentJobs []string `json:"parent_jobs"`

	// Job that gets run after all retries have failed consecutively
	OnFailureJob string `json:"on_failure_job"`

	// ISO 8601 String
	// e.g. "R/2014-03-08T20:00:00.000Z/PT2H"
	Schedule     string `json:"schedule"`
	scheduleTime time.Time
	// ISO 8601 Duration struct, used for scheduling
	// job after each run.
	delayDuration *iso8601.Duration

	// Number of times to schedule this job after the
	// first run.
	timesToRepeat int64

	// Number of times to retry on failed attempt for each run.
	Retries uint `json:"retries"`

	// Duration in which it is safe to retry the Job.
	Epsilon         string `json:"epsilon"`
	epsilonDuration *iso8601.Duration

	jobTimer  clock.Timer
	NextRunAt time.Time `json:"next_run_at"`

	// Templating delimiters, the left & right separated by space,
	// for example `{{ }}` or `${ }`.
	//
	// If this field is non-empty, then each time this
	// job is executed, Kala will template its main
	// content as a Go Template with the job itself as data.
	//
	// The Command is templated for local jobs,
	// and Url and Body in RemoteProperties.
	TemplateDelimiters string

	// The clock for this job; used to mock time during tests.
	// clk is set once, when the job is added to a cache, before the job is shared.
	// A job that was never added to a cache uses the real clock.
	clk clock.Clock

	// cmdRunner starts a local job's command. Like clk, it is set when the job
	// is added to a cache; a job that was never added to one uses ExecRunner.
	cmdRunner CommandRunner

	// If the job is disabled (or the system inoperative) and we pass
	// the scheduled run point, when the job becomes active again,
	// normally the job will run immediately.
	// With this setting on, it will not run immediately, but will wait
	// until the next scheduled run time comes along.
	ResumeAtNextScheduledTime bool `json:"resume_at_next_scheduled_time"`

	// Meta data about successful and failed runs.
	Metadata Metadata `json:"metadata"`

	// Type of the job
	JobType jobType `json:"type"`

	// Custom properties for the remote job type
	RemoteProperties RemoteProperties `json:"remote_properties"`

	// Collection of Job Stats
	Stats []*JobStat `json:"stats"`

	lock sync.RWMutex

	deleted bool

	// Says if a job has been executed right numbers of time
	// and should not been executed again in the future
	IsDone bool `json:"is_done"`

	// The job will send on this channel when it's done running; used for tests.
	// Note that if the job should be rescheduled, it will send on this channel
	// when it's done rescheduling rather than when the job is done running.
	// That's most useful for testing the scheduling aspect of jobs.
	ranChan chan struct{}

	// Used for testing schedules.
	succeedInstantly bool
}

type jobType int

const (
	LocalJob jobType = iota
	RemoteJob
)

// RemoteProperties Custom properties for the remote job type
type RemoteProperties struct {
	Url    string `json:"url"`
	Method string `json:"method"`

	// A body to attach to the http request
	Body string `json:"body"`

	// A list of headers to add to http request (e.g. [{"key": "charset", "value": "UTF-8"}])
	Headers http.Header `json:"headers"`

	// A timeout property for the http request in seconds
	Timeout int `json:"timeout"`

	// A list of expected response codes (e.g. [200, 201])
	ExpectedResponseCodes []int `json:"expected_response_codes"`
}

type Metadata struct {
	SuccessCount         uint      `json:"success_count"`
	LastSuccess          time.Time `json:"last_success"`
	ErrorCount           uint      `json:"error_count"`
	LastError            time.Time `json:"last_error"`
	LastAttemptedRun     time.Time `json:"last_attempted_run"`
	NumberOfFinishedRuns uint      `json:"number_of_finished_runs"`
}

// Bytes returns the byte representation of the Job.
func (j *Job) Bytes() ([]byte, error) {
	buff := new(bytes.Buffer)
	enc := gob.NewEncoder(buff)
	err := enc.Encode(j)
	if err != nil {
		return nil, err
	}
	return buff.Bytes(), nil
}

// NewFromBytes returns a Job instance from a byte representation.
func NewFromBytes(b []byte) (*Job, error) {
	j := &Job{}

	buf := bytes.NewBuffer(b)
	err := gob.NewDecoder(buf).Decode(j)
	if err != nil {
		return nil, err
	}

	return j, nil
}

// Init fills in the protected fields and parses the iso8601 notation.
// It also adds the job to the Cache
func (j *Job) Init(cache JobCache) error {
	j.lock.Lock()
	defer j.lock.Unlock()

	j.clk = clockOf(cache)
	j.cmdRunner = commandRunnerOf(cache)

	// validate job type and params
	err := j.validation()
	if err != nil {
		return err
	}

	u4, err := uuid.NewV4()
	if err != nil {
		log.Errorf("Error occurred when generating uuid: %s", err)
		return err
	}
	j.Id = u4.String()

	// Verify the job's parents before adding it to the cache. Otherwise a
	// missing parent leaves a child that the API reported as rejected.
	parentJobs := make([]*Job, 0, len(j.ParentJobs))
	for _, p := range j.ParentJobs {
		parentJob, err := cache.Get(p)
		if err != nil {
			return err
		}
		parentJobs = append(parentJobs, parentJob)
	}

	// Add Job to the cache.
	j.lock.Unlock()
	err = cache.Set(j)
	j.lock.Lock()
	if err != nil {
		return err
	}

	if len(parentJobs) != 0 {
		// Add new job to parent jobs
		for _, parentJob := range parentJobs {
			parentJob.DependentJobs = append(parentJob.DependentJobs, j.Id)
		}

		return nil
	}

	// TODO: Delete from cache after running.
	if j.Schedule == "" {
		// If schedule is empty, its a one-off job.
		go j.Run(cache)
		return nil
	}

	j.lock.Unlock()
	err = j.InitDelayDuration(true)
	j.lock.Lock()
	if err != nil {
		j.lock.Unlock()
		_ = cache.Delete(j.Id)
		j.lock.Lock()
		return err
	}

	j.lock.Unlock()
	j.StartWaiting(cache, false)

	j.lock.Lock()

	return nil
}

// InitDelayDuration is used to parsed the iso8601 Schedule notation into its relevant fields in the Job struct.
// If checkTime is true, then it will return an error if the Scheduled time has passed.
func (j *Job) InitDelayDuration(checkTime bool) error {
	j.lock.Lock()
	defer j.lock.Unlock()

	if j.Schedule == "" {
		return nil
	}

	var err error
	splitTime := strings.Split(j.Schedule, "/")
	if len(splitTime) != 3 { //nolint:mnd
		return fmt.Errorf(
			"schedule not formatted correctly: it should look like R/2014-03-08T20:00:00Z/PT2H",
		)
	}

	// Handle Repeat Amount
	if splitTime[0] == "R" {
		// Repeat forever
		j.timesToRepeat = -1
	} else {
		// A repeat part with no "R" in it (for example "X") has no second element
		// after splitting, so check before indexing.
		repeatParts := strings.Split(splitTime[0], "R")
		if len(repeatParts) < 2 { //nolint:mnd
			return fmt.Errorf(
				"schedule repeat part %q must be R or R<number>: it should look like R/2014-03-08T20:00:00Z/PT2H",
				splitTime[0],
			)
		}
		j.timesToRepeat, err = strconv.ParseInt(repeatParts[1], BASE_10, 0)
		if err != nil {
			log.Errorf("Error converting timesToRepeat to an int: %s", err)
			return err
		}
	}

	j.scheduleTime, err = time.Parse(time.RFC3339, splitTime[1])
	if err != nil {
		j.scheduleTime, err = time.Parse(RFC3339WithoutTimezone, splitTime[1])
		if err != nil {
			log.Errorf("Error converting scheduleTime to a time.Time: %s", err)
			return err
		}
	}
	if checkTime {
		diff := j.scheduleTime.Sub(j.clock().Now())
		if diff < 0 {
			return fmt.Errorf("Job %s:%s cannot be scheduled %s ago", j.Name, j.Id, diff.String())
		}
	}
	log.Debugf("Job %s:%s scheduled", j.Name, j.Id)
	log.Debugf("Starting %s will repeat for %d", j.scheduleTime, j.timesToRepeat)

	if j.timesToRepeat != 0 {
		j.delayDuration, err = iso8601.FromString(splitTime[2])
		if err != nil {
			log.Errorf("Error converting delayDuration to a iso8601.Duration: %s", err)
			return err
		}
		log.Debugf("Delay duration is %s", j.delayDuration.RelativeTo(j.clock().Now()))
	}

	if j.Epsilon != "" {
		j.epsilonDuration, err = iso8601.FromString(j.Epsilon)
		if err != nil {
			log.Errorf("Error converting j.Epsilon to iso8601.Duration: %s", err)
			return err
		}
	}
	return nil
}

// StartWaiting begins a timer for when it should execute the Jobs .Run() method.
func (j *Job) StartWaiting(cache JobCache, justRan bool) {
	waitDuration := j.GetWaitDuration()

	j.lock.Lock()
	if j.Disabled || j.deleted {
		if j.jobTimer != nil {
			j.jobTimer.Stop()
		}
		ran := j.ranChan
		j.lock.Unlock()
		if justRan && ran != nil {
			ran <- struct{}{}
		}
		return
	}

	if j.jobTimer != nil {
		j.jobTimer.Stop()
	}

	log.Infof("Job %s:%s repeating in %s", j.Name, j.Id, waitDuration)

	j.NextRunAt = j.clock().Now().Add(waitDuration)

	// Run the job in its own goroutine: a long job must not block the clock that
	// fired the timer (the real clock already calls f in its own goroutine; a
	// fake clock calls it from Advance).
	jobRun := func() { go j.Run(cache) }
	j.jobTimer = j.clock().AfterFunc(waitDuration, jobRun)
	ran := j.ranChan
	j.lock.Unlock()

	if justRan && ran != nil {
		ran <- struct{}{}
	}
}

func (j *Job) GetWaitDuration() time.Duration {
	j.lock.RLock()
	defer j.lock.RUnlock()

	now := j.clock().Now()
	waitDuration := time.Duration(j.scheduleTime.UnixNano() - now.UnixNano())

	// Only treat a zero wait as the initial run before the job has run; on a
	// fake clock, Now() can still equal scheduleTime right after the first run.
	if waitDuration > 0 || (waitDuration == 0 && j.Metadata.LastAttemptedRun.IsZero()) {
		return waitDuration
	}

	if j.timesToRepeat == 0 {
		return 0
	}

	if j.ResumeAtNextScheduledTime {

		// In cases where the scheduled point is very long ago,
		// and the delayDuration interval is very small,
		// it can take an extremely long time to compute the next scheduled run time.
		// One potential case (programmer error) is having the scheduleTime be zero.
		// (This would be due to not calling InitDelayDuration on a job.)
		// For now, we spot this and handle it as a special case.
		if j.scheduleTime.IsZero() {
			return 0
		}

		newRunPoint := j.scheduleTime
		if j.Metadata.LastAttemptedRun.IsZero() {
			for newRunPoint.Before(now) {
				newRunPoint = j.delayDuration.Add(newRunPoint)
			}
		} else {
			for !newRunPoint.After(now) {
				newRunPoint = j.delayDuration.Add(newRunPoint)
			}
		}

		return newRunPoint.Sub(now)
	}

	if j.Metadata.LastAttemptedRun.IsZero() {
		waitDuration = j.delayDuration.RelativeTo(now)
	} else {
		lastRun := j.Metadata.LastAttemptedRun
		// Needs to be recalculated each time because of Months.
		lastRun = j.delayDuration.Add(lastRun)
		waitDuration = lastRun.Sub(now)
	}

	return waitDuration
}

// Disable stops the job from running by stopping its jobTimer. It also sets Job.Disabled to true,
// which is reflected in the UI.
func (j *Job) Disable(cache JobCache) error {
	return cache.Disable(j)
}

func (j *Job) Enable(cache JobCache) error {
	return cache.Enable(j)
}

// DeleteFromParentJobs goes through and deletes the current job from any parent jobs.
func (j *Job) DeleteFromParentJobs(cache JobCache) error {
	j.lock.Lock()
	defer j.lock.Unlock()

	for _, p := range j.ParentJobs {
		parentJob, err := cache.Get(p)

		if err != nil {
			return err
		}

		parentJob.lock.Lock()

		ndx := 0
		for i, id := range parentJob.DependentJobs {
			if id == j.Id {
				ndx = i
				break
			}
		}
		parentJob.DependentJobs = append(
			parentJob.DependentJobs[:ndx], parentJob.DependentJobs[ndx+1:]...,
		)
		err = cache.Set(parentJob)
		if err != nil {
			return err
		}
		parentJob.lock.Unlock()
	}

	return nil
}

// DeleteFromDependentJobs
func (j *Job) DeleteFromDependentJobs(cache JobCache) error {
	j.lock.RLock()
	defer j.lock.RUnlock()

	for _, id := range j.DependentJobs {
		childJob, err := cache.Get(id)
		if err != nil {
			return err
		}

		// If there are no other parent jobs, delete this job.
		if len(childJob.ParentJobs) == 1 {
			log.Infof("Deleting child %s", id)
			_ = cache.Delete(childJob.Id)
			continue
		}

		childJob.lock.Lock()

		ndx := 0
		for i, id := range childJob.ParentJobs {
			if id == j.Id {
				ndx = i
				break
			}
		}
		childJob.ParentJobs = append(
			childJob.ParentJobs[:ndx], childJob.ParentJobs[ndx+1:]...,
		)

		childJob.lock.Unlock()

	}

	return nil
}

// Runs the on failure job, if it exists. Does not lock the parent job - it is up to you to do this
// however you want
func (j *Job) RunOnFailureJob(cache JobCache) {
	if j.OnFailureJob != "" {
		onFailureJob, cacheErr := cache.Get(j.OnFailureJob)
		if cacheErr == ErrJobDoesntExist {
			log.Errorf("Error retrieving dependent job with id of %s", j.OnFailureJob)
		} else {
			onFailureJob.Run(cache)
		}
	}
}

func (j *Job) Run(cache JobCache) {

	_, err := cache.Get(j.Id)
	if errors.Is(err, ErrJobDoesntExist) {
		log.Infof("Job %s with id %s tried to run, but exited early because it has been deleted", j.Name, j.Id)
		return
	}

	j.lock.RLock()
	jobRunner := &JobRunner{job: j, meta: j.Metadata}
	j.lock.RUnlock()

	newStat, newMeta, err := jobRunner.Run(cache)
	if err != nil {
		j.lock.RLock()
		j.RunOnFailureJob(cache)
		j.lock.RUnlock()
	}

	j.lock.Lock()
	if j.deleted {
		ran := j.ranChan
		j.lock.Unlock()
		if ran != nil {
			ran <- struct{}{}
		}
		return
	}
	j.Metadata = newMeta
	if newStat != nil {
		j.Stats = append(j.Stats, newStat)
	}

	// Kinda annoying and inefficient that it needs to be done this way.
	// Some refactoring is probably in order.

	j.lock.Unlock()
	j.lock.RLock()
	if err := cache.Set(j); err != nil {
		log.Errorf("Job %s with id %s ran, but the results couldn't be persisted: %v", j.Name, j.Id, err)
	}
	j.lock.RUnlock()
	j.lock.Lock()

	var ran chan struct{}
	switch {
	case j.deleted:
		ran = j.ranChan
	case j.ShouldStartWaiting():
		go j.StartWaiting(cache, true)
	default:
		j.IsDone = true
		ran = j.ranChan
	}

	j.lock.Unlock()

	if ran != nil {
		ran <- struct{}{}
	}
}

func (j *Job) StopTimer() {
	j.lock.Lock()
	defer j.lock.Unlock()

	if j.jobTimer != nil {
		j.jobTimer.Stop()
	}
}

func (j *Job) RunCmd() (string, error) {
	j.lock.RLock()
	defer j.lock.RUnlock()

	jobRunner := &JobRunner{job: j}
	return jobRunner.runCmd()
}

func (j *Job) hasFixedRepetitions() bool {
	return j.timesToRepeat != -1
}

func (j *Job) ShouldStartWaiting() bool {
	if j.Disabled {
		return false
	}

	if j.hasFixedRepetitions() && int(j.timesToRepeat) < len(j.Stats) {
		return false
	}
	return true
}

func (j *Job) validation() error {
	var err error
	switch {
	case j.JobType == LocalJob && (j.Name == "" || j.Command == ""):
		err = ErrInvalidJob
	case j.JobType == RemoteJob && (j.Name == "" || j.RemoteProperties.Url == ""):
		err = ErrInvalidRemoteJob
	case j.JobType != LocalJob && j.JobType != RemoteJob:
		err = ErrInvalidJobType
	default:
		return nil
	}
	log.Errorf("%s", err)
	return err
}

// commandRunner returns the job's CommandRunner: the one it got from its
// cache, or ExecRunner if it never had one.
func (j *Job) commandRunner() CommandRunner {
	if j.cmdRunner == nil {
		return ExecRunner{}
	}
	return j.cmdRunner
}

// clock returns the job's clock: the one it got from its cache, or the real
// clock if it never had one.
func (j *Job) clock() clock.Clock {
	if j.clk == nil {
		return clock.Real{}
	}
	return j.clk
}

// Type alias for the recursive call
type RJob Job

// need this to fix race condition
func (j *Job) MarshalJSON() ([]byte, error) {
	j.lock.RLock()
	defer j.lock.RUnlock()
	return json.Marshal((*RJob)(j))
}

// Compare reports whether j and other are the same job: every exported field is
// equal (times are compared as instants, and a nil slice equals an empty one).
// Unexported fields such as the lock, the timer and the clock are ignored. If
// the jobs differ, the error names each field that differs and its two values.
// It returns an error and false if either job is nil.
func (j *Job) Compare(other *Job) (bool, error) {
	if j == nil || other == nil {
		return false, errors.New("cannot compare a nil job")
	}
	if j == other {
		return true, nil
	}
	j.lock.RLock()
	defer j.lock.RUnlock()
	other.lock.RLock()
	defer other.lock.RUnlock()

	var diffs []string
	compareExported("", reflect.ValueOf(j).Elem(), reflect.ValueOf(other).Elem(), &diffs)
	if len(diffs) > 0 {
		return false, fmt.Errorf("the jobs differ: %s", strings.Join(diffs, "; "))
	}
	return true, nil
}

var timeType = reflect.TypeOf(time.Time{})

// compareExported adds to diffs one entry for each exported field (or element)
// of a and b that differs. name is the path to a and b, for example "Metadata".
func compareExported(name string, a, b reflect.Value, diffs *[]string) {
	switch {
	case a.Type() == timeType:
		ta, tb := a.Interface().(time.Time), b.Interface().(time.Time)
		if !ta.Equal(tb) {
			*diffs = append(*diffs, fmt.Sprintf("%s: %v != %v", name, ta, tb))
		}
	case a.Kind() == reflect.Struct:
		for i := 0; i < a.NumField(); i++ {
			if !a.Type().Field(i).IsExported() {
				continue
			}
			field := a.Type().Field(i).Name
			if name != "" {
				field = name + "." + field
			}
			compareExported(field, a.Field(i), b.Field(i), diffs)
		}
	case a.Kind() == reflect.Pointer:
		switch {
		case a.IsNil() != b.IsNil():
			*diffs = append(*diffs, fmt.Sprintf("%s: %v != %v", name, a.Interface(), b.Interface()))
		case !a.IsNil():
			compareExported(name, a.Elem(), b.Elem(), diffs)
		}
	case a.Kind() == reflect.Slice:
		if a.Len() != b.Len() {
			*diffs = append(*diffs, fmt.Sprintf("%s: length %d != %d", name, a.Len(), b.Len()))
			return
		}
		for i := 0; i < a.Len(); i++ {
			compareExported(fmt.Sprintf("%s[%d]", name, i), a.Index(i), b.Index(i), diffs)
		}
	case a.Kind() == reflect.Map:
		if !reflect.DeepEqual(a.Interface(), b.Interface()) && (a.Len() != 0 || b.Len() != 0) {
			*diffs = append(*diffs, fmt.Sprintf("%s: %v != %v", name, a.Interface(), b.Interface()))
		}
	default:
		if !reflect.DeepEqual(a.Interface(), b.Interface()) {
			*diffs = append(*diffs, fmt.Sprintf("%s: %v != %v", name, a.Interface(), b.Interface()))
		}
	}
}
