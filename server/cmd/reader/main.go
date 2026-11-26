package main

import (
	"context"
	"crypto/rand"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"croon/server/internal/account"
	"croon/server/internal/auth"
	"croon/server/internal/backup"
	"croon/server/internal/catalog"
	"croon/server/internal/config"
	"croon/server/internal/hls"
	"croon/server/internal/httpapi"
	"croon/server/internal/logbuf"
	"croon/server/internal/scanner"
	"croon/server/internal/store"
	"croon/server/internal/vault"
	"croon/server/internal/webhook"
)

const defaultAdminSecret = "admin123"

var version = "dev"

func main() {
	restoreFrom := flag.String("restore", "", "restore the data directory from a backup archive, then exit")
	showVersion := flag.Bool("version", false, "print version and exit")
	flag.Parse()

	logBuf := logbuf.New(500)
	logger := slog.New(logbuf.NewHandler(os.Stdout, logBuf, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)

	if *showVersion {
		fmt.Println(version)
		return
	}

	cfg := config.FromEnv()

	if *restoreFrom != "" {
		if err := restoreArchive(*restoreFrom, cfg.DataDir); err != nil {
			logger.Error("restore failed", "err", err)
			os.Exit(1)
		}
		logger.Info("restore finished", "data_dir", cfg.DataDir)
		return
	}

	db, err := store.Open(cfg.DataDir)
	if err != nil {
		logger.Error("open store", "err", err)
		os.Exit(1)
	}
	defer db.Close()

	// 数据目录已存在，这里可以安全地生成/读取用于加密远程凭据的密钥。
	vaultKey, err := vault.LoadOrCreateKey(cfg.DataDir)
	if err != nil {
		logger.Error("load vault key", "err", err)
		os.Exit(1)
	}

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

	catRepo := catalog.NewRepo(db)
	scan := scanner.New(catRepo, prober, cfg.ScanWorkers, logger).WithVaultKey(vaultKey)

	dispatchCtx, stopDispatch := context.WithCancel(context.Background())
	hooks := webhook.NewDispatcher(catRepo, logger)
	hooks.Start(dispatchCtx)

	// 时长探测跑在后台，扫描本身只做索引，不读音频内容。
	scan.StartProbeWorker(dispatchCtx)

	hlsManager := hls.NewManager(cfg.DataDir, logger)
	hlsManager.StartGC(dispatchCtx)

	handler := httpapi.New(httpapi.Options{
		DB:          db,
		Tokens:      tok,
		Scanner:     scan,
		Hooks:       hooks,
		HLS:         hlsManager,
		Logs:        logBuf,
		VaultKey:    vaultKey,
		DataDir:     cfg.DataDir,
		AllowSignup: cfg.AllowSignup,
	})

	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           handler,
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

	// fnOS 应用通过 unix socket 网关访问界面，配了 CROON_SOCKET 就多监听一个。
	var socketSrv *http.Server
	if cfg.Socket != "" {
		_ = os.Remove(cfg.Socket)

		ln, err := net.Listen("unix", cfg.Socket)
		if err != nil {
			logger.Error("listen unix socket", "path", cfg.Socket, "err", err)
			os.Exit(1)
		}
		if err := os.Chmod(cfg.Socket, 0o666); err != nil {
			logger.Warn("chmod unix socket failed", "path", cfg.Socket, "err", err)
		}

		socketSrv = &http.Server{
			Handler:           handler,
			ReadHeaderTimeout: 10 * time.Second,
			IdleTimeout:       120 * time.Second,
		}
		go func() {
			logger.Info("unix socket listening", "path", cfg.Socket)
			if err := socketSrv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
				logger.Error("unix socket server exited", "err", err)
			}
		}()
	}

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
	if socketSrv != nil {
		_ = socketSrv.Shutdown(ctx)
		_ = os.Remove(cfg.Socket)
	}

	// 先通知后台任务退出，等它们收尾，最后才由 defer 关闭数据库。
	// 顺序反了会看到 "database is closed" 的告警。
	stopDispatch()
	scan.Wait()
}

// restoreArchive 把备份归档解到数据目录。要求服务已停止，否则会和正在写的库冲突。
func restoreArchive(archivePath, dataDir string) error {
	f, err := os.Open(archivePath)
	if err != nil {
		return fmt.Errorf("open archive: %w", err)
	}
	defer f.Close()

	return backup.Extract(f, dataDir)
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
