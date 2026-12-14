package memory

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/ajvb/kala/v2/model"
	"github.com/ajvb/kala/v2/storage"
)

// checkParents returns ErrParentNotFound if a parent of def that is not in
// known is not stored.
func (s *Store) checkParents(def model.JobDefinition, known []string) error {
	for _, p := range def.Parents {
		if slices.Contains(known, p) {
			continue
		}
		if _, ok := s.jobs[p]; !ok {
			return fmt.Errorf("%w: %w: %q", storage.ErrNotFound, storage.ErrParentNotFound, p)
		}
	}
	return nil
}

// validateJob runs the definition's own checks and also requires an ID.
func validateJob(def model.JobDefinition) error {
	var errs model.ValidationErrors
	if def.ID == "" {
		errs.Add("id", "", "is required")
	}
	var found *model.ValidationErrors
	if errors.As(def.Validate(), &found) {
		errs.Errors = append(errs.Errors, found.Errors...)
	}
	return errs.Err()
}

// CreateJob implements storage.JobStore.
func (s *Store) CreateJob(ctx context.Context, def model.JobDefinition) (storage.Job, error) {
	unlock, err := s.lock(ctx)
	if err != nil {
		return storage.Job{}, err
	}
	defer unlock()
	if err := validateJob(def); err != nil {
		return storage.Job{}, err
	}
	if _, ok := s.jobs[def.ID]; ok {
		return storage.Job{}, fmt.Errorf("%w: job %q", storage.ErrAlreadyExists, def.ID)
	}
	if err := s.checkParents(def, nil); err != nil {
		return storage.Job{}, err
	}
	job := storage.Job{
		Definition: def.Clone(),
		State:      model.JobState{JobID: def.ID, Revision: 1},
	}
	s.jobs[def.ID] = job
	return cloneJob(job), nil
}

// GetJob implements storage.JobStore.
func (s *Store) GetJob(ctx context.Context, id string) (storage.Job, error) {
	unlock, err := s.rlock(ctx)
	if err != nil {
		return storage.Job{}, err
	}
	defer unlock()
	job, ok := s.jobs[id]
	if !ok {
		return storage.Job{}, fmt.Errorf("%w: job %q", storage.ErrNotFound, id)
	}
	return cloneJob(job), nil
}

// UpdateJob implements storage.JobStore.
func (s *Store) UpdateJob(ctx context.Context, def model.JobDefinition, revision uint64) (storage.Job, error) {
	unlock, err := s.lock(ctx)
	if err != nil {
		return storage.Job{}, err
	}
	defer unlock()
	if err := validateJob(def); err != nil {
		return storage.Job{}, err
	}
	job, ok := s.jobs[def.ID]
	if !ok {
		return storage.Job{}, fmt.Errorf("%w: job %q", storage.ErrNotFound, def.ID)
	}
	if job.State.Revision != revision {
		return storage.Job{}, fmt.Errorf("%w: %w: job %q is at revision %d, not %d",
			storage.ErrConflict, storage.ErrStaleRevision, def.ID, job.State.Revision, revision)
	}
	if job.Definition.Type != def.Type {
		return storage.Job{}, fmt.Errorf("%w: job %q type cannot change", storage.ErrConflict, def.ID)
	}
	if err := s.checkParents(def, job.Definition.Parents); err != nil {
		return storage.Job{}, err
	}
	job.Definition = def.Clone()
	job.State.Revision++
	s.jobs[def.ID] = job
	return cloneJob(job), nil
}

// SaveState implements storage.JobStore.
func (s *Store) SaveState(ctx context.Context, state model.JobState) error {
	unlock, err := s.lock(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	job, ok := s.jobs[state.JobID]
	if !ok {
		return fmt.Errorf("%w: job %q", storage.ErrNotFound, state.JobID)
	}
	state.Revision = job.State.Revision
	job.State = state
	s.jobs[state.JobID] = job
	return nil
}

// DeleteJob implements storage.JobStore.
func (s *Store) DeleteJob(ctx context.Context, id string) error {
	unlock, err := s.lock(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	if _, ok := s.jobs[id]; !ok {
		return fmt.Errorf("%w: job %q", storage.ErrNotFound, id)
	}
	delete(s.jobs, id)
	return nil
}

// ListJobs implements storage.JobStore.
func (s *Store) ListJobs(ctx context.Context, page storage.Page) ([]storage.Job, string, error) {
	unlock, err := s.rlock(ctx)
	if err != nil {
		return nil, "", err
	}
	defer unlock()
	after := ""
	if page.Cursor != "" {
		if after, err = decodeCursor(page.Cursor); err != nil {
			return nil, "", err
		}
	}
	ids := slices.Sorted(maps.Keys(s.jobs))
	start := 0
	if page.Cursor != "" {
		i, found := slices.BinarySearch(ids, after)
		start = i
		if found {
			start++
		}
	}
	end := min(start+page.EffectiveLimit(), len(ids))
	out := make([]storage.Job, 0, end-start)
	for _, id := range ids[start:end] {
		out = append(out, cloneJob(s.jobs[id]))
	}
	next := ""
	if end < len(ids) {
		next = encodeCursor(ids[end-1])
	}
	return out, next, nil
}

// ListChildren implements storage.JobStore.
func (s *Store) ListChildren(ctx context.Context, parentID string) ([]storage.Job, error) {
	unlock, err := s.rlock(ctx)
	if err != nil {
		return nil, err
	}
	defer unlock()
	var out []storage.Job
	for _, id := range slices.Sorted(maps.Keys(s.jobs)) {
		if slices.Contains(s.jobs[id].Definition.Parents, parentID) {
			out = append(out, cloneJob(s.jobs[id]))
		}
	}
	return out, nil
}
