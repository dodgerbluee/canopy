package platform

import (
	"log/slog"
	"strings"
	"testing"
)

func TestLogBufferKeepsNewestFiltersAndHidesCredentials(t *testing.T) {
	b := NewLogBuffer(3)
	log := b.Wrap(slog.New(slog.NewTextHandler(discard{}, &slog.HandlerOptions{Level: slog.LevelInfo})))
	log.Debug("dropped")
	log.Info("one")
	log.Warn("two", "path", "/x")
	log.With("job", 7).WithGroup("g").Error("three", "api_token", "leak")
	log.Info("four")
	all := b.Recent(slog.LevelDebug, 10)
	if len(all) != 3 || all[0].Message != "four" || all[2].Message != "two" {
		t.Fatalf("order: %+v", all)
	}
	if all[1].Detail != "job: 7\ng.api_token: hidden" {
		t.Fatalf("detail: %q", all[1].Detail)
	}
	warn := b.Recent(slog.LevelWarn, 1)
	if len(warn) != 1 || warn[0].Message != "three" || strings.Contains(warn[0].Detail, "leak") {
		t.Fatalf("filter: %+v", warn)
	}
}

type discard struct{}

func (discard) Write(p []byte) (int, error) { return len(p), nil }
