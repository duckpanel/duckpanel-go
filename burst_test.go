//go:build burst

package duckpanel

import (
	"net/http/httptest"
	"testing"

	"github.com/duckpanel/duckpanel-go/internal"
)

// Run with scripts/benchmark-burst.sh to instrument State.Save.
func BenchmarkTrackBurst(b *testing.B) {
	server := httptest.NewServer(nil)
	server.Close()
	b.ResetTimer()
	b.StopTimer()
	var writes uint64
	for i := 0; i < b.N; i++ {
		c := New("burst", WithEndpoint(server.URL), WithStorageDirectory(b.TempDir()), WithFlushAt(500))
		before := internal.BurstWrites.Load()
		b.StartTimer()
		for j := 0; j < 5000; j++ {
			c.Track("burst", nil)
		}
		b.StopTimer()
		writes += internal.BurstWrites.Load() - before
		c.stop()
		<-c.done
	}
	b.ReportMetric(float64(writes)/float64(b.N), "full-writes/op")
}
