package browser

import (
	"math/rand"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestUnapply_MeasureCheckToActWindow is a forced-run measurement, not a pass/fail check
// of the window: a hostile program rewrites a hat's marker in place as fast as it
// can, starting at a random moment within 3 ms, while Unapply runs. It counts how often the rewritten
// marker was removed anyway (the program won the race after the last check) and how
// often the change was seen. It fails only on what must never happen: profile data or a
// folder holding anything but the marker being removed.
func TestUnapply_MeasureCheckToActWindow(t *testing.T) {
	// 300 runs give the figures in the documentation; 40 keeps the suite quick.
	const runs = 40
	var lost, seen, untouched int
	for i := 0; i < runs; i++ {
		e := uaApply(t)
		mp := filepath.Join(e.root, "hat-keep", ProfileMarkerName)
		data := filepath.Join(e.root, "hat-tmp", "data")
		os.WriteFile(data, []byte("user data"), 0o600)
		var stop atomic.Bool
		var wg sync.WaitGroup
		var rewrote atomic.Bool
		wg.Add(1)
		go func(delay time.Duration) {
			defer wg.Done()
			time.Sleep(delay)
			for !stop.Load() {
				if err := os.WriteFile(mp, []byte(`{"user":"file"}`), 0o600); err == nil {
					rewrote.Store(true)
				}
			}
		}(time.Duration(rand.Intn(3000)) * time.Microsecond)
		res := e.unapply(false)
		stop.Store(true)
		wg.Wait()
		if _, err := os.Stat(data); err != nil {
			t.Fatalf("run %d: profile data removed", i)
		}
		_, err := os.Lstat(mp)
		switch {
		case !rewrote.Load():
			untouched++
		case err != nil && !res.Failed():
			lost++ // the rewritten file was removed: the program won the race
		default:
			seen++
		}
	}
	t.Logf("MEASURE runs=%d attacker-never-wrote=%d change-seen-and-kept=%d changed-marker-removed=%d", runs, untouched, seen, lost)
}
