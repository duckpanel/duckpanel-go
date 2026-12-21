package duckpanel

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/duckpanel/duckpanel-go/internal"
)

func TestEndpointRetry(t *testing.T) {
	defer singleton.Store(nil)
	dir := WithStorageDirectory(t.TempDir())
	var warnings []string
	log := WithLogger(func(s string) { warnings = append(warnings, s) })
	bad := WithEndpoint("ftp://x")
	if Init("key", dir, bad, log) != nil {
		t.Fatal("invalid endpoint initialized device")
	}
	Track("ignored", nil)
	s := NewServerClient("key", bad, log)
	s.Track("id", "ignored", nil)
	if s != nil || len(warnings) != 2 {
		t.Fatal(warnings)
	}
	for _, w := range warnings {
		if w != "duckpanel: invalid endpoint; expected an http(s) base URL without query or fragment" {
			t.Fatal(w)
		}
	}
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.URL.RequestURI() != "/prefix/v1/batch?key=key" {
			t.Error(r.URL)
		}
	}))
	defer srv.Close()
	ep := WithEndpoint(srv.URL + "/prefix///")
	c := Init("key", dir, ep)
	c.Track("valid", nil)
	finish(t, c)
	if requests.Load() != 1 {
		t.Fatal("expected one device request")
	}
	s = NewServerClient("key", ep)
	s.Track("id", "valid", nil)
	if err := s.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if requests.Load() != 2 {
		t.Fatal("expected one server request")
	}
}

func TestEndpointCases(t *testing.T) {
	const hosted = "https://ingest.duckpanel.io"
	if DefaultEndpoint != hosted || newWorker("key", nil).url != hosted+"/v1/batch?key=key" {
		t.Fatal("missing endpoint")
	}
	for _, tc := range []struct {
		input any
		want  string
	}{
		{nil, hosted},
		{"", hosted},
		{"   ", hosted},
		{"https://ingest.acme.dev", "https://ingest.acme.dev"},
		{"https://ingest.acme.dev///", "https://ingest.acme.dev"},
		{"http://localhost:8090/duckpanel/", "http://localhost:8090/duckpanel"},
		{"ftp://x.example", ""},
		{"x.example", ""},
		{"https://x.example/?a=1", ""},
		{"https://x.example/#f", ""},
		{42, ""},
		{"https://x?", ""},
		{"https://x#", ""},
		{"https:///x", ""},
	} {
		var warnings []string
		got := internal.ResolveEndpoint(tc.input, func(s string) { warnings = append(warnings, s) })
		if got != tc.want || (got == "" && (len(warnings) != 1 || warnings[0] != "duckpanel: invalid endpoint; expected an http(s) base URL without query or fragment")) || (got != "" && len(warnings) != 0) {
			t.Errorf("%v: got %q %v", tc.input, got, warnings)
		}
	}
}

// Keep persistence tests offline while retaining unsent batches for replay.
func offlineEndpoint(t *testing.T) Option {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) }))
	t.Cleanup(srv.Close)
	return WithEndpoint(srv.URL)
}
