package logbuf

import (
	"errors"
	"io"
	"log/slog"
	"reflect"
	"testing"
)

func TestEntryFormatsErrorAsString(t *testing.T) {
	buffer := New(4)
	logger := slog.New(NewHandler(io.Discard, buffer, nil))

	logger.Warn("transcode failed", "track_id", 18899, "err", errors.New("protocol not found"))
	entries := buffer.Snapshot(slog.LevelInfo, 0)
	if len(entries) != 1 {
		t.Fatalf("got %d entries", len(entries))
	}
	// error 若原样存进 map，JSON 会变成 {}，界面显示 [object Object]。
	got, ok := entries[0].Attrs["err"].(string)
	if !ok {
		t.Fatalf("err attr is %T, want string", entries[0].Attrs["err"])
	}
	if got != "protocol not found" {
		t.Fatalf("err = %q", got)
	}
	if n, ok := entries[0].Attrs["track_id"].(int64); !ok || n != 18899 {
		t.Fatalf("track_id = %#v", entries[0].Attrs["track_id"])
	}
}

func TestClearWrappedLogCategory(t *testing.T) {
	buffer := New(3)
	logger := slog.New(NewHandler(io.Discard, buffer, nil))
	names := func() []string {
		out := []string{}
		for _, entry := range buffer.Snapshot(slog.LevelInfo, 0) {
			out = append(out, entry.Message)
		}
		return out
	}
	logger.Info("discarded")
	logger.Info("plugin 1", "category", "plugin")
	logger.Info("system")
	logger.Info("plugin 2", "category", "plugin")
	if got := names(); !reflect.DeepEqual(got, []string{"plugin 1", "system", "plugin 2"}) {
		t.Fatalf("unexpected ring order: %v", got)
	}
	if removed := buffer.Clear(func(entry Entry) bool { return entry.Attrs["category"] != "plugin" }); removed != 1 {
		t.Fatalf("removed %d entries", removed)
	}
	logger.Info("new")
	if got := names(); !reflect.DeepEqual(got, []string{"plugin 1", "plugin 2", "new"}) {
		t.Fatalf("unexpected remaining entries: %v", got)
	}
	if removed := buffer.Clear(nil); removed != 3 || len(names()) != 0 {
		t.Fatalf("clear all removed %d entries", removed)
	}
}
