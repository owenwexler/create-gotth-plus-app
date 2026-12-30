package repository

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/google/uuid"

	"github.com/owenwexler/gotth-plus/internal/database"
	"github.com/owenwexler/gotth-plus/internal/model"
)

func TestExampleRepository(t *testing.T) {
	db, err := database.ConnectDb(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Example{}); err != nil {
		t.Fatal(err)
	}

	repo := NewExampleRepository(db)
	ctx := context.Background()

	examples := make([]model.Example, 0, DefaultPageSize+2)
	for i := 0; i < DefaultPageSize+2; i++ {
		examples = append(examples, model.Example{ID: uuid.New(), Name: "example"})
	}
	if err := repo.CreateMultiple(ctx, examples); err != nil {
		t.Fatal(err)
	}

	for page, want := range map[int]int{1: DefaultPageSize, 2: 2, 3: 0} {
		got, err := repo.GetAll(ctx, page)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != want {
			t.Errorf("page %d: %d rows, want %d", page, len(got), want)
		}
	}

	if _, err := repo.GetByID(ctx, uuid.New()); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetByID(unknown) = %v, want ErrNotFound", err)
	}
}
