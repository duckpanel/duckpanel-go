package duckpanel

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/duckpanel/duckpanel-go/internal"
)

func journalClient(t *testing.T, dir string, log func(string)) *Client {
	c := New("journal", WithStorageDirectory(dir), offlineEndpoint(t), WithFlushAt(500), WithMaxQueuedEvents(100), WithLogger(log))
	t.Cleanup(func() { c.stop(); <-c.done })
	return c
}

func journalState(t *testing.T, dir string) internal.State {
	t.Helper()
	s, err := internal.Load(internal.StatePath(dir, "journal"))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestJournalKill(t *testing.T) {
	if dir := os.Getenv("DUCKPANEL_KILL_CHILD"); dir != "" {
		c := journalClient(t, dir, func(string) {})
		c.Track("survivor", nil)
		// Hold the owner until killed so a slow parent cannot race the timer.
		_ = c.call(context.Background(), func(*worker) { fmt.Println("ready"); select {} })
		return
	}
	dir := t.TempDir()
	cmd := exec.Command(os.Args[0], "-test.run=^TestJournalKill$")
	cmd.Env = append(os.Environ(), "DUCKPANEL_KILL_CHILD="+dir)
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(pipe).ReadString('\n')
	killErr := cmd.Process.Kill()
	waitErr := cmd.Wait()
	if err != nil || line != "ready\n" || killErr != nil || waitErr == nil {
		t.Fatalf("child %q read %v kill %v wait %v", line, err, killErr, waitErr)
	}
	if len(journalState(t, dir).Events) != 0 {
		t.Fatal("already snapshotted")
	}
	journalClient(t, dir, func(string) {})
	if events := journalState(t, dir).Events; len(events) != 1 || events[0].Event != "survivor" {
		t.Fatalf("restored %v", events)
	}
}

func TestJournalReplay(t *testing.T) {
	const event = `{"event":"first","time":1,"distinct_id":"id","props":{}}`
	const entry = `{"seq":1,"event":` + event + "}\n"
	const old = `{"Anonymous":"id","Events":[` + event + "]}"
	var burst strings.Builder
	for i := 1; i <= 101; i++ {
		fmt.Fprintf(&burst, `{"seq":%d,"event":{"event":"e%d","time":1,"distinct_id":"id","props":{}}}`+"\n", i, i)
	}
	for _, tc := range []struct {
		name, state, lines, first string
		count, dropped, warnings  int
	}{
		{"legacy", old, "", "first", 1, 0, 0},
		{"torn", "", entry + `{"seq":2`, "first", 1, 0, 0},
		{"overlap", `{"journal_seq":2,` + old[1:], entry + strings.Replace(entry, "1", "2", 1), "first", 1, 0, 0},
		{"malformed", "", `{"seq":9,"event":{"event":"bad","distinct_id":"id","props":{}}}` + "\n{}\n" + entry, "first", 1, 0, 1},
		{"cap", "", burst.String(), "e2", 100, 1, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := internal.StatePath(dir, "journal")
			for file, data := range map[string]string{path: tc.state, strings.TrimSuffix(path, ".json") + ".journal": tc.lines} {
				if data != "" {
					if err := os.WriteFile(file, []byte(data), 0600); err != nil {
						t.Fatal(err)
					}
				}
			}
			warnings := 0
			journalClient(t, dir, func(msg string) {
				if msg == "duckpanel: unreadable journal entry" {
					warnings++
				}
			})
			s := journalState(t, dir)
			if len(s.Events) != tc.count || s.Events[0].Event != tc.first || s.Dropped != tc.dropped || warnings != tc.warnings || (tc.state != "" && s.Anonymous != "id") {
				t.Fatalf("events=%d dropped=%d warnings=%d anonymous=%q", len(s.Events), s.Dropped, warnings, s.Anonymous)
			}
		})
	}
}

func TestJournalTornTailAfterFailedSnapshot(t *testing.T) {
	const entry = `{"seq":1,"event":{"event":"first","time":1,"distinct_id":"id","props":{}}}` + "\n"
	for name, prefix := range map[string]string{"first line": "", "after entry": entry} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := strings.TrimSuffix(internal.StatePath(dir, "journal"), ".json") + ".journal"
			if err := os.WriteFile(path, []byte(prefix+`{"seq":`), 0600); err != nil {
				t.Fatal(err)
			}
			// Block snapshot creation while keeping the existing journal writable.
			mode := func(m os.FileMode) {
				t.Helper()
				if err := os.Chmod(dir, m); err != nil {
					t.Fatal(err)
				}
			}
			mode(0500)
			defer mode(0700)
			failed := false
			c := journalClient(t, dir, func(msg string) {
				if msg == "duckpanel: failed to persist state" {
					failed = true
				}
			})
			if !failed {
				t.Fatal("startup snapshot should have failed")
			}
			c.Track("survivor", nil)
			c.stop()
			<-c.done
			mode(0700)
			journalClient(t, dir, func(string) {})
			events := journalState(t, dir).Events
			want := 1
			if prefix != "" {
				want++
			}
			if len(events) != want || events[want-1].Event != "survivor" || (want == 2 && events[0].Event != "first") {
				t.Fatalf("restored %d events, want %d ending in survivor", len(events), want)
			}
		})
	}
}
