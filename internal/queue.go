package internal

import (
	"bytes"
	"compress/gzip"
	crypto "crypto/rand"
	"fmt"
	"math/rand/v2"
	"slices"
	"time"
)

func UUID() string {
	var b [16]byte
	if _, err := crypto.Read(b[:]); err != nil {
		return ""
	}
	b[6] = b[6]&15 | 64
	b[8] = b[8]&63 | 128
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

type Pending struct {
	Body     []byte
	Count    int
	Attempts int
	Due      time.Time
}

type Queue struct {
	Events  []Event
	Outbox  []*Pending
	Dropped int
}

func (q *Queue) Trim(limit int) {
	total := len(q.Events)
	for _, p := range q.Outbox {
		total += p.Count
	}
	for total > limit && len(q.Outbox) > 0 {
		n := q.Outbox[0].Count
		q.Dropped += n
		total -= n
		q.Outbox[0] = nil
		q.Outbox = q.Outbox[1:]
	}
	if n := total - limit; n > 0 {
		q.Dropped += n
		clear(q.Events[:n])
		q.Events = q.Events[n:]
	}
}

// Build freezes even the compression bytes before the first attempt.
func (q *Queue) Build(threshold int, all bool, sdk SDK) error {
	for len(q.Events) > 0 && (all || len(q.Events) >= threshold) {
		size := min(threshold, len(q.Events))
		sdk.Dropped = q.Dropped
		id := UUID()
		if id == "" {
			return fmt.Errorf("cannot create batch ID")
		}
		raw, err := BuildBatch(id, sdk, q.Events[:size])
		if err != nil {
			return err
		}
		var buf bytes.Buffer
		z := gzip.NewWriter(&buf)
		if _, err = z.Write(raw); err != nil {
			return err
		}
		if err = z.Close(); err != nil {
			return err
		}
		q.Outbox = append(q.Outbox, &Pending{Body: buf.Bytes(), Count: size})
		q.Dropped = 0
		clear(q.Events[:size])
		q.Events = q.Events[size:]
	}
	return nil
}

func (q *Queue) Complete(sent *Pending, retry bool, now time.Time) {
	for i, p := range q.Outbox {
		if p != sent {
			continue
		}
		if retry {
			seconds := min(300, 1<<min(9, p.Attempts))
			p.Due = now.Add(time.Duration(float64(seconds) * (.8 + .4*rand.Float64()) * float64(time.Second)))
			p.Attempts++
		} else {
			q.Outbox = slices.Delete(q.Outbox, i, i+1)
		}
		return
	}
	// Eviction or opt-out removed this batch while the request was in flight.
}
