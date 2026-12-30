package database

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// slowQuery is how long a query may take before it is logged.
const slowQuery = 200 * time.Millisecond

// queryLogger sends GORM's log through slog, so it has the same format as every other line and text from a
// request cannot start a line of its own. GORM's default writes plain text with the parameter values
// inside the SQL. Here the SQL keeps its placeholders (ParamsFilter), so no value reaches the log.
type queryLogger struct{}

var (
	_ logger.Interface  = queryLogger{}
	_ gorm.ParamsFilter = queryLogger{}
)

// Raw(...).Scan and Row take another path in GORM: it renders the SQL through this package variable before
// the logger sees it, so the values have to be dropped there as well.
func init() {
	logger.RecorderParamsFilter = queryLogger{}.ParamsFilter
}

// LogMode implements logger.Interface. The level is slog's to decide.
func (l queryLogger) LogMode(logger.LogLevel) logger.Interface { return l }

func (queryLogger) Info(ctx context.Context, msg string, args ...any) {
	slog.InfoContext(ctx, "gorm: "+msg, "args", args)
}

func (queryLogger) Warn(ctx context.Context, msg string, args ...any) {
	slog.WarnContext(ctx, "gorm: "+msg, "args", args)
}

func (queryLogger) Error(ctx context.Context, msg string, args ...any) {
	slog.ErrorContext(ctx, "gorm: "+msg, "args", args)
}

// ParamsFilter drops the parameter values before GORM writes them into the logged SQL.
func (queryLogger) ParamsFilter(_ context.Context, sql string, _ ...any) (string, []any) {
	return sql, nil
}

// Trace logs a failed query, and a slow one. "Record not found" is a normal outcome that repositories map
// to ErrNotFound, and a cancelled context is a client that went away: neither is a fault.
func (queryLogger) Trace(ctx context.Context, begin time.Time, query func() (sql string, rows int64), err error) {
	took := time.Since(begin)
	switch {
	case errors.Is(err, context.Canceled):
	case err != nil && !errors.Is(err, gorm.ErrRecordNotFound):
		sql, _ := query()
		slog.ErrorContext(ctx, "query failed", "sql", sql, "took", took, "err", err)
	case took > slowQuery:
		sql, rows := query()
		slog.WarnContext(ctx, "slow query", "sql", sql, "rows", rows, "took", took)
	}
}
