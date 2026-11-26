package config

import (
	"os"
	"strconv"
	"strings"
)

// Config 是服务端的全部运行参数，全部来自环境变量。
// 有意不引入配置文件：单二进制部署时 env 已经够用，也少一层解析。
type Config struct {
	Addr        string
	DataDir     string
	JWTSecret   string
	ScanWorkers int
	AllowSignup bool
}

func FromEnv() Config {
	c := Config{
		Addr:        env("CROON_ADDR", "0.0.0.0:8080"),
		DataDir:     env("CROON_DATA_DIR", "./data"),
		JWTSecret:   env("CROON_JWT_SECRET", ""),
		ScanWorkers: 4,
		AllowSignup: os.Getenv("CROON_ALLOW_SIGNUP") == "1" ||
			os.Getenv("CROON_ALLOW_SIGNUP") == "true",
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
