package duckpanel

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/duckpanel/duckpanel-go/internal"
)

func properties(t *testing.T, e internal.Event) map[string]any {
	var p map[string]any
	if err := json.Unmarshal(e.Props, &p); err != nil {
		t.Fatal(err)
	}
	return p
}

func checkTrail(t *testing.T, c *Client, n int, last string) {
	t.Helper()
	if err := c.call(context.Background(), func(w *worker) {
		if len(w.trail) != n || n > 0 && w.trail[n-1].Message != last {
			t.Errorf("trail = %v", w.trail)
		}
	}); err != nil {
		t.Fatal(err)
	}
}

func TestIdentity(t *testing.T) {
	ep, ch := server(t, nil)
	dir := WithStorageDirectory(t.TempDir())
	var warnings []string
	log := WithLogger(func(s string) { warnings = append(warnings, s) })
	c := New("k&?", ep, dir, log, WithAppVersion("2"), WithEnvironment("test"), WithRelease("2+1"))
	c.Register(map[string]any{"tier": "free", "$platform": "super", "$session_id": "super"})
	c.Track("start", nil)
	c.Identify("")
	c.Identify("u")
	c.Identify("u")
	checkTrail(t, c, 2, "$identify")
	c.SetUserProperties(map[string]any{"x": 1})
	c.SetOnce(map[string]any{"x": 2})
	c.Increment("x")
	c.Track("override", map[string]any{"tier": "paid", "$session_id": "caller", "$os": "caller"})
	many := map[string]any{}
	for i := range 253 {
		many[fmt.Sprint(i)] = i
	}
	c.Track("overflow", many)
	finish(t, c)
	b := next(t, ch, time.Second)
	if len(warnings) != 2 || !strings.Contains(warnings[1], "255") || len(b.Events) != 6 || b.SDK.Dropped != 1 {
		t.Fatal(warnings, b.SDK, len(b.Events))
	}
	a := b.Events[0]
	p := properties(t, a)
	platform := runtime.GOOS
	if platform == "darwin" {
		platform = "macos"
		if p["$os_version"] == nil {
			t.Fatal(p)
		}
	}
	if p["$platform"] != platform || p["$os"] != platform || p["$app_version"] != "2" || p["$session_id"] == "super" || len(a.DistinctID) != 36 || a.DistinctID[14] != '4' {
		t.Fatal(p)
	}
	if properties(t, b.Events[1])["$anon_distinct_id"] != a.DistinctID {
		t.Fatal("link")
	}
	for i, name := range []string{"$set", "$set_once", "$add"} {
		e := b.Events[i+2]
		if e.Event != name || e.DistinctID != "u" || properties(t, e)[name].(map[string]any)["x"] != []float64{1, 2, 1}[i] {
			t.Fatal(e)
		}
	}
	q := properties(t, b.Events[5])
	if q["tier"] != "paid" || q["$session_id"] != "caller" || q["$os"] != "caller" {
		t.Fatal(q)
	}
	c = New("k&?", ep, dir)
	c.Track("resume", nil)
	c.Identify("v")
	c.Reset()
	checkTrail(t, c, 0, "")
	c.Track("fresh", nil)
	finish(t, c)
	es := next(t, ch, time.Second).Events
	r := properties(t, es[0])
	s := properties(t, es[2])
	if es[0].DistinctID != "u" || r["tier"] != "free" || r["$session_id"] == p["$session_id"] || properties(t, es[1])["$anon_distinct_id"] != a.DistinctID || s["tier"] != nil || s["$session_id"] == r["$session_id"] || es[2].DistinctID == a.DistinctID || len(es[2].DistinctID) != 36 {
		t.Fatal(es)
	}
}

