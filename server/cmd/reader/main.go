package main

import (
	"context"
	"crypto/rand"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"croon/server/internal/account"
	"croon/server/internal/auth"
	"croon/server/internal/catalog"
	"croon/server/internal/config"
	"croon/server/internal/httpapi"
	"croon/server/internal/scanner"
	"croon/server/internal/store"
)

const defaultAdminSecret = "admin123"

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)

	cfg := config.FromEnv()

	db, err := store.Open(cfg.DataDir)
	if err != nil {
		logger.Error("open store", "err", err)
		os.Exit(1)
	}
	defer db.Close()

	secret, err := resolveJWTSecret(cfg.JWTSecret, logger)
	if err != nil {
		logger.Error("resolve jwt secret", "err", err)
		os.Exit(1)
	}
	tok := auth.NewTokenizer(secret, 24*time.Hour)

	if err := bootstrapAdmin(db, logger); err != nil {
		logger.Error("bootstrap admin", "err", err)
		os.Exit(1)
	}

	prober := scanner.Detect()
	if _, isNoop := prober.(scanner.NoopProber); isNoop {
		logger.Warn("ffprobe not found, track durations will be reported as 0")
	}
	scan := scanner.New(catalog.NewRepo(db), prober, cfg.ScanWorkers, logger)

	srv := &http.Server{
		Addr: cfg.Addr,
		Handler: httpapi.New(httpapi.Options{
			DB:          db,
			Tokens:      tok,
			Scanner:     scan,
			DataDir:     cfg.DataDir,
			AllowSignup: cfg.AllowSignup,
		}),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		// 注意：不设 WriteTimeout —— 音频流是长连接，写超时会掐断播放。
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("server listening", "addr", cfg.Addr, "data_dir", cfg.DataDir)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)

	select {
	case err := <-errCh:
		logger.Error("server exited", "err", err)
		os.Exit(1)
	case sig := <-stop:
		logger.Info("shutting down", "signal", sig.String())
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		logger.Error("graceful shutdown failed", "err", err)
	}
}

// resolveJWTSecret 优先用环境变量；没配就每次启动随机生成。
// 随机密钥意味着重启后旧 token 全部失效，这对单实例部署可以接受。
func resolveJWTSecret(configured string, logger *slog.Logger) ([]byte, error) {
	if configured != "" {
		return []byte(configured), nil
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return nil, err
	}
	logger.Warn("CROON_JWT_SECRET not set, generated an ephemeral secret (existing sessions will be invalidated on restart)")
	return buf, nil
}

// bootstrapAdmin 在空库里建一个默认管理员，否则新部署根本登不进去。
func bootstrapAdmin(db *store.DB, logger *slog.Logger) error {
	ctx := context.Background()
	repo := account.NewRepo(db)

	n, err := repo.Count(ctx)
	if err != nil {
		return err
	}
	if n > 0 {
		return nil
	}

	hash, err := auth.HashSecret(defaultAdminSecret)
	if err != nil {
		return err
	}
	if _, err := repo.Create(ctx, "admin", hash, "Administrator", true); err != nil {
		return err
	}

	logger.Warn("created bootstrap administrator",
		"handle", "admin",
		"default_secret", defaultAdminSecret,
		"action_required", "change this secret immediately after first login",
	)
	return nil
}
