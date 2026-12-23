package duckpanel

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/duckpanel/duckpanel-go/internal"
)

func TestSnapshotBurst(t *testing.T) {
	dir := t.TempDir()
	clk := newFakeClock()
	c := New("journal", clk.option(), WithStorageDirectory(dir), offlineEndpoint(t), WithFlushAt(500))
	defer func() { c.stop(); <-c.done }()
	writes, lines := 0, 0
	ctx := context.Background()
	if err := c.call(ctx, func(w *worker) {
		w.saveState = func(path string) error {
			data, err := os.ReadFile(strings.TrimSuffix(path, ".json") + ".journal")
			if err != nil {
				return err
			}
			lines += bytes.Count(data, []byte("\n"))
			writes++
			return w.State.Save(path)
		}
	}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2000; i++ {
		c.Track("burst", nil)
	}
	if err := c.call(ctx, func(w *worker) {
		if w.saveErr != nil || writes > 8 || lines != 2000 || len(w.Outbox) != 4 {
			t.Errorf("writes=%d lines=%d batches=%d err=%v", writes, lines, len(w.Outbox), w.saveErr)
		}
	}); err != nil {
		t.Fatal(err)
	}
}

func TestSnapshotDeadline(t *testing.T) {
	dir := t.TempDir()
	c := journalClient(t, dir, func(string) {})
	start := time.Now()
	c.Track("pending", nil)
	for time.Since(start) < time.Second {
		if len(journalState(t, dir).Events) == 1 {
			if time.Since(start) < 80*time.Millisecond {
				t.Fatal("premature snapshot")
			}
			info, err := os.Stat(strings.TrimSuffix(internal.StatePath(dir, "journal"), ".json") + ".journal")
			if err == nil && info.Size() == 0 {
				return
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("snapshot or journal truncation overdue")
}

func TestImmediateSnapshots(t *testing.T) {
	dir := t.TempDir()
	c := journalClient(t, dir, func(string) {})
	path := internal.StatePath(dir, "journal")
	check := func(name string, action func()) {
		t.Helper()
		before, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		action()
		after, err := os.Stat(path)
		if err != nil || os.SameFile(before, after) {
			t.Fatalf("%s did not replace snapshot: %v", name, err)
		}
	}
	check("identify", func() { c.Identify("id") })
	check("register", func() { c.Register(map[string]any{"k": 1}) })
	check("reset", c.Reset)
	check("opt-out", c.OptOut)
	check("opt-in", c.OptIn)
	check("flush", func() {
		if err := c.Flush(context.Background()); err != nil {
			t.Fatal(err)
		}
	})
	check("close", func() {
		if err := c.Close(context.Background()); err != nil {
			t.Fatal(err)
		}
	})
}

func TestSnapshotBeforeNextAttempt(t *testing.T) {
	dir := t.TempDir()
	ready := make(chan struct{})
	counts := make(chan int, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-ready
		s, err := internal.Load(internal.StatePath(dir, "journal"))
		if err != nil {
			t.Error(err)
		}
		counts <- len(s.Outbox)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	c := New("journal", WithStorageDirectory(dir), WithEndpoint(server.URL), WithFlushAt(1))
	c.Track("first", nil)
	c.Track("second", nil)
	close(ready)
	defer func() { c.stop(); <-c.done }()
	for i := 0; i < 2; i++ {
		select {
		case n := <-counts:
			if n != 2-i {
				t.Fatalf("attempt %d saw %d batches", i+1, n)
			}
		case <-time.After(time.Second):
			t.Fatal("missing attempt")
		}
	}
}
