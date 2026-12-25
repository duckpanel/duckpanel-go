package duckpanel

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/duckpanel/duckpanel-go/internal"
)

type request struct {
	internal.Batch
	raw []byte
	at  time.Time
}

func server(t *testing.T, respond func(int) int) (Option, <-chan request) {
	ch := make(chan request, 5000)
	var count atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/v1/batch" || r.URL.Query().Get("key") != "k&?" {
			t.Error(r.URL)
		}
		raw, _ := io.ReadAll(r.Body)
		z, e := gzip.NewReader(bytes.NewReader(raw))
		if e != nil {
			t.Error(e)
			return
		}
		var b internal.Batch
		if e = json.NewDecoder(z).Decode(&b); e != nil || len(b.Events) == 0 || len(b.Events) > 500 || len(b.ID) != 36 || b.SDK.Name != "go" || b.SDK.Version != Version {
			t.Error("bad batch", e)
		}
		n := int(count.Add(1))
		ch <- request{b, raw, time.Now()}
		status := 204
		if respond != nil {
			status = respond(n)
		}
		if status == 0 {
			panic(http.ErrAbortHandler)
		}
		w.WriteHeader(status)
	}))
	t.Cleanup(srv.Close)
	return WithEndpoint(srv.URL + "/"), ch
}

func next(t *testing.T, ch <-chan request, d time.Duration) request {
	t.Helper()
	select {
	case b := <-ch:
		return b
	case <-time.After(d):
		t.Fatal("missing request")
		return request{}
	}
}

func finish(t *testing.T, c *Client) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := c.Close(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestConcurrentDelivery(t *testing.T) {
	ep, ch := server(t, nil)
	c := New("k&?", ep, WithStorageDirectory(t.TempDir()))
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range 500 {
				c.Track(fmt.Sprint(i*500+j), nil)
			}
		}()
	}
	wg.Wait()
	finish(t, c)
	seen := map[string]int{}
	for len(ch) > 0 {
		for _, e := range (<-ch).Events {
			seen[e.Event]++
		}
	}
	for i := range 4000 {
		if seen[fmt.Sprint(i)] != 1 {
			t.Fatalf("%d delivered %d times", i, seen[fmt.Sprint(i)])
		}
	}
}

func TestSerialAndFrozen(t *testing.T) {
	release := make(chan struct{})
	ep, ch := server(t, func(n int) int {
		if n == 1 {
			<-release
			return 429
		}
		return 400
	})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	c := New("k&?", ep, WithStorageDirectory(t.TempDir()), WithFlushAt(1))
	done := make(chan struct{})
	go func() { c.Track("a", nil); c.Track("b", nil); close(done) }()
	a := next(t, ch, time.Second)
	select {
	case <-done:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("blocked on HTTP")
	}
	select {
	case <-ch:
		t.Fatal("parallel request")
	case <-time.After(100 * time.Millisecond):
	}
	start := time.Now()
	unblock()
	if next(t, ch, time.Second).Events[0].Event != "b" {
		t.Fatal("blocked behind retry")
	}
	b := next(t, ch, 2*time.Second)
	if !bytes.Equal(a.raw, b.raw) || b.at.Sub(start) < 790*time.Millisecond {
		t.Fatal("bad retry")
	}
	finish(t, c)
	if len(ch) > 0 {
		t.Fatal("retried 400")
	}
}

func TestTimeout(t *testing.T) {
	ep, ch := server(t, func(n int) int {
		if n == 1 {
			time.Sleep(400 * time.Millisecond)
		}
		return 200
	})
	c := New("k&?", ep, WithStorageDirectory(t.TempDir()), WithRequestTimeout(150*time.Millisecond), WithFlushAt(1))
	c.Track("slow", nil)
	a, b := next(t, ch, time.Second), next(t, ch, 2*time.Second)
	if b.at.Sub(a.at) < 900*time.Millisecond || !bytes.Equal(a.raw, b.raw) {
		t.Fatal("timeout retry")
	}
	finish(t, c)
}

