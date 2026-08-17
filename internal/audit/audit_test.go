package audit

import (
	"bufio"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestLoggerAppendsLines(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "audit.log")
	lg, err := New(p, "run-1")
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	if err := lg.Log("load_price", StatusStart, "begin", nil); err != nil {
		t.Fatalf("log: %v", err)
	}
	if err := lg.Log("load_price", StatusSuccess, "ok", map[string]any{"price": 750}); err != nil {
		t.Fatalf("log: %v", err)
	}
	if err := lg.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	f, err := os.Open(p)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	var n int
	for sc.Scan() {
		n++
	}
	if n != 2 {
		t.Fatalf("expected 2 lines, got %d", n)
	}
}

func TestLoggerConcurrentSafe(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "audit.log")
	lg, err := New(p, "run-2")
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	defer lg.Close()

	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = lg.Log("step", StatusSuccess, "msg", nil)
		}()
	}
	wg.Wait()
	info, _ := os.Stat(p)
	if info.Size() == 0 {
		t.Fatal("audit log empty after concurrent writes")
	}
	// every written line ends with newline, so byte count equals line count
	data, _ := os.ReadFile(p)
	lines := 0
	for _, b := range data {
		if b == '\n' {
			lines++
		}
	}
	if lines != 50 {
		t.Fatalf("expected 50 lines, got %d", lines)
	}
}
