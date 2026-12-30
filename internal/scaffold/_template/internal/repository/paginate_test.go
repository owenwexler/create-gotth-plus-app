package repository

import (
	"path/filepath"
	"testing"

	"github.com/owenwexler/gotth-plus/internal/database"
)

// paginated is a table of this test's own, so the test stays when the example model goes.
type paginated struct{ ID int }

func TestPaginate(t *testing.T) {
	db, err := database.ConnectDb(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&paginated{}); err != nil {
		t.Fatal(err)
	}
	rows := make([]paginated, maxPageSize+5)
	for i := range rows {
		rows[i].ID = i + 1
	}
	if err := db.Create(&rows).Error; err != nil {
		t.Fatal(err)
	}

	for _, tt := range []struct {
		name           string
		page, pageSize int
		first, count   int
	}{
		{"first page", 1, 10, 1, 10},
		{"second page", 2, 10, 11, 10},
		{"a page before the first is the first", -1, 10, 1, 10},
		{"last page", 2, maxPageSize, maxPageSize + 1, 5},
		{"past the end", 99, 10, 0, 0},
		{"no size is the default size", 1, 0, 1, DefaultPageSize},
		{"a size over the cap is the cap", 1, 5000, 1, maxPageSize},
	} {
		var got []paginated
		if err := db.Scopes(Paginate(tt.page, tt.pageSize)).Order("id").Find(&got).Error; err != nil {
			t.Fatal(err)
		}
		if len(got) != tt.count || (tt.count > 0 && got[0].ID != tt.first) {
			t.Errorf("%s: %d rows from %v, want %d from %d", tt.name, len(got), got, tt.count, tt.first)
		}
	}
}
