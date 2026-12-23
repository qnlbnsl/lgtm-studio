package diagnostics

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unsafe"
)

// This is opt-in because its acceptance boundary requires thirty real minutes.
// It uses only disposable files and synthetic requests, at the real HTTP handler.
func TestThirtyMinuteCollectorChurn(t *testing.T) {
	t.Parallel()
	collectorChurn(t, false)
}
func TestThirtyMinuteManySendersChurn(t *testing.T) {
	t.Parallel()
	collectorChurn(t, true)
}
func collectorChurn(t *testing.T, many bool) {
	if os.Getenv("LGTM_DEBUG_SOAK") != "1" {
		t.Skip("set LGTM_DEBUG_SOAK=1 for the thirty-minute acceptance run")
	}
	c := collector(t)
	if many {
		c.Close()
		credentials := map[string]string{}
		for i := range 16 {
			credentials[fmt.Sprintf("sender%d", i)] = fmt.Sprintf("token%d", i)
		}
		var err error
		c, err = NewCollector(filepath.Join(t.TempDir(), "many"), credentials, DefaultLimits())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(c.Close)
	}
	start := time.Now()
	var high CollectorStats
	var heapHigh, rssHigh uint64
	samples := 0
	stopped, sampled := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(sampled)
		timer := time.NewTicker(time.Second)
		defer timer.Stop()
		for {
			select {
			case <-stopped:
				return
			case <-timer.C:
				samples++
				s := c.Stats()
				high.Processes = max(high.Processes, s.Processes)
				high.Sessions = max(high.Sessions, s.Sessions)
				high.DiskBytes = max(high.DiskBytes, s.DiskBytes)
				high.MaxRanges = max(high.MaxRanges, s.MaxRanges)
				high.DuplicateBytes = max(high.DuplicateBytes, s.DuplicateBytes)
				runtime.GC()
				var m runtime.MemStats
				runtime.ReadMemStats(&m)
				heapHigh = max(heapHigh, m.HeapAlloc)
				if b, e := os.ReadFile("/proc/self/status"); e == nil {
					for _, line := range strings.Split(string(b), "\n") {
						if strings.HasPrefix(line, "VmRSS:") {
							v, _ := strconv.ParseUint(strings.Fields(line)[1], 10, 64)
							rssHigh = max(rssHigh, v*1024)
						}
					}
				}
				processLimit := 256
				if many {
					processLimit = 4096
				}
				if s.Processes > processLimit || s.MaxRanges > 32 || s.DuplicateBytes > 4<<20 || heapHigh > 64<<20 || rssHigh > 160<<20 {
					t.Errorf("limits: %+v heap=%d rss=%d", s, heapHigh, rssHigh)
					return
				}
			}
		}
	}()
	var stopOnce sync.Once
	stopSampler := func() { stopOnce.Do(func() { close(stopped); <-sampled }) }
	defer stopSampler()
	for i := 0; i < 100000; i++ {
		deadline := start.Add(time.Duration(i) * 1800 * time.Second / 100000)
		if delay := time.Until(deadline); delay > 0 {
			time.Sleep(delay)
		}
		var batch bytes.Buffer
		r := record(1, "synthetic churn")
		r.ProcessInstance = fmt.Sprintf("%032x", i)
		token := "test-token"
		if many {
			token = fmt.Sprintf("token%d", i%16)
			r.SessionId = fmt.Sprintf("%032x", i%64)
		}
		for j := range 40 {
			r.Sequence = uint64(j*2 + 1)
			batch.Write(wire(t, r))
		}
		if w := post(c, batch.Bytes(), token); w.Code != 200 {
			t.Fatalf("process %d: %d %s", i, w.Code, w.Body.String())
		}

	}
	if delay := time.Until(start.Add(30 * time.Minute)); delay > 0 {
		time.Sleep(delay)
	}
	stopSampler()
	t.Logf("100000 processes, 40 disjoint ranges each, duration=%s; one-second samples=%d high=%+v heap=%d resident=%d", time.Since(start), samples, high, heapHigh, rssHigh)
}

// These conservative allowances include growth slack for the bounded indexes.
// Runtime allocator arenas and stacks are measured separately by the soak.
func TestCollectorAllocationInventory(t *testing.T) {
	t.Parallel()
	c := collector(t)
	duplicate := unsafe.Sizeof(c.entries) + MaxProcesses*256
	indexes := uintptr(2 << 20) // Sender, session, and at most 4,224 file entries.
	requests := uintptr(8 * 512 << 10)
	connections := uintptr(16 * 256 << 10) // Bounded HTTP and TLS buffering.
	maintenance := uintptr(2 << 20)        // Rotation and startup walk slices.
	total := duplicate + indexes + requests + connections + maintenance
	if duplicate > 4<<20 || total > 32<<20 {
		t.Fatalf("allocation inventory: duplicate=%d total=%d", duplicate, total)
	}
	t.Logf("conservative application allocation inventory: %d bytes", total)
}
