// Package repository is the data access: queries behind small types, errors the layers above can test for,
// and pagination.
package repository

import (
	"fmt"

	"gorm.io/gorm"

	"github.com/owenwexler/gotth-plus/internal/apperr"
)

// DefaultPageSize is the page size Paginate uses when it is given none.
const DefaultPageSize = 10

// maxPageSize caps a page, so one request cannot read a whole table.
const maxPageSize = 100

// The errors below are, or wrap, the ones in apperr, so apperr.Status knows each one's HTTP status.
var (
	// ErrNotFound is returned when a requested record does not exist.
	ErrNotFound = apperr.ErrNotFound

	// ErrConflict is returned when a record with the same unique key already exists.
	ErrConflict = fmt.Errorf("record already exists: %w", apperr.ErrConflict)

	// ErrInvalidInput is returned when the caller supplies a logically inconsistent request.
	ErrInvalidInput = apperr.ErrInvalidInput

	// ErrHasDependents is returned when deleting a record that is still referenced by other records.
	ErrHasDependents = fmt.Errorf("record has dependents: %w", apperr.ErrConflict)
)

// Paginate is a GORM scope that selects one page; pages count from 1.
// Example: db.Scopes(repository.Paginate(2, 10)).Find(&examples)
func Paginate(page, pageSize int) func(db *gorm.DB) *gorm.DB {
	return func(db *gorm.DB) *gorm.DB {
		if page <= 0 {
			page = 1
		}
		switch {
		case pageSize > maxPageSize:
			pageSize = maxPageSize
		case pageSize <= 0:
			pageSize = DefaultPageSize
		}

		offset := (page - 1) * pageSize
		return db.Offset(offset).Limit(pageSize)
	}
}
