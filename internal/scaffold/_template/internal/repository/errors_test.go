package repository

import (
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/owenwexler/gotth-plus/internal/apperr"
)

// Every error a repository returns has a status of its own, wrapped or not. One that is missing from the
// mapping would be answered with 500.
func TestErrorsHaveAStatus(t *testing.T) {
	for err, want := range map[error]int{
		nil:                         http.StatusOK,
		ErrNotFound:                 http.StatusNotFound,
		ErrInvalidInput:             http.StatusBadRequest,
		ErrConflict:                 http.StatusConflict,
		ErrHasDependents:            http.StatusConflict,
		apperr.ErrForbidden:         http.StatusForbidden,
		&http.MaxBytesError{}:       http.StatusRequestEntityTooLarge,
		errors.New("database down"): http.StatusInternalServerError,
	} {
		if got := apperr.Status(err); got != want {
			t.Errorf("Status(%v) = %d, want %d", err, got, want)
		}
		if err == nil {
			continue
		}
		if got := apperr.Status(fmt.Errorf("load task: %w", err)); got != want {
			t.Errorf("Status(wrapped %v) = %d, want %d", err, got, want)
		}
	}
}
