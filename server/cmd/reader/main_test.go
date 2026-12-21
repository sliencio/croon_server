package main

import (
	"io"
	"log/slog"
	"net"
	"time"

	"croon/server/internal/config"
	"testing"
)

func TestResolveJWTSecretRejectsPlaceholder(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	if _, err := resolveJWTSecret("change_me_in_production", logger); err == nil {
		t.Fatal("占位密钥应当被拒绝")
	}
	if _, err := resolveJWTSecret("  change_me_in_production  ", logger); err == nil {
		t.Fatal("带空白的占位密钥也应当被拒绝")
	}
}

func TestResolveJWTSecretUsesConfigured(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	secret, err := resolveJWTSecret("a-real-secret", logger)
	if err != nil {
		t.Fatal(err)
	}
	if string(secret) != "a-real-secret" {
		t.Fatalf("secret = %q", secret)
	}
}

func TestResolveJWTSecretGeneratesEphemeral(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	first, err := resolveJWTSecret("", logger)
	if err != nil {
		t.Fatal(err)
	}
	second, err := resolveJWTSecret("", logger)
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != 32 || string(first) == string(second) {
		t.Fatalf("应当每次生成 32 字节随机密钥，实际第一次 %d 字节", len(first))
	}
}

func TestDefaultHTTPListenerIPv4Only(t *testing.T) {
	t.Setenv("CROON_ADDR", "")
	addr := config.FromEnv().Addr
	if addr != "0.0.0.0:4966" {
		t.Fatalf("unexpected default address %q", addr)
	}
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	for _, bind := range []string{net.JoinHostPort(host, "0"), ":0"} {
		t.Run(bind, func(t *testing.T) {
			ln, err := listenHTTP(bind)
			if err != nil {
				t.Fatal(err)
			}
			defer ln.Close()
			ip, port, err := net.SplitHostPort(ln.Addr().String())
			if err != nil || ip != "0.0.0.0" {
				t.Fatalf("expected IPv4 wildcard, got %v", ln.Addr())
			}
			conn, err := net.DialTimeout("tcp4", net.JoinHostPort("127.0.0.1", port), time.Second)
			if err != nil {
				t.Fatal(err)
			}
			conn.Close()
			if v6, err := net.DialTimeout("tcp6", net.JoinHostPort("::1", port), time.Second); err == nil {
				v6.Close()
				t.Fatal("unexpected IPv6 connection to default HTTP listener")
			}
		})
	}
}
