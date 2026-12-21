package duckpanel_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"

	"github.com/duckpanel/duckpanel-go"
)

func Example() {
	endpoint := exampleEndpoint()
	defer endpoint.Close()
	dir, err := os.MkdirTemp("", "duckpanel")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(dir)

	client := duckpanel.New("project-key", duckpanel.WithEndpoint(endpoint.URL), duckpanel.WithStorageDirectory(dir))
	client.Track("Export started", map[string]any{"format": "csv"})
	if err := client.Close(context.Background()); err != nil {
		panic(err)
	}
	// Output: POST /v1/batch
}

func ExampleServerClient() {
	endpoint := exampleEndpoint()
	defer endpoint.Close()

	client := duckpanel.NewServerClient("project-key", duckpanel.WithEndpoint(endpoint.URL))
	events := client.Context("user-42", map[string]any{"route": "/orders"})
	events.Track("Orders viewed", nil)
	if err := client.Shutdown(context.Background()); err != nil {
		panic(err)
	}
	// Output: POST /v1/batch
}

// Use a local receiver so the examples never send data outside the process.
func exampleEndpoint() *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Println(r.Method, r.URL.Path)
		w.WriteHeader(http.StatusOK)
	}))
}
