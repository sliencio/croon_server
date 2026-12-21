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
	"path/filepath"
	"strings"
	"sync"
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

const (
	defaultAdminHandle = "croon"
	defaultAdminSecret = "croon123"
)

var version = "dev"

func main() {
	restoreFrom := flag.String("restore", "", "restore the data directory from a backup archive, then exit")
	showVersion := flag.Bool("version", false, "print version and exit")
	flag.Parse()

	logBuf := logbuf.New(2000)
	var logLevel slog.Level
	if err := logLevel.UnmarshalText([]byte(strings.TrimSpace(os.Getenv("CROON_LOG_LEVEL")))); err != nil {
		logLevel = slog.LevelInfo
	}
	logger := slog.New(logbuf.NewHandler(os.Stdout, logBuf, &slog.HandlerOptions{Level: logLevel}))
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

	// 管理页上传的备份存在数据目录里，这里在打开数据库之前换上。
	// 换完才建连接，SQLite 的 WAL 和内存状态都不会跟旧文件打架。
	if err := applyPendingRestore(cfg.DataDir, logger); err != nil {
		logger.Error("apply pending restore failed", "err", err)
		os.Exit(1)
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
	scan := scanner.New(catRepo, prober, cfg.ScanWorkers, logger).WithVaultKey(vaultKey).WithDataDir(cfg.DataDir)

	dispatchCtx, stopDispatch := context.WithCancel(context.Background())
	hooks := webhook.NewDispatcher(catRepo, logger)
	hooks.Start(dispatchCtx)

	// 老库的封面没有内容指纹，启动时补一遍。补不完不影响使用，
	// 接口会退回短缓存，下次启动接着补。
	go func() {
		n, err := catRepo.BackfillCoverHashes(dispatchCtx, cfg.DataDir)
		if err != nil {
			logger.Warn("补封面指纹失败", "err", err)
		} else if n > 0 {
			logger.Info("已补充封面指纹", "count", n)
		}
	}()

	// 备份恢复要在运行中请求进程退出，统一走这个信号通道。
	stopCh := make(chan os.Signal, 1)
	signal.Notify(stopCh, os.Interrupt, syscall.SIGTERM)

	// 时长探测跑在后台，扫描本身只做索引，不读音频内容。
	scan.StartProbeWorker(dispatchCtx)

	hlsManager := hls.NewManager(cfg.DataDir, logger)
	hlsManager.StartGC(dispatchCtx)

	var apiWorkers sync.WaitGroup
	handler := httpapi.New(httpapi.Options{
		Background:  dispatchCtx,
		Workers:     &apiWorkers,
		DB:          db,
		Tokens:      tok,
		Scanner:     scan,
		Hooks:       hooks,
		HLS:         hlsManager,
		Logs:        logBuf,
		Logger:      logger,
		VaultKey:    vaultKey,
		DataDir:     cfg.DataDir,
		AllowSignup: cfg.AllowSignup,
		Version:     version,
		// 官方插件默认从公开 Release 仓库读取，可用环境变量覆盖。
		OfficialPluginRepo: cfg.OfficialPluginRepo,
		// fnOS 网关转发会带上 /app/<名字> 前缀，交给 httpapi 统一剥掉。
		GatewayPrefix: cfg.GatewayPrefix,
		Shutdown: func() {
			select {
			case stopCh <- syscall.SIGTERM:
			default:
			}
		},
	})

	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		// 注意：不设 WriteTimeout —— 音频流是长连接，写超时会掐断播放。
	}

	tcpListener, err := listenHTTP(cfg.Addr)
	if err != nil {
		logger.Error("listen TCP", "addr", cfg.Addr, "err", err)
		os.Exit(1)
	}
	errCh := make(chan error, 1)
	go func() {
		logger.Info("server listening", "addr", tcpListener.Addr().String(), "data_dir", cfg.DataDir)
		if err := srv.Serve(tcpListener); err != nil && !errors.Is(err, http.ErrServerClosed) {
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

	select {
	case err := <-errCh:
		logger.Error("server exited", "err", err)
		os.Exit(1)
	case sig := <-stopCh:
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
	apiWorkers.Wait()
	scan.Wait()
}

// Go 的 tcp 通配监听可能把 0.0.0.0 扩展为双栈。默认端口和仅指定端口时都只监听 IPv4。
func listenHTTP(addr string) (net.Listener, error) {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	network := "tcp"
	if host == "" || net.ParseIP(host).To4() != nil {
		network = "tcp4"
	}
	return net.Listen(network, addr)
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

// applyPendingRestore 处理管理页上传的备份：解到暂存目录 → 校验有库文件 →
// 把旧数据整目录挪到一边 → 暂存内容换上来。
//
// 任何一步失败都保持原数据不动，最坏情况是恢复没生效，而不是数据没了。
func applyPendingRestore(dataDir string, logger *slog.Logger) error {
	pending := filepath.Join(dataDir, pendingRestoreFile)
	if _, err := os.Stat(pending); err != nil {
		return nil // 没有待恢复的包，正常启动
	}

	logger.Info("pending restore found, applying", "archive", pending)

	staging := filepath.Join(dataDir, ".restore-staging")
	if err := os.RemoveAll(staging); err != nil {
		return err
	}
	if err := os.MkdirAll(staging, 0o755); err != nil {
		return err
	}

	if err := restoreArchive(pending, staging); err != nil {
		return fmt.Errorf("extract pending backup: %w", err)
	}
	if _, err := os.Stat(filepath.Join(staging, "croon.db")); err != nil {
		return errors.New("pending backup does not contain croon.db")
	}

	aside := filepath.Join(dataDir, ".pre-restore-"+time.Now().UTC().Format("20060102-150405"))
	if err := os.MkdirAll(aside, 0o755); err != nil {
		return err
	}

	entries, err := os.ReadDir(dataDir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		name := e.Name()
		switch {
		case name == ".restore-staging", name == pendingRestoreFile,
			strings.HasPrefix(name, ".pre-restore-"),
			restorePreservedDirs[name]:
			continue
		}
		if err := os.Rename(filepath.Join(dataDir, name), filepath.Join(aside, name)); err != nil {
			return fmt.Errorf("move %s aside: %w", name, err)
		}
	}

	staged, err := os.ReadDir(staging)
	if err != nil {
		return err
	}
	for _, e := range staged {
		if err := os.Rename(filepath.Join(staging, e.Name()), filepath.Join(dataDir, e.Name())); err != nil {
			return fmt.Errorf("install %s: %w", e.Name(), err)
		}
	}

	if err := os.RemoveAll(staging); err != nil {
		logger.Warn("cleanup staging failed", "err", err)
	}
	if err := os.Remove(pending); err != nil {
		logger.Warn("remove pending backup failed", "err", err)
	}

	logger.Info("restore applied", "previous_data", aside)
	return nil
}

const pendingRestoreFile = "restore-pending.tar.gz"

// 缓存和定时归档在恢复时保留原地。
var restorePreservedDirs = map[string]bool{
	"hls":       true,
	"transcode": true,
	"temp":      true,
	"backups":   true,
}

// resolveJWTSecret 优先用环境变量；没配就每次启动随机生成。
// 随机密钥意味着重启后旧 token 全部失效，这对单实例部署可以接受。
// 旧的占位值必须拒绝：公开仓库里的默认值等于把签名密钥告诉所有人。
func resolveJWTSecret(configured string, logger *slog.Logger) ([]byte, error) {
	configured = strings.TrimSpace(configured)
	if configured == "change_me_in_production" {
		return nil, errors.New("CROON_JWT_SECRET 仍是占位值 change_me_in_production，请改成随机字符串（例如 openssl rand -hex 32）")
	}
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
	if _, err := repo.Create(ctx, defaultAdminHandle, hash, "Administrator", true); err != nil {
		return err
	}

	logger.Warn("created bootstrap administrator",
		"handle", defaultAdminHandle,
		"default_secret", defaultAdminSecret,
		"action_required", "change this secret immediately after first login",
	)
	return nil
}
