// Package memory provides an in-memory implementation of storage.Store.
//
// It is the reference implementation for the shared contract suite in
// storage/storagetest. It is meant for demos and tests: all data is lost when
// the process exits.
package memory

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strconv"
	"sync"

	"github.com/ajvb/kala/v2/model"
	"github.com/ajvb/kala/v2/storage"
)

// DefaultMaxOutputBytes is the per-run output cap used when WithMaxOutputBytes
// is not given.
const DefaultMaxOutputBytes int64 = 1 << 20

// StartupWarning is the message logged by LogStartupWarning.
const StartupWarning = "using the in-memory store: all jobs and runs are lost when the process exits; " +
	"it is for demos and tests only"

// Option configures a Store.
type Option func(*Store)

// WithMaxOutputBytes sets the per-run output cap. Values that are not
// positive keep the default.
func WithMaxOutputBytes(n int64) Option {
	return func(s *Store) {
		if n > 0 {
			s.maxOutput = n
		}
	}
}

type runEntry struct {
	rec    model.RunRecord
	seq    uint64
	output []byte
}

// Store keeps jobs and runs in memory. It is safe for concurrent use.
type Store struct {
	mu        sync.RWMutex
	closed    bool
	maxOutput int64
	jobs      map[string]storage.Job
	runs      map[string]*runEntry
	runSeq    uint64
}

var _ storage.Store = (*Store)(nil)

// New returns an empty Store.
func New(opts ...Option) *Store {
	s := &Store{
		maxOutput: DefaultMaxOutputBytes,
		jobs:      make(map[string]storage.Job),
		runs:      make(map[string]*runEntry),
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// LogStartupWarning logs that data is lost on exit. It uses the default logger
// when l is nil.
func (s *Store) LogStartupWarning(l *slog.Logger) {
	if l == nil {
		l = slog.Default()
	}
	l.Warn(StartupWarning)
}

// lock takes the write lock after checking ctx and the closed flag.
func (s *Store) lock(ctx context.Context) (unlock func(), err error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("memory store: %w", err)
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil, storage.ErrClosed
	}
	return s.mu.Unlock, nil
}

// rlock takes the read lock after checking ctx and the closed flag.
func (s *Store) rlock(ctx context.Context) (unlock func(), err error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("memory store: %w", err)
	}
	s.mu.RLock()
	if s.closed {
		s.mu.RUnlock()
		return nil, storage.ErrClosed
	}
	return s.mu.RUnlock, nil
}

// Ping implements storage.Store.
func (s *Store) Ping(ctx context.Context) error {
	unlock, err := s.rlock(ctx)
	if err != nil {
		return err
	}
	unlock()
	return nil
}

// Close implements storage.Store.
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	s.jobs = nil
	s.runs = nil
	return nil
}

func cloneJob(j storage.Job) storage.Job {
	j.Definition = j.Definition.Clone()
	return j
}

func encodeCursor(v string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(v))
}

func decodeCursor(c string) (string, error) {
	b, err := base64.RawURLEncoding.DecodeString(c)
	if err != nil {
		return "", storage.ErrInvalidCursor
	}
	return string(b), nil
}

func validateRun(rec model.RunRecord) error {
	var errs model.ValidationErrors
	if rec.ID == "" {
		errs.Add("id", "", "is required")
	}
	if rec.JobID == "" {
		errs.Add("job_id", "", "is required")
	}
	if !rec.Trigger.Valid() {
		errs.Add("trigger", "", "is not a known trigger")
	}
	if !rec.State.Valid() {
		errs.Add("state", "", "is not a known state")
	}
	return errs.Err()
}

func bytesReader(b []byte) io.ReadCloser {
	return io.NopCloser(bytes.NewReader(slices.Clone(b)))
}

func parseSeqCursor(c string) (uint64, error) {
	raw, err := decodeCursor(c)
	if err != nil {
		return 0, err
	}
	n, err := strconv.ParseUint(raw, 10, 64)
	if err != nil {
		return 0, storage.ErrInvalidCursor
	}
	return n, nil
}
