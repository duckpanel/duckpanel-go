package internal

import (
	"bytes"
	"context"
	"net/http"
)

// Retry returns whether the frozen body must remain in the outbox.
func Retry(ctx context.Context, client *http.Client, url string, body []byte) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return true
	}
	req.Header.Set("Content-Type", "text/plain")
	resp, err := client.Do(req)
	if err != nil {
		return true
	}
	resp.Body.Close()
	return resp.StatusCode == 429 || resp.StatusCode >= 500 && resp.StatusCode < 600
}
