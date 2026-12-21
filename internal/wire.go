package internal

import (
	"encoding/json"
	"errors"
	"net/url"
)

type SDK struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Dropped int    `json:"dropped,omitempty"`
}
type Event struct {
	Event      string          `json:"event"`
	Time       int64           `json:"time"`
	DistinctID string          `json:"distinct_id"`
	Props      json.RawMessage `json:"props"`
	TTLDays    int             `json:"ttl_days,omitempty"`
}
type Batch struct {
	ID     string  `json:"batch_id"`
	SDK    SDK     `json:"sdk"`
	Events []Event `json:"events"`
}

func BatchPath(key string) string { return "/v1/batch?key=" + url.QueryEscape(key) }

// BuildBatch freezes queued events for retries. The caller supplies a fresh UUID.
func BuildBatch(id string, sdk SDK, events []Event) ([]byte, error) {
	if len(events) < 1 || len(events) > 500 || sdk.Dropped < 0 {
		return nil, errors.New("duckpanel: invalid batch size or dropped count")
	}
	return json.Marshal(Batch{ID: id, SDK: sdk, Events: events})
}
