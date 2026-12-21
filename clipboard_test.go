//go:build realclipboard

package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Uses the real clipboard of the computer it runs on, so it only runs in CI:
// go test -tags realclipboard -run RealClipboard
func TestRealClipboard(t *testing.T) {
	cb, err := openClipboard()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "s.jsonl"), []byte(`{"type":"assistant","message":{"content":[{"type":"text","text":"npm install --save-dev typescript ✓ 日本語"}]}}`+"\n"), 0o644)
	if err := cb.Write("start", cb.Seq()); err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	defer close(stop)
	go watch(cb, newSessions(func() []string { return []string{dir} }), os.Stdout, stop)
	time.Sleep(time.Second)
	if err := cb.Write("  npm install\n  --save-dev typescript ✓ 日本語", cb.Seq()); err != nil {
		t.Fatal(err)
	}
	got := ""
	for i := 0; i < 100; i++ {
		time.Sleep(100 * time.Millisecond)
		if got, _ = cb.Read(); got == "npm install --save-dev typescript ✓ 日本語" {
			return
		}
	}
	t.Fatalf("clipboard holds %q", got)
}

func TestBackground(t *testing.T) {
	if isRunning() {
		t.Fatal("already running")
	}
	release, ok := lock()
	if !ok || !isRunning() {
		t.Fatal("lock not seen")
	}
	if _, again := lock(); again {
		t.Fatal("locked twice")
	}
	release()
	if isRunning() {
		t.Fatal("still locked")
	}
}