func TestRestart(t *testing.T) {
	ep, ch := server(t, func(n int) int {
		if n == 1 {
			return 503
		}
		return 200
	})
	opts := []Option{ep, WithStorageDirectory(t.TempDir()), WithFlushInterval(time.Minute)}
	c := New("k&?", opts...)
	c.Track("saved", nil, WithTTL(map[string]any{"days": 2}))
	// Simulate kill after Track returns, without a final flush.
	c.stop()
	<-c.done
	finish(t, New("k&?", opts...))
	a := next(t, ch, time.Second)
	if e := a.Events[0]; e.TTLDays != 2 || e.Time <= 0 || e.DistinctID == "" || len(e.Props) == 0 {
		t.Fatal(e)
	}
	c = New("k&?", opts...)
	b := next(t, ch, 750*time.Millisecond)
	if !bytes.Equal(a.raw, b.raw) {
		t.Fatal("changed on restart")
	}
	finish(t, c)
	finish(t, New("k&?", opts...))
	if len(ch) > 0 {
		t.Fatal("resent after close")
	}
}

func TestCorrupt(t *testing.T) {
	ep, ch := server(t, nil)
	dir := t.TempDir()
	var warnings []string
	opts := []Option{ep, WithStorageDirectory(dir), WithLogger(func(s string) { warnings = append(warnings, s) })}
	c := New("k&?", opts...)
	c.Track("old", nil)
	c.stop()
	<-c.done
	files, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	if len(files) != 1 {
		t.Fatal(files)
	}
	for _, bad := range []string{"garbage", `{"Queue":[`} {
		warnings = nil
		if err := os.WriteFile(files[0], []byte(bad), 0600); err != nil {
			t.Fatal(err)
		}
		c = New("k&?", opts...)
		c.Track("fresh", nil)
		finish(t, c)
		b := next(t, ch, time.Second)
		if len(warnings) != 1 || !strings.HasPrefix(warnings[0], "duckpanel: ") || len(b.Events) != 1 || b.Events[0].Event != "fresh" {
			t.Fatal(warnings, b)
		}
	}
}

func TestLimitsAndInterval(t *testing.T) {
	ep, ch := server(t, nil)
	var warnings []string
	clk := newFakeClock()
	c := New("k&?", clk.option(), ep, WithStorageDirectory(t.TempDir()), WithLogger(func(s string) { warnings = append(warnings, s) }), WithFlushAt(501), WithMaxQueuedEvents(0), WithFlushInterval(0), WithRequestTimeout(-1))

	for i := range 101 {
		c.Track(fmt.Sprint(i), nil)
	}
	checkPending := func() {
		t.Helper()
		if err := c.call(context.Background(), func(w *worker) {
			if len(w.Outbox) != 0 || len(w.Events) != 100 || len(ch) != 0 {
				t.Errorf("outbox=%d events=%d requests=%d", len(w.Outbox), len(w.Events), len(ch))
			}
		}); err != nil {
			t.Fatal(err)
		}
	}
	checkPending()
	clk.Advance(999 * time.Millisecond)
	checkPending()
	clk.Advance(time.Millisecond)
	b := next(t, ch, 2*time.Second)
	if len(b.Events) != 100 || b.Events[0].Event != "1" || b.SDK.Dropped != 1 || len(warnings) != 4 {
		t.Fatal(warnings, len(b.Events), b.SDK)
	}
	if err := c.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	c.Track("last", nil)
	finish(t, c)
	if next(t, ch, time.Second).SDK.Dropped != 0 {
		t.Fatal("double counted")
	}
}

