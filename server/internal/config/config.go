package config

import (
	"os"
	"strconv"
	"strings"
)

// Config 是服务端的全部运行参数，全部来自环境变量。
// 有意不引入配置文件：单二进制部署时 env 已经够用，也少一层解析。
type Config struct {
	Addr   string
	Socket string // 非空时额外监听一个 unix socket（fnOS 网关用）
	// GatewayPrefix 是 fnOS 桌面网关转发时带上的路径前缀（如 /app/croon-server）。
	// 非空时服务端会先剥掉它再路由，并给页面注入 <base>。
	GatewayPrefix string
	DataDir       string
	JWTSecret     string
	ScanWorkers   int
	AllowSignup   bool
	// OfficialPluginRepo 是官方插件 Release 仓库（owner/name），空表示内置默认仓库。
	OfficialPluginRepo string
}

func FromEnv() Config {
	c := Config{
		Addr:   env("CROON_ADDR", "0.0.0.0:4966"),
		Socket: strings.TrimSpace(os.Getenv("CROON_SOCKET")),
		GatewayPrefix: normalizePrefix(env("CROON_GATEWAY_PREFIX",
			os.Getenv("FNNAS_GATEWAY_PREFIX"))),
		DataDir:     env("CROON_DATA_DIR", "./data"),
		JWTSecret:   env("CROON_JWT_SECRET", ""),
		ScanWorkers: 4,
		AllowSignup: os.Getenv("CROON_ALLOW_SIGNUP") == "1" ||
			os.Getenv("CROON_ALLOW_SIGNUP") == "true",
		OfficialPluginRepo: env("CROON_OFFICIAL_PLUGIN_REPO", ""),
	}
	if v := os.Getenv("CROON_SCAN_WORKERS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 64 {
			c.ScanWorkers = n
		}
	}
	return c
}

func env(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

// normalizePrefix 把网关前缀整理成 /app/name 的形式：
// 补上开头的斜杠，去掉末尾斜杠；空值或不带内容的 "/" 返回空串。
func normalizePrefix(raw string) string {
	p := strings.TrimSpace(raw)
	if p == "" || p == "/" {
		return ""
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	for len(p) > 1 && strings.HasSuffix(p, "/") {
		p = p[:len(p)-1]
	}
	return p
}
