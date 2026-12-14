package model

import (
	"errors"
	"fmt"
	"strings"
)

// ErrValidation is the sentinel error wrapped by ValidationErrors.
var ErrValidation = errors.New("validation failed")

// FieldError describes a single validation failure on a named field and
// optional sub-part.
type FieldError struct {
	Field   string
	Part    string
	Message string
}

// Error formats the field error as "field.part: message", "field: message", or
// "message" if Field is empty.
func (e FieldError) Error() string {
	switch {
	case e.Field == "":
		return e.Message
	case e.Part != "":
		return fmt.Sprintf("%s.%s: %s", e.Field, e.Part, e.Message)
	default:
		return fmt.Sprintf("%s: %s", e.Field, e.Message)
	}
}

// ValidationErrors collects one or more FieldError values from validating a
// model value.
type ValidationErrors struct {
	Errors []FieldError
}

// Add appends a field error for field, optional part, and message.
func (e *ValidationErrors) Add(field, part, message string) {
	e.Errors = append(e.Errors, FieldError{
		Field:   field,
		Part:    part,
		Message: message,
	})
}

// Err returns nil when no errors were recorded, or e otherwise.
func (e *ValidationErrors) Err() error {
	if e == nil || len(e.Errors) == 0 {
		return nil
	}
	return e
}

// Error returns a human-readable summary of all recorded field errors.
func (e *ValidationErrors) Error() string {
	if e == nil || len(e.Errors) == 0 {
		return ErrValidation.Error()
	}
	parts := make([]string, len(e.Errors))
	for i, fe := range e.Errors {
		parts[i] = fe.Error()
	}
	return strings.Join(parts, "; ")
}

// Unwrap returns ErrValidation so callers can match with errors.Is.
func (e *ValidationErrors) Unwrap() error {
	return ErrValidation
}
