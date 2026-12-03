package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	_ "github.com/justpiple/ytdlp-api/docs"
	"github.com/justpiple/ytdlp-api/internal/config"
	"github.com/justpiple/ytdlp-api/internal/gallerydl"
	"github.com/justpiple/ytdlp-api/internal/handler"
	"github.com/justpiple/ytdlp-api/internal/job"
	"github.com/justpiple/ytdlp-api/internal/service"
	"github.com/justpiple/ytdlp-api/internal/storage"
	"github.com/justpiple/ytdlp-api/internal/threads"
	"github.com/justpiple/ytdlp-api/internal/ytdlp"
)

// @title           yt-dlp Media Downloader & Search API
// @version         1.0
// @description     Internal REST API wrapping yt-dlp and ffmpeg for downloading and searching media from YouTube, TikTok, Instagram, Threads, X (Twitter), SoundCloud, Facebook, Pinterest, and more.
// @BasePath        /api/v1
func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "fatal error: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("loading config: %w", err)
	}

	logger := newLogger(cfg.LogLevel)
	slog.SetDefault(logger)

	rootCtx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	storageMgr, err := storage.NewManager(cfg.TempDir, cfg.FileTTL)
	if err != nil {
		return fmt.Errorf("initializing storage manager: %w", err)
	}

	jobMgr := job.NewManager(cfg.MaxConcurrentDownloads)
	cookiePool := ytdlp.NewCookiePool(ytdlp.WithCookieCooldown(cfg.CookieCooldown))
	runner := ytdlp.NewExecRunnerWithPool(cfg, cookiePool)
	galleryRunner := gallerydl.NewExecRunnerWithPool(cfg, cookiePool)
	threadsRunner := threads.NewHTTPRunnerWithPool(cfg, cookiePool)
	svc := service.NewDownloader(rootCtx, cfg, runner, galleryRunner, threadsRunner, storageMgr, jobMgr, service.WithCookiePool(cookiePool))

	var workersWG sync.WaitGroup
	workersWG.Add(2)
	go func() {
		defer workersWG.Done()
		storageMgr.StartCleanupWorker(rootCtx, cfg.CleanupInterval)
	}()
	go func() {
		defer workersWG.Done()
		jobMgr.StartCleanupWorker(rootCtx, cfg.CleanupInterval, cfg.FileTTL*2)
	}()

	router := handler.NewRouter(cfg, svc, logger)
	srv := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           router,
		ReadHeaderTimeout: 10 * time.Second,
		WriteTimeout:      cfg.DownloadTimeout + 30*time.Second,
		IdleTimeout:       120 * time.Second,
	}

	serverErrCh := make(chan error, 1)
	go func() {
		logger.Info(
			"starting ytdlp-api server",
			"port", cfg.Port,
			"temp_dir", cfg.TempDir,
			"max_concurrent", cfg.MaxConcurrentDownloads,
			"proxy_configured", cfg.ProxyURL != "",
			"pot_provider_configured", cfg.POTProviderURL != "",
			"cookies_dir", cfg.CookiesDir,
			"cookies_file_configured", cfg.CookiesFile != "",
			"cookie_cooldown", cfg.CookieCooldown.String(),
			"cookie_max_retries", cfg.CookieMaxRetries,
			"cookie_admin_token_configured", cfg.CookieAdminToken != "",
			"detected_cookie_files", listCookieFiles(cfg.CookiesDir),
		)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErrCh <- err
		}
		close(serverErrCh)
	}()

	select {
	case err := <-serverErrCh:
		stop()
		svc.Wait()
		workersWG.Wait()
		if err != nil {
			return fmt.Errorf("http server failed: %w", err)
		}
		return nil
	case <-rootCtx.Done():
		logger.Info("shutting down gracefully")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.Error("http server shutdown error", "error", err)
	}

	svc.Wait()
	workersWG.Wait()
	logger.Info("shutdown complete")
	return nil
}

func newLogger(levelStr string) *slog.Logger {
	level := slog.LevelInfo
	switch levelStr {
	case "debug":
		level = slog.LevelDebug
	case "warn":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	}

	h := slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level: level,
	})
	return slog.New(h)
}

func listCookieFiles(dir string) []string {
	if strings.TrimSpace(dir) == "" {
		return []string{}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return []string{}
	}
	files := make([]string, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		fullPath := filepath.Join(dir, name)
		info, statErr := os.Stat(fullPath)
		if statErr != nil {
			continue
		}
		if info.IsDir() {
			subEntries, subErr := os.ReadDir(fullPath)
			if subErr != nil {
				continue
			}
			for _, sub := range subEntries {
				subName := sub.Name()
				if strings.HasPrefix(subName, ".") || !strings.EqualFold(filepath.Ext(subName), ".txt") {
					continue
				}
				subInfo, subStatErr := os.Stat(filepath.Join(fullPath, subName))
				if subStatErr == nil && !subInfo.IsDir() {
					files = append(files, filepath.ToSlash(filepath.Join(name, subName)))
				}
			}
			continue
		}
		if strings.EqualFold(filepath.Ext(name), ".txt") {
			files = append(files, name)
		}
	}
	sort.Strings(files)
	return files
}
