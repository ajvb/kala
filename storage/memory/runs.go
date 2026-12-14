package memory

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strconv"

	"github.com/ajvb/kala/v2/model"
	"github.com/ajvb/kala/v2/storage"
)

func (s *Store) run(id string) (*runEntry, error) {
	e, ok := s.runs[id]
	if !ok {
		return nil, fmt.Errorf("%w: run %q", storage.ErrNotFound, id)
	}
	return e, nil
}

// CreateRun implements storage.RunStore.
func (s *Store) CreateRun(ctx context.Context, rec model.RunRecord) error {
	unlock, err := s.lock(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	if err := validateRun(rec); err != nil {
		return err
	}
	if _, ok := s.runs[rec.ID]; ok {
		return fmt.Errorf("%w: run %q", storage.ErrAlreadyExists, rec.ID)
	}
	s.runSeq++
	s.runs[rec.ID] = &runEntry{rec: rec, seq: s.runSeq}
	return nil
}

// UpdateRun implements storage.RunStore.
func (s *Store) UpdateRun(ctx context.Context, rec model.RunRecord) error {
	unlock, err := s.lock(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	if err := validateRun(rec); err != nil {
		return err
	}
	e, err := s.run(rec.ID)
	if err != nil {
		return err
	}
	if e.rec.JobID != rec.JobID {
		return fmt.Errorf("%w: run %q belongs to another job", storage.ErrConflict, rec.ID)
	}
	if e.rec.State.IsTerminal() {
		return fmt.Errorf("%w: run %q is already %s", storage.ErrConflict, rec.ID, e.rec.State)
	}
	rec.Truncated = rec.Truncated || e.rec.Truncated
	e.rec = rec
	return nil
}

// GetRun implements storage.RunStore.
func (s *Store) GetRun(ctx context.Context, id string) (model.RunRecord, error) {
	unlock, err := s.rlock(ctx)
	if err != nil {
		return model.RunRecord{}, err
	}
	defer unlock()
	e, err := s.run(id)
	if err != nil {
		return model.RunRecord{}, err
	}
	return e.rec, nil
}

// ListRuns implements storage.RunStore.
func (s *Store) ListRuns(ctx context.Context, jobID string, page storage.Page) ([]model.RunRecord, string, error) {
	unlock, err := s.rlock(ctx)
	if err != nil {
		return nil, "", err
	}
	defer unlock()
	before := ^uint64(0)
	if page.Cursor != "" {
		if before, err = parseSeqCursor(page.Cursor); err != nil {
			return nil, "", err
		}
	}
	var matches []*runEntry
	for _, e := range s.runs {
		if e.rec.JobID == jobID && e.seq < before {
			matches = append(matches, e)
		}
	}
	slices.SortFunc(matches, func(a, b *runEntry) int {
		switch {
		case a.seq > b.seq:
			return -1
		case a.seq < b.seq:
			return 1
		default:
			return 0
		}
	})
	limit := page.EffectiveLimit()
	next := ""
	if len(matches) > limit {
		matches = matches[:limit]
		next = encodeCursor(strconv.FormatUint(matches[limit-1].seq, 10))
	}
	out := make([]model.RunRecord, len(matches))
	for i, e := range matches {
		out[i] = e.rec
	}
	return out, next, nil
}

// DeleteRuns implements storage.RunStore.
func (s *Store) DeleteRuns(ctx context.Context, jobID string) error {
	unlock, err := s.lock(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	for id, e := range s.runs {
		if e.rec.JobID == jobID {
			delete(s.runs, id)
		}
	}
	return nil
}

// AppendOutput implements storage.RunStore.
func (s *Store) AppendOutput(ctx context.Context, runID string, data []byte) error {
	unlock, err := s.lock(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	e, err := s.run(runID)
	if err != nil {
		return err
	}
	room := s.maxOutput - int64(len(e.output))
	if int64(len(data)) > room {
		data = data[:max(room, 0)]
		e.rec.Truncated = true
	}
	e.output = append(e.output, data...)
	return nil
}

// ReadOutput implements storage.RunStore.
func (s *Store) ReadOutput(ctx context.Context, runID string) (io.ReadCloser, error) {
	unlock, err := s.rlock(ctx)
	if err != nil {
		return nil, err
	}
	defer unlock()
	e, err := s.run(runID)
	if err != nil {
		return nil, err
	}
	return bytesReader(e.output), nil
}
