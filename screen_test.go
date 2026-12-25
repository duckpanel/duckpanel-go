package duckpanel

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/duckpanel/duckpanel-go/internal"
)

func TestRouteName(t *testing.T) {
	for route, want := range map[string]string{
		"/orders/8841":                                 "/orders/*",
		"/orders/8841?tab=items":                       "/orders/*",
		"/docs/v1/intro#top":                           "/docs/v1/intro",
		"/settings/profile":                            "/settings/profile",
		"/u/3f2a9c1e-8b7d-4c6a-9e5f-1a2b3c4d5e6f/edit": "/u/*/edit",
		"/blog/2024/12/my-post":                        "/blog/*/*/my-post",
		"/level_1":                                     "/level_1", "/": "/", "?x": "/",
		"abcDEF123456ghiJKL": "*", "deadbeefcafe": "deadbeefcafe", "deadbeefcaf1": "*", "report-2024": "report-2024", "v1": "v1", "١٢٣": "١٢٣",
	} {
		if got := RouteName(route); got != want {
			t.Errorf("RouteName(%q) = %q, want %q", route, got, want)
		}
	}
}

func TestScreenBeforeInit(t *testing.T) {
	old := internal.DefaultLogger
	defer func() { internal.DefaultLogger = old }()
	var warning string
	internal.DefaultLogger = func(s string) { warning = s }
	Screen("home")
	if warning != "duckpanel: call before init" {
		t.Fatal(warning)
	}
}

func TestScreenReports(t *testing.T) {
	ep, ch := server(t, nil)
	clk := newFakeClock()
	var warnings []string
	var seen any
	c := New("k&?", ep, clk.option(), WithStorageDirectory(t.TempDir()), WithLogger(func(s string) { warnings = append(warnings, s) }), WithBeforeSend(func(p map[string]any) map[string]any { seen = p["$screen_name"]; return p }))
	c.CaptureError(errors.New("first"), nil)
	c.Screen("Order 8841")
	c.CaptureError(errors.New("order"), nil)
	if seen != "Order 8841" {
		t.Fatal(seen)
	}
	c.Screen(strings.Repeat("x", 300))
	c.CaptureError(errors.New("long"), nil)
	ducks := strings.Repeat("🦆", 200)
	c.Screen(ducks)
	c.Screen("")
	c.CaptureError(errors.New("empty"), nil)
	finish(t, c)
	if len(warnings) != 2 || warnings[0] != "duckpanel: screen name cut to 200 characters" || warnings[1] != "duckpanel: screen name required" {
		t.Fatal(warnings)
	}
	events := next(t, ch, time.Second).Events
	if len(events) != 4 {
		t.Fatal(len(events))
	}
	if _, ok := properties(t, events[0])["$screen_name"]; ok {
		t.Fatal("unexpected initial screen")
	}
	for i, want := range []string{"Order 8841", strings.Repeat("x", 200), ducks} {
		p := properties(t, events[i+1])
		trail := p["$trail"].([]any)
		last := trail[len(trail)-1].(map[string]any)
		if p["$screen_name"] != want || last["kind"] != "screen" || last["message"] != want || last["t"] != float64(clk.Now().UnixMilli()) {
			t.Fatal(p)
		}
	}
}

func TestScreenLifecycle(t *testing.T) {
	var seen any
	c := New("key", newFakeClock().option(), WithStorageDirectory(t.TempDir()), WithBeforeSend(func(p map[string]any) map[string]any { seen = p["$screen_name"]; return nil }))
	defer finish(t, c)
	check := func(want string) {
		t.Helper()
		seen = nil
		c.CaptureError(errors.New("check"), nil)
		if seen != want {
			t.Fatal(seen)
		}
	}
	c.Screen("home")
	c.Reset()
	check("home")
	c.OptOut()
	c.OptIn()
	check("home")
	c.OptOut()
	c.Screen("settings")
	if err := c.call(context.Background(), func(w *worker) {
		if len(w.trail) != 0 {
			t.Error(w.trail)
		}
	}); err != nil {
		t.Fatal(err)
	}
	c.OptIn()
	check("settings")
}

func TestServerWithoutScreen(t *testing.T) {
	ep, ch := server(t, nil)
	c := NewServerClient("k&?", ep, newFakeClock().option())
	c.CaptureError(errors.New("server"))
	if err := c.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, ok := properties(t, next(t, ch, time.Second).Events[0])["$screen_name"]; ok {
		t.Fatal("unexpected server screen")
	}
}

func TestScreenOnEvents(t *testing.T) {
	ep, ch := server(t, nil)
	c := New("k&?", ep, newFakeClock().option(), WithStorageDirectory(t.TempDir()))
	c.OptOut()
	c.Screen("Account")
	c.OptIn()
	c.Track("back", nil)
	c.Reset()
	c.Track("reset", nil)
	finish(t, c)
	events := next(t, ch, time.Second).Events
	if len(events) != 2 {
		t.Fatal(len(events))
	}
	for _, event := range events {
		if got := properties(t, event)["$screen_name"]; got != "Account" {
			t.Errorf("%s screen = %v, want Account", event.Event, got)
		}
	}
}

func TestScreenAtQueueTime(t *testing.T) {
	ep, ch := server(t, nil)
	c := New("k&?", ep, newFakeClock().option(), WithStorageDirectory(t.TempDir()))
	c.Track("before", nil)
	c.Screen("Shop")
	c.Track("browse", nil)
	c.Screen("Cart")
	c.Track("checkout", nil)
	c.Identify("user")
	c.SetUserProperties(map[string]any{"tier": "paid"})
	c.SetOnce(map[string]any{"first": true})
	c.Increment("visits")
	c.Time("load")
	c.TimeEnd("load", nil)
	c.Track("override", map[string]any{"$screen_name": "Caller"})
	finish(t, c)
	events := next(t, ch, time.Second).Events
	want := []string{"", "Shop", "Cart", "Cart", "Cart", "Cart", "Cart", "", "Caller"}
	if len(events) != len(want) {
		t.Fatal(len(events))
	}
	for i, event := range events {
		got, ok := properties(t, event)["$screen_name"]
		if ok != (want[i] != "") || ok && got != want[i] {
			t.Errorf("%s screen = %v, want %q", event.Event, got, want[i])
		}
	}
}
