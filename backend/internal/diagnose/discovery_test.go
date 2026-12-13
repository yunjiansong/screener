package diagnose

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"stockscreener/internal/store"
	"strings"
	"testing"
)

func TestStatusOnlyChecksForExecutables(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX executable fixture")
	}
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("MARKER", filepath.Join(dir, "called"))
	for _, name := range Engines {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\ntouch_marker=$MARKER\n: > \"$touch_marker\"\n"), 0700); err != nil {
			t.Fatal(err)
		}
		got := engineStatus(name)
		if !got.Available || !strings.Contains(got.Detail, "尚未验证登录") {
			t.Fatalf("unexpected passive status: %+v", got)
		}
	}
	if _, err := os.Stat(os.Getenv("MARKER")); !os.IsNotExist(err) {
		t.Fatal("status must not invoke an engine")
	}
}

func TestBatchRollupUsesSelectedEngine(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "screen.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	r := Runner{st: st, settings: func() Settings { return Settings{Engine: "grok"} }}
	if err := r.StartBatch(context.Background(), []BatchTarget{{CIK: 42, Ticker: "TEST"}}, []string{"codex", "agy", "codex"}, false, true); err != nil {
		t.Fatal(err)
	}
	jobs, err := st.PendingAIJobs(42)
	if err != nil || len(jobs) != 3 {
		t.Fatalf("wrong jobs: %+v %v", jobs, err)
	}
	for _, j := range jobs {
		if j.Engine == "grok" || j.Kind == "rollup" && j.Engine != "codex" {
			t.Fatalf("unselected engine: %+v", j)
		}
	}
}
