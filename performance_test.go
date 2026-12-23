package duckpanel

import (
	"maps"
	"math"
	"os"
	"testing"

	"github.com/duckpanel/duckpanel-go/internal"
)

func TestPerformanceOptions(t *testing.T) {
	const clamped = "duckpanel: performance_sample_rate clamped to 0–1"
	for _, tc := range []struct {
		name    string
		opt     Option
		frames  bool
		rate    float64
		warning string
	}{
		{"default", nil, true, 1, ""},
		{"nil", WithPerformance(nil), true, 1, ""},
		{"frames", WithPerformance(map[string]bool{"frames": false}), false, 1, ""},
		{"invalid", WithPerformance(map[string]bool{"bogus": true, "frames": false}), true, 1, "duckpanel: invalid performance, using defaults"},
		{"high", WithPerformanceSampleRate(1.5), true, 1, clamped},
		{"low", WithPerformanceSampleRate(-1), true, 0, clamped},
		{"nan", WithPerformanceSampleRate(math.NaN()), true, 1, "duckpanel: invalid performance_sample_rate, using 1"},
		{"fraction", WithPerformanceSampleRate(.25), true, .25, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var warnings string
			w := newWorker("key", []Option{tc.opt, WithLogger(func(s string) { warnings += s })})
			want := map[string]bool{"app_start": true, "screen_load": true, "web_vitals": true, "hangs": true, "frames": tc.frames, "network": true}
			if !maps.Equal(w.performance, want) || w.performanceSampleRate != tc.rate || warnings != tc.warning {
				t.Fatalf("performance=%v rate=%v warnings=%q", w.performance, w.performanceSampleRate, warnings)
			}
		})
	}
}

func TestPerformanceSample(t *testing.T) {
	dir := t.TempDir()
	path := internal.StatePath(dir, "key")
	read := func() float64 {
		t.Helper()
		s, err := internal.Load(path)
		if err != nil || s.Sample == nil || *s.Sample < 0 || *s.Sample >= 1 {
			t.Fatalf("invalid sample %v, err=%v", s.Sample, err)
		}
		return *s.Sample
	}
	c := New("key", offlineEndpoint(t), WithStorageDirectory(dir))
	c.stop()
	<-c.done
	sample := read()
	c = New("key", offlineEndpoint(t), WithStorageDirectory(dir))
	defer func() { c.stop(); <-c.done }()
	for _, step := range []func(){nil, c.Reset, c.OptOut, c.OptIn} {
		if step != nil {
			step()
		}
		if got := read(); got != sample {
			t.Fatalf("sample changed from %v to %v", sample, got)
		}
	}
}

func TestPerformanceSampleMigration(t *testing.T) {
	for _, field := range []string{"", `,"sample":2`, `,"sample":-1`} {
		dir := t.TempDir()
		path := internal.StatePath(dir, "key")
		data := `{"Anonymous":"id","Events":[{"event":"queued","distinct_id":"id","props":{}}]` + field + "}"
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		c := New("key", offlineEndpoint(t), WithStorageDirectory(dir), newFakeClock().option())
		c.stop()
		<-c.done
		s, err := internal.Load(path)
		if err != nil || len(s.Events) != 1 || s.Events[0].Event != "queued" || s.Sample == nil || *s.Sample < 0 || *s.Sample >= 1 {
			t.Fatalf("field %q: state=%+v err=%v", field, s, err)
		}
	}
}
