package duckpanel

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

func numbered(n int) map[string]any {
	m := make(map[string]any, n)
	for i := range n {
		m[fmt.Sprint("p", i)] = i
	}
	return m
}

func propsOf(t *testing.T, raw json.RawMessage) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// The SDK's own fields count toward the 255-property limit, so it never sends
// an event it would refuse from a caller. A refused first event leaves the
// session mark to the next queued event.
func TestDevicePropertyLimitCountsSDKFields(t *testing.T) {
	ep, ch := server(t, nil)
	opts := []Option{ep, WithStorageDirectory(t.TempDir()), WithRelease("r1"), WithUpdateID("u1"), WithEnvironment("staging"), WithLogger(func(string) {})}
	c := New("k&?", opts...)
	c.Screen("S")
	c.Group("company", "acme", nil)
	c.Track("marked", nil)
	c.Track("unmarked", nil)
	finish(t, c)
	b := next(t, ch, 5*time.Second)
	base := propsOf(t, b.Events[1].Props)
	for _, k := range []string{"$release", "$update_id", "$environment", "$screen_name", "$groups", "$session_id"} {
		if _, ok := base[k]; !ok {
			t.Fatalf("unmarked event lacks %s: %v", k, base)
		}
	}
	room := 255 - len(base)

	var warnings []string
	c = New("k&?", append(opts, WithLogger(func(s string) { warnings = append(warnings, s) }))...)
	c.Screen("S")
	c.Track("over", numbered(room))  // base + room + $session_start = 256
	c.Track("fit", numbered(room-1)) // 255 with the mark
	c.Track("full", numbered(room))  // 255 without the mark
	finish(t, c)
	b = next(t, ch, 5*time.Second)
	if len(b.Events) != 2 || b.SDK.Dropped != 1 || len(warnings) != 1 || !strings.Contains(warnings[0], "255") {
		t.Fatalf("events=%d dropped=%d warnings=%v", len(b.Events), b.SDK.Dropped, warnings)
	}
	fit, full := propsOf(t, b.Events[0].Props), propsOf(t, b.Events[1].Props)
	if b.Events[0].Event != "fit" || len(fit) != 255 || fit["$session_start"] != true {
		t.Fatalf("fit: %s with %d props, mark %v", b.Events[0].Event, len(fit), fit["$session_start"])
	}
	if _, marked := full["$session_start"]; b.Events[1].Event != "full" || len(full) != 255 || marked {
		t.Fatalf("full: %s with %d props, marked %v", b.Events[1].Event, len(full), marked)
	}
}

func TestServerPropertyLimitCountsGroups(t *testing.T) {
	ep, ch := server(t, nil)
	var warnings []string
	c := NewServerClient("k&?", ep, WithRelease("r1"), WithEnvironment("staging"), WithLogger(func(s string) { warnings = append(warnings, s) }))
	c.Track("u", "plain", nil)
	if err := c.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	b := next(t, ch, 5*time.Second)
	room := 255 - len(propsOf(t, b.Events[0].Props))
	groups := WithGroups(map[string]string{"company": "acme"})
	c.Track("u", "over", numbered(room), groups)  // base + room + $groups = 256
	c.Track("u", "fit", numbered(room-1), groups) // 255
	if err := c.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	b = next(t, ch, 5*time.Second)
	if len(b.Events) != 1 || b.SDK.Dropped != 1 || len(warnings) != 1 || !strings.Contains(warnings[0], "255") {
		t.Fatalf("events=%d dropped=%d warnings=%v", len(b.Events), b.SDK.Dropped, warnings)
	}
	fit := propsOf(t, b.Events[0].Props)
	if b.Events[0].Event != "fit" || len(fit) != 255 || fit["$groups"] == nil {
		t.Fatalf("fit: %s with %d props, groups %v", b.Events[0].Event, len(fit), fit["$groups"])
	}
}