func TestSessionAndLifetime(t *testing.T) {
	root := os.Getenv("DUCKPANEL_CONTRACT")
	if root == "" {
		tag, err := os.ReadFile("CONTRACT_VERSION")
		if err != nil {
			t.Fatal(err)
		}
		root = ".cache/sdk-contract-" + strings.TrimSpace(string(tag))
	}
	data, err := os.ReadFile(filepath.Join(root, "fixtures", "ttl-cases.json"))
	var cases []struct {
		Time int64 `json:"time_ms"`
		TTL  map[string]any
		Days int
	}
	if err != nil || json.Unmarshal(data, &cases) != nil {
		t.Fatal(err)
	}
	f := cases[0]
	now := time.UnixMilli(f.Time)
	dir := WithStorageDirectory(t.TempDir())
	c := New("k&?", dir, offlineEndpoint(t), WithTTL(f.TTL), option(func(cfg *config) { cfg.now = func() time.Time { return now } }))
	c.Track("one", nil, WithTTL(map[string]any{"days": 2}))
	now = now.Add(30 * time.Minute)
	c.Track("$two", nil, WithTTL(map[string]any{"days": 1}))
	now = now.Add(30*time.Minute + time.Millisecond)
	c.Track("three", nil, WithTTL(map[string]any{"days": 100}))
	finish(t, c)
	ep, ch := server(t, nil)
	finish(t, New("k&?", dir, ep))
	es := next(t, ch, time.Second).Events
	checkSessionMarks(t, es, true, false, true)
	id := func(i int) any { return properties(t, es[i])["$session_id"] }
	if id(0) != id(1) || id(1) == id(2) || es[0].TTLDays != 2 || es[1].TTLDays != f.Days || es[2].TTLDays != f.Days {
		t.Fatal(es)
	}
}

func TestConsent(t *testing.T) {
	ep, ch := server(t, nil)
	dir := WithStorageDirectory(t.TempDir())
	c := New("k&?", dir, offlineEndpoint(t))
	c.Identify("u")
	finish(t, c)
	out := WithOptOutByDefault(true)
	c = New("k&?", dir, ep, out, WithLogger(func(s string) { t.Error(s) }))
	if !c.HasOptedOut() {
		t.Fatal("default")
	}
	c.Track("", nil)
	c.Register(map[string]any{"bad": true})
	c.Identify("bad")
	c.Increment("x")
	c.SetOnce(nil)
	c.SetUserProperties(nil)
	c.OptIn()
	c.Track("keep", nil)
	c.OptIn()
	checkTrail(t, c, 0, "")
	finish(t, c)
	es := next(t, ch, time.Second).Events
	if len(es) != 1 || es[0].DistinctID != "u" || es[0].Event != "keep" || properties(t, es[0])["bad"] != nil {
		t.Fatal(es)
	}
	c = New("k&?", dir, ep, out)
	if c.HasOptedOut() {
		t.Fatal("saved in")
	}
	c.Track("discard", nil)
	c.Track("", nil)
	c.OptOut()
	checkTrail(t, c, 0, "")
	c.Reset()
	finish(t, c)
	c = New("k&?", dir, ep)
	if !c.HasOptedOut() {
		t.Fatal("saved out")
	}
	c.OptIn()
	c.Track("after", nil)
	finish(t, c)
	b := next(t, ch, time.Second)
	if len(b.Events) != 1 || b.Events[0].DistinctID == "u" || b.SDK.Dropped != 0 {
		t.Fatal(b)
	}
}

func TestOptOutInFlight(t *testing.T) {
	release := make(chan struct{})
	ep, ch := server(t, func(n int) int {
		if n == 1 {
			<-release
			return 503
		}
		return 204
	})
	c := New("k&?", ep, WithStorageDirectory(t.TempDir()), WithFlushAt(1))
	c.Track("started", nil)
	<-ch
	c.Track("pending", nil)
	c.OptOut()
	c.OptIn()
	c.Track("new", nil)
	close(release)
	if err := c.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := c.call(context.Background(), func(w *worker) {
		if len(w.Outbox) != 0 {
			t.Error("retry survived")
		}
	}); err != nil {
		t.Fatal(err)
	}
	finish(t, c)
	if len(ch) != 1 || (<-ch).Events[0].Event != "new" {
		t.Fatal("sent stale events")
	}
}

func TestLocale(t *testing.T) {
	for value, want := range map[string]string{"en_US.UTF-8": "en-US", "zh_Hant_TW": "zh-Hant-TW", "C": "", "POSIX": "", "invalid locale": ""} {
		if got := locale(value); got != want {
			t.Errorf("%q got %q want %q", value, got, want)
		}
	}
}

func TestBeforeInit(t *testing.T) {
	Identify("u")
	Register(nil)
	SetUserProperties(nil)
	SetOnce(nil)
	Increment("n")
	OptOut()
	OptIn()
	Reset()
	if HasOptedOut() {
		t.Error("unexpected consent")
	}
}
