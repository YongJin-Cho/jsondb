// Command jsondb-server is the REST API server entrypoint.
//
// Usage:
//
//	jsondb-server [-addr 127.0.0.1:8080] [-root ./data]
//	              [-log-level info|debug|warn|error] [-log-format jsonl|text]
//	              [-cache-bytes 67108864] [-slow-ms 200]
//
// All defaults match spec-005 / spec-004. `LOG_LEVEL`, `LOG_FORMAT`, `SLOW_REQUEST_MS`
// 환경 변수가 설정되어 있으면 해당 플래그의 기본값으로 사용된다.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"jsondb/internal/engine"
	"jsondb/internal/server"
)

func getenv(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func getenvInt(key string, fallback int) int {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return fallback
	}
	return n
}

func main() {
	var (
		addr       = flag.String("addr", "127.0.0.1:8080", "listen address")
		root       = flag.String("root", "./data", "storage root directory")
		logLevel   = flag.String("log-level", getenv("LOG_LEVEL", "info"), "log level (debug|info|warn|error)")
		logFormat  = flag.String("log-format", getenv("LOG_FORMAT", "jsonl"), "log format (jsonl|text)")
		cacheBytes = flag.Int64("cache-bytes", 64<<20, "in-process document cache budget in bytes")
		slowMS     = flag.Int("slow-ms", getenvInt("SLOW_REQUEST_MS", 200), "log requests slower than this many ms at WARN")
		fsyncOff   = flag.Bool("no-fsync", false, "disable fsync on write (tests only)")
	)
	flag.Parse()

	logger := mustLogger(*logLevel, *logFormat)
	slog.SetDefault(logger)

	absRoot, err := filepath.Abs(*root)
	if err != nil {
		fatal(logger, "invalid root", err)
	}
	if err := os.MkdirAll(absRoot, 0o755); err != nil {
		fatal(logger, "create root", err)
	}

	eng, err := engine.New(engine.Options{
		Root:          absRoot,
		CacheBytes:    *cacheBytes,
		FsyncDisabled: *fsyncOff,
	})
	if err != nil {
		fatal(logger, "engine init", err)
	}
	h, err := server.New(server.Options{
		Engine:            eng,
		Logger:            logger,
		SlowRequestMillis: *slowMS,
	})
	if err != nil {
		fatal(logger, "server init", err)
	}

	srv := &http.Server{
		Addr:              *addr,
		Handler:           h.Routes(),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	go func() {
		logger.Info("server.start", slog.String("addr", *addr), slog.String("root", absRoot))
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			fatal(logger, "listen", err)
		}
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	<-sigCh

	logger.Info("server.shutdown")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(ctx)
}

func mustLogger(levelStr, format string) *slog.Logger {
	level := slog.LevelInfo
	switch strings.ToLower(levelStr) {
	case "debug":
		level = slog.LevelDebug
	case "warn", "warning":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	}
	opts := &slog.HandlerOptions{Level: level}
	switch strings.ToLower(format) {
	case "text":
		return slog.New(slog.NewTextHandler(os.Stderr, opts))
	default:
		return slog.New(slog.NewJSONHandler(os.Stderr, opts))
	}
}

func fatal(logger *slog.Logger, message string, err error) {
	logger.Error(message, slog.String("error", err.Error()))
	fmt.Fprintf(os.Stderr, "fatal: %s: %v\n", message, err)
	os.Exit(1)
}
