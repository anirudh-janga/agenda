package logfile

import (
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadsBackWhatSlogWrites(t *testing.T) {
	path := Path(filepath.Join(t.TempDir(), "agenda.db"))
	if filepath.Base(path) != "agenda.log" {
		t.Errorf("unexpected path %s", path)
	}
	if got, err := Read(path, 10); err != nil || len(got) != 0 {
		t.Fatalf("a missing log gave %v, %v", got, err)
	}
	f, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewJSONHandler(f, &slog.HandlerOptions{Level: slog.LevelDebug}))
	log.Debug("first", "zebra", 1, "ant", "two\nlines")
	log.Warn("second", "error", errors.New("broken"))
	f.Write([]byte(`{"time":"2026-01-02T03:04:05Z","level":"INFO","msg":"cut o`))
	f.Close()
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("unexpected mode %v, %v", info.Mode(), err)
	}

	got, err := Read(path, 10)
	if err != nil || len(got) != 2 {
		t.Fatalf("got %+v, %v", got, err)
	}
	if e := got[0]; e.Message != "second" || e.Level != slog.LevelWarn || e.Time.IsZero() || e.Attrs[0] != (Attr{"error", "broken"}) {
		t.Errorf("unexpected entry %+v", e)
	}
	if a := got[1].Attrs; len(a) != 2 || a[0] != (Attr{"zebra", "1"}) || a[1] != (Attr{"ant", "two\nlines"}) {
		t.Errorf("unexpected attributes %+v", a)
	}
	if got, _ := Read(path, 1); len(got) != 1 || got[0].Message != "second" {
		t.Errorf("the limit does not keep the newest: %+v", got)
	}
}

func TestStaysBounded(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agenda.log")
	f, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	log := slog.New(slog.NewJSONHandler(f, nil))
	log.Info("before", "padding", strings.Repeat("x", maxSize-1000))
	log.Info("last of the old")
	log.Info("first of the new", "padding", strings.Repeat("x", 2000))
	for _, p := range []string{path, old(path)} {
		if info, err := os.Stat(p); err != nil || info.Size() > maxSize {
			t.Errorf("%s: %v, %v", p, info, err)
		}
	}
	got, err := Read(path, 10)
	if err != nil || len(got) != 2 || got[0].Message != "first of the new" || got[1].Message != "last of the old" {
		t.Errorf("reading does not go on in the old file: %d entries, %v", len(got), err)
	}
}
