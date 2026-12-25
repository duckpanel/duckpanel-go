package internal

import (
	"bufio"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

type State struct {
	Queue
	Sample     *float64 `json:"sample,omitempty"`
	JournalSeq uint64   `json:"journal_seq"`
	Anonymous  string
	User       string
	Groups     map[string]string `json:"groups,omitempty"`
	Super      map[string]json.RawMessage
	OptedOut   *bool
	journalErr error
}

func StatePath(dir, key string) string {
	return filepath.Join(dir, fmt.Sprintf("%x.json", sha256.Sum256([]byte(key))))
}

func Load(path string) (State, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return State{}, nil
	}
	if err != nil {
		return State{}, err
	}
	var s State
	if err = json.Unmarshal(data, &s); err != nil {
		return State{}, err
	}
	bad := errors.New("invalid saved state")
	if s.Anonymous == "" || s.Dropped < 0 {
		return State{}, bad
	}
	for _, p := range s.Outbox {
		if p == nil || p.Count < 1 || p.Count > 500 || p.Attempts < 0 || len(p.Body) == 0 {
			return State{}, bad
		}
	}
	for _, e := range s.Events {
		if e.Event == "" || e.DistinctID == "" || len(e.Props) == 0 {
			return State{}, bad
		}
	}
	return s, nil
}

func (s *State) Save(path string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".state-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(s)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err := os.Rename(f.Name(), path); err != nil {
		return err
	}
	err = os.Truncate(journalPath(path), 0)
	if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	if err == nil {
		s.journalErr = nil
	}
	return err
}

func journalPath(path string) string {
	return strings.TrimSuffix(path, ".json") + ".journal"
}

type journalEntry struct {
	Seq   uint64 `json:"seq"`
	Event Event  `json:"event"`
}

func (s *State) Append(path string, e Event) error {
	if s.journalErr != nil {
		return s.journalErr
	}
	s.JournalSeq++
	line, err := json.Marshal(journalEntry{s.JournalSeq, e})
	if err != nil {
		return err
	}
	f, err := os.OpenFile(journalPath(path), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(append(line, '\n'))
	closeErr := f.Close()
	if err != nil {
		return err
	}
	return closeErr
}

func (s *State) Replay(path string, limit int, warn func(string)) error {
	f, err := os.Open(journalPath(path))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	reader := bufio.NewReader(f)
	var complete int64
	warned := false
	for {
		line, err := reader.ReadBytes('\n')
		if errors.Is(err, io.EOF) {
			if len(line) != 0 {
				// A failed startup snapshot must not let an append join the torn line.
				s.journalErr = os.Truncate(journalPath(path), complete)
			}
			return s.journalErr
		}
		if err != nil {
			return err
		}
		complete += int64(len(line))
		var entry journalEntry
		if json.Unmarshal(line, &entry) != nil || entry.Seq == 0 || !validJournalEvent(entry.Event, line) {
			if !warned {
				warn("duckpanel: unreadable journal entry")
				warned = true
			}
			continue
		}
		if entry.Seq <= s.JournalSeq {
			continue
		}
		s.JournalSeq = entry.Seq
		s.Events = append(s.Events, entry.Event)
		s.Trim(limit)
	}
}

func validJournalEvent(e Event, line []byte) bool {
	// Event's zero time is valid, but a missing or null time isn't.
	var fields struct {
		Event struct {
			Time    *int64
			TTLDays json.RawMessage `json:"ttl_days"`
		}
	}
	return e.Event != "" && e.DistinctID != "" && len(e.Props) > 0 && e.Props[0] == '{' &&
		json.Unmarshal(line, &fields) == nil && fields.Event.Time != nil && string(fields.Event.TTLDays) != "null"
}