func TestBuiltEviction(t *testing.T) {
	release := make(chan struct{})
	ep, ch := server(t, func(n int) int { <-release; return 204 })
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	c := New("k&?", ep, WithStorageDirectory(t.TempDir()), WithMaxQueuedEvents(100))
	for i := range 200 {
		c.Track(fmt.Sprint(i), nil)
		if i == 49 {
			next(t, ch, time.Second)
		}
	}
	unblock()
	finish(t, c)
	for _, name := range []string{"100", "150"} {
		b := next(t, ch, time.Second)
		if b.SDK.Dropped != 50 || b.Events[0].Event != name {
			t.Fatal(b.SDK, name)
		}
	}
}

func TestInitAndDefaults(t *testing.T) {
	ep, ch := server(t, nil)
	var warnings []string
	c := Init("k&?", ep, WithStorageDirectory(t.TempDir()), WithLogger(func(s string) { warnings = append(warnings, s) }))
	defer singleton.Store(nil)
	if Init("other", WithFlushAt(1)) != c || len(warnings) != 1 || !strings.HasPrefix(warnings[0], "duckpanel: ") {
		t.Fatal(warnings)
	}
	var settings config
	if err := c.call(context.Background(), func(w *worker) { settings = w.config }); err != nil {
		t.Fatal(err)
	}
	if settings.at != 50 || settings.interval != 10*time.Second || settings.limit != 10000 || settings.timeout != 30*time.Second {
		t.Fatal(settings)
	}
	Track("kept", nil)
	finish(t, c)
	if next(t, ch, time.Second).Events[0].Event != "kept" {
		t.Fatal("changed settings")
	}
}

func TestFlushDeadline(t *testing.T) {
	release := make(chan struct{})
	ep, ch := server(t, func(n int) int { <-release; return 204 })
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	c := New("k&?", ep, WithStorageDirectory(t.TempDir()))
	c.Track("pending", nil)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if err := c.Flush(ctx); err != context.DeadlineExceeded {
		t.Fatal(err)
	}
	next(t, ch, time.Second)
	unblock()
	finish(t, c)
	if len(ch) != 0 {
		t.Fatal("duplicate after cancelled flush")
	}
}

func TestNetworkAndServerBackoff(t *testing.T) {
	ep, ch := server(t, func(n int) int {
		switch n {
		case 1:
			return 0
		case 2:
			return 503
		}
		return 204
	})
	clk := newFakeClock()
	c := New("k&?", clk.option(), ep, WithStorageDirectory(t.TempDir()), WithFlushAt(1))
	c.Track("offline", nil)
	a := next(t, ch, time.Second)
	// Advance inside the worker so the clock cannot move between reading
	// the remaining delay and registering the wake timer.
	advanceRetry := func(attempt int, low, high time.Duration) {
		t.Helper()
		ready := false
		for !ready {
			if err := c.call(context.Background(), func(w *worker) {
				if len(w.Outbox) != 1 || w.Outbox[0].Attempts > attempt {
					t.Errorf("unexpected outbox: %+v", w.Outbox)
					ready = true
					return
				}
				p := w.Outbox[0]
				if p.Attempts != attempt {
					return
				}
				ready = true
				delay := p.Due.Sub(clk.Now())
				if delay < low || delay > high {
					t.Errorf("attempt %d delay %v outside [%v, %v]", attempt, delay, low, high)
				}
				clk.Advance(delay - time.Millisecond)
			}); err != nil {
				t.Fatal(err)
			}
		}
		if err := c.call(context.Background(), func(w *worker) {
			if len(ch) != 0 {
				t.Error("early retry")
			}
			clk.Advance(time.Millisecond)
		}); err != nil {
			t.Fatal(err)
		}
	}
	advanceRetry(1, 800*time.Millisecond, 1200*time.Millisecond)
	b := next(t, ch, 2*time.Second)
	advanceRetry(2, 1600*time.Millisecond, 2400*time.Millisecond)
	d := next(t, ch, 3*time.Second)
	if !bytes.Equal(a.raw, b.raw) || !bytes.Equal(b.raw, d.raw) {
		t.Fatal("retry bytes changed")
	}
	finish(t, c)
}

