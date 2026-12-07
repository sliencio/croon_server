package main

import (
	"io"
	"log/slog"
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
