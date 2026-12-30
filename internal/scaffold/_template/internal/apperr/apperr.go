// Package apperr declares the expected error conditions shared by every layer, and the one mapping from
// them to HTTP statuses. Repositories and services wrap these with fmt.Errorf("...: %w", err); handlers
// answer with Status(err), so a new error needs no new switch in every handler.
package apperr

import (
	"errors"
	"net/http"
)

var (
	// ErrNotFound means the requested record does not exist. Never use it for a failed fetch: an outage is
	// another error, so clients are not told "not found" when the database is down.
	ErrNotFound = errors.New("not found")

	// ErrInvalidInput means a request value failed validation.
	ErrInvalidInput = errors.New("invalid input")

	// ErrConflict means the request is fine but the current state refuses it, such as a duplicate.
	ErrConflict = errors.New("conflict")

	// ErrForbidden means the caller is known but not allowed to do this.
	ErrForbidden = errors.New("forbidden")
)

// Status returns the HTTP status to answer err with: 500 for anything that is not an expected condition,
// and 200 for nil. Send a generic message with it, never err.Error().
func Status(err error) int {
	var tooLarge *http.MaxBytesError

	switch {
	case err == nil:
		return http.StatusOK
	case errors.As(err, &tooLarge):
		return http.StatusRequestEntityTooLarge
	case errors.Is(err, ErrInvalidInput):
		return http.StatusBadRequest
	case errors.Is(err, ErrForbidden):
		return http.StatusForbidden
	case errors.Is(err, ErrNotFound):
		return http.StatusNotFound
	case errors.Is(err, ErrConflict):
		return http.StatusConflict
	}

	return http.StatusInternalServerError
}