var reservedNames = []string{"$error", "$timing", "$app_start", "$screen_load", "$web_vitals", "$hang", "$frame_stats", "$network_stats", "$group_set"}

func TestTrackReservedNames(t *testing.T) {
	ep, ch := server(t, nil)
	warnings := 0
	c := New("k&?", ep, WithStorageDirectory(t.TempDir()), WithLogger(func(string) { warnings++ }))
	for i, name := range reservedNames {
		c.Track(name, nil)
		if warnings != i+1 {
			t.Errorf("after %s got %d warnings, want %d", name, warnings, i+1)
		}
	}
	c.Track("valid", nil)
	finish(t, c)
	events := next(t, ch, time.Second).Events
	if len(events) != 1 || events[0].Event != "valid" {
		t.Fatalf("expected only valid, got %v", events)
	}
}

func TestReservedProperties(t *testing.T) {
	names := []string{"$session_start", "$groups", "$referrer_host", "$utm_source", "$utm_medium", "$utm_campaign", "$utm_term", "$utm_content"}
	for _, source := range []string{"track", "register", "server", "context", "defaults"} {
		t.Run(source, func(t *testing.T) {
			ep, ch := server(t, nil)
			p := map[string]any{"keep": true}
			for _, k := range names {
				p[k] = "caller"
			}
			warnings := make(map[string]int)
			log := WithLogger(func(s string) {
				name, _, _ := strings.Cut(strings.TrimPrefix(s, "duckpanel: "), " ")
				warnings[name]++
			})
			if source == "track" || source == "register" {
				c := New("k&?", ep, log, WithStorageDirectory(t.TempDir()))
				if source == "register" {
					c.Register(p)
					c.Track("valid", nil)
				} else {
					c.Track("valid", p)
				}
				finish(t, c)
			} else {
				opts := []Option{ep, log}
				if source == "defaults" {
					opts = append(opts, WithDefaultProps(p))
				}
				c := NewServerClient("k&?", opts...)
				switch source {
				case "context":
					c.Context("u", p).Track("valid", nil)
				case "defaults":
					c.Track("u", "valid", nil)
				default:
					c.Track("u", "valid", p)
				}
				if err := c.Shutdown(context.Background()); err != nil {
					t.Fatal(err)
				}
			}
			events := next(t, ch, time.Second).Events
			var got map[string]any
			if len(events) != 1 || json.Unmarshal(events[0].Props, &got) != nil || got["keep"] != true {
				t.Fatal(events)
			}
			for _, k := range names {
				if got[k] == "caller" || p[k] != "caller" || warnings[k] != 1 {
					t.Fatalf("%s sent=%v original=%v warnings=%v", k, got[k], p[k], warnings)
				}
			}
		})
	}
}

func TestSavedReservedProperties(t *testing.T) {
	dir := t.TempDir()
	state := `{"Anonymous":"anon","Super":{"$groups":{"team":"old"},"keep":1}}`
	if err := os.WriteFile(internal.StatePath(dir, "k&?"), []byte(state), 0600); err != nil {
		t.Fatal(err)
	}
	ep, ch := server(t, nil)
	c := New("k&?", ep, WithStorageDirectory(dir), WithLogger(func(s string) { t.Errorf("unexpected warning: %s", s) }))
	c.Track("tracked", nil)
	c.CaptureError(fmt.Errorf("failure"), nil)
	finish(t, c)
	events := next(t, ch, time.Second).Events
	if len(events) != 2 || events[0].Event != "tracked" || events[1].Event != "$error" {
		t.Fatalf("expected tracked and $error, got %v", events)
	}
	for _, e := range events {
		var props map[string]any
		if err := json.Unmarshal(e.Props, &props); err != nil {
			t.Fatal(err)
		}
		if _, found := props["$groups"]; found || props["keep"] != float64(1) {
			t.Errorf("%s properties: %v", e.Event, props)
		}
	}
}
