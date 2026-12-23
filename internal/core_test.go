package internal

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

func fixtures(t *testing.T) string {
	t.Helper()
	root := os.Getenv("DUCKPANEL_CONTRACT")
	if root == "" {
		tag, err := os.ReadFile("../CONTRACT_VERSION")
		if err != nil {
			t.Fatal(err)
		}
		root = ".cache/sdk-contract-" + strings.TrimSpace(string(tag))
	}
	if !filepath.IsAbs(root) {
		root = filepath.Join("..", root)
	}
	return filepath.Join(root, "fixtures")
}
func readFixture(t *testing.T, path string, out any) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(data, out); err != nil {
		t.Fatal(err)
	}
}
func TestWire(t *testing.T) {
	paths, err := filepath.Glob(filepath.Join(fixtures(t), "requests", "*.json"))
	if err != nil || len(paths) < 6 {
		t.Fatalf("requests: %v %v", paths, err)
	}
	for _, path := range paths {
		t.Run(filepath.Base(path), func(t *testing.T) {
			var want map[string]any
			readFixture(t, path, &want)
			var b Batch
			readFixture(t, path, &b)
			if BatchPath("test") != want["_url"] {
				t.Fatal("request target")
			}
			for key := range want {
				if strings.HasPrefix(key, "_") {
					delete(want, key)
				}
			}
			body, err := BuildBatch(b.ID, b.SDK, b.Events)
			if err != nil {
				t.Fatal(err)
			}
			var got map[string]any
			if err = json.Unmarshal(body, &got); err != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("%s: %v", body, err)
			}
		})
	}
	if BatchPath("a&b") != "/v1/batch?key=a%26b" {
		t.Error("key escaping")
	}
}

type broken struct{}

func (broken) MarshalJSON() ([]byte, error) { panic("bad input") }

func TestBuildBatchRejectsInvalidCounts(t *testing.T) {
	for _, tc := range []struct {
		name            string
		events, dropped int
	}{
		{"empty", 0, 0},
		{"oversized", 501, 0},
		{"negative dropped", 1, -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := BuildBatch("7a559543-603b-4a4e-b29e-e2d44f281d7f", SDK{Name: "go", Version: "0.0.1", Dropped: tc.dropped}, make([]Event, tc.events)); err == nil {
				t.Fatalf("accepted %d events and %d dropped", tc.events, tc.dropped)
			}
		})
	}
}

func TestValidate(t *testing.T) {
	props := map[string]any{}
	for i := 0; i < 254; i++ {
		props[strconv.Itoa(i)] = true
	}
	check := func(name string, ok bool, layers ...map[string]any) {
		t.Helper()
		var warnings []string
		got := ValidateTrack(name, func(s string) { warnings = append(warnings, s) }, layers...)
		if (got != nil) != ok || (ok && len(warnings) != 0) || (!ok && (len(warnings) != 1 || !strings.HasPrefix(warnings[0], "duckpanel: "))) {
			t.Fatalf("want valid=%v, warnings %v", ok, warnings)
		}
	}
	check("", false)
	check("$error", false)
	check(strings.Repeat("😀", 255), true, props, map[string]any{"$os": "linux"})
	check(strings.Repeat("😀", 256), false)
	check("x", false, props, map[string]any{"$os": "linux", "$session_id": "a"})
	s := strings.Repeat("é", 4095)
	deep := []any{map[string]any{"a": []int{1}}}
	check("x", true, map[string]any{"s": s, "d": deep})
	for _, bad := range []any{s + "x", []any{deep}, math.NaN(), math.Inf(1), math.Inf(-1), broken{}} {
		check("x", false, map[string]any{"v": bad})
	}
}

func TestTTL(t *testing.T) {
	var cases []struct {
		Time int64 `json:"time_ms"`
		TTL  map[string]any
		Days int
	}
	readFixture(t, filepath.Join(fixtures(t), "ttl-cases.json"), &cases)
	if len(cases) != 8 {
		t.Fatal(len(cases))
	}
	zone, err := time.LoadLocation("Pacific/Auckland")
	if err != nil {
		t.Fatal(err)
	}
	warn := func(s string) { t.Error(s) }
	for _, c := range cases {
		now := time.UnixMilli(c.Time).In(zone)
		parts, ok := ParseTTL(c.TTL)
		if !ok || parts.DaysAt(now) != c.Days || parts.ForEvent("x", now, nil, warn) != min(c.Days, 3650) {
			t.Errorf("%v %v", now, parts)
		}
	}
	now := time.Date(2026, 1, 31, 23, 0, 0, 0, time.UTC).In(zone)
	base := ValidTTL(map[string]any{"months": 1}, now, warn)
	// Auckland is already on January 31, but UTC still has 29 days to February 28.
	jan30 := time.Date(2026, 1, 30, 23, 0, 0, 0, time.UTC).In(zone)
	if got := base.DaysAt(jan30); got != 29 {
		t.Errorf("one month from %v: got %d days, want 29", jan30, got)
	}
	short := map[string]any{"days": 2}
	if base.ForEvent("$identify", now, short, warn) != 28 || base.ForEvent("x", now, short, warn) != 2 || base.ForEvent("x", now.Add(24*time.Hour), map[string]any{"days": 90}, warn) != 28 || base.ForEvent("x", now.Add(29*24*time.Hour), nil, warn) != 31 {
		t.Error("UTC recomputation or override")
	}
	for _, bad := range []any{1, "1", map[string]any{}, map[string]any{"months": 120}, map[string]any{"days": 1, "x": 1}, map[string]any{"days": 0}, map[string]any{"days": 3651}, map[string]any{"days": -1, "weeks": 1}, map[string]any{"days": 1.5}, map[string]any{"days": math.NaN()}, map[string]any{"days": "1"}} {
		var lines []string
		got := base.ForEvent("x", now, bad, func(s string) { lines = append(lines, s) })
		if got != 28 || len(lines) != 1 || lines[0] != "duckpanel: ttl must be { months, weeks, days } in whole numbers, adding up to 1 to 3650 days; ignored" {
			t.Errorf("%v: %d %v", bad, got, lines)
		}
	}
}
