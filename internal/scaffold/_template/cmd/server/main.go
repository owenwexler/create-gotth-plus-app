// Command server runs the app.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"gorm.io/gorm"

	"github.com/owenwexler/gotth-plus/internal/app"
	"github.com/owenwexler/gotth-plus/internal/background"
	"github.com/owenwexler/gotth-plus/internal/cache"
	"github.com/owenwexler/gotth-plus/internal/config"
	"github.com/owenwexler/gotth-plus/internal/database"
	"github.com/owenwexler/gotth-plus/internal/requestid"
)

func main() {
	env := config.GetEnv()

	// JSON logs in production for log tooling, readable text in development; both carry request_id
	var logHandler slog.Handler = slog.NewTextHandler(os.Stderr, nil)
	if env.IsProduction() {
		logHandler = slog.NewJSONHandler(os.Stderr, nil)
	}
	slog.SetDefault(slog.New(requestid.NewLogHandler(logHandler)))

	// SIGINT/SIGTERM (Ctrl+C, `docker stop`, air/templ restarts) cancel ctx and start a graceful shutdown
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	context.AfterFunc(ctx, stop) // a second signal kills the process the default way instead of being swallowed

	if err := run(ctx, env); err != nil {
		slog.Error("server stopped", "err", err)
		os.Exit(1)
	}
	slog.Info("server stopped")
}

// run serves until ctx ends, then shuts down. What it opens it closes, last opened first, whichever way
// it returns: so the database is closed only once no request and no background task can still be using it.
func run(ctx context.Context, env config.Env) error {
	db, err := database.ConnectDb(env.DatabasePath)
	if err != nil {
		return err
	}
	defer closeDB(db)

	// The server-side cache (cache.Disabled() when CacheURL is empty). A bad CacheURL stops the app;
	// a cache server that is down only slows it down, since cache.CheckCache falls back to the database.
	appCache, err := cache.Connect(env.CacheURL, env.CacheKeyPrefix)
	if err != nil {
		return fmt.Errorf("cache configuration: %w", err)
	}
	defer func() {
		if err := appCache.Close(); err != nil {
			slog.Error("closing cache", "err", err)
		}
	}()
	pingCtx, cancelPing := context.WithTimeout(ctx, 2*time.Second)
	if err := appCache.Ping(pingCtx); err != nil {
		slog.Warn("cache unreachable, reading from the database until it answers", "err", err)
	}
	cancelPing()

	tasks := background.New()
	defer func() {
		taskCtx, cancel := context.WithTimeout(context.Background(), taskTimeout)
		defer cancel()
		if err := tasks.Shutdown(taskCtx); err != nil {
			slog.Error("shutdown", "err", err)
		}
	}()

	handler, err := app.NewHandler(env, app.Deps{DB: db, Cache: appCache, Background: tasks})
	if err != nil {
		return err
	}
	srv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
		// every connection may make the server hold this much; browsers send far less
		MaxHeaderBytes: 32 << 10,
	}

	// bind first so "listening" is only logged once the port is really ours
	addr := net.JoinHostPort(env.ListenHost, env.Port)
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", addr, err)
	}

	serveErr := make(chan error, 1)
	go func() {
		slog.Info("server listening", "addr", listener.Addr().String(), "env", env.GoEnv)
		serveErr <- srv.Serve(listener)
	}()

	select {
	case err := <-serveErr:
		// Serve only returns on its own when it crashed; a graceful shutdown happens in the other case
		return err
	case <-ctx.Done():
		slog.Info("shutting down, waiting for in-flight requests", "timeout", shutdownTimeout)
	}

	// Stop accepting connections and let in-flight requests finish, but not forever
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		slog.Error("graceful shutdown failed, closing connections", "err", err)
		_ = srv.Close() // the listener is closed already; what is left is dropped
	}

	return nil
}

// closeDB releases the connection pool.
func closeDB(db *gorm.DB) {
	sqlDB, err := db.DB()
	if err != nil {
		slog.Error("getting database handle", "err", err)
		return
	}
	if err := sqlDB.Close(); err != nil {
		slog.Error("closing database", "err", err)
	}
}

// shutdownTimeout bounds how long in-flight requests get to finish; it matches the server's WriteTimeout.
const shutdownTimeout = 30 * time.Second

// taskTimeout bounds how long background tasks get to stop once they have been cancelled.
const taskTimeout = 10 * time.Second
