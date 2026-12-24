package browser

import (
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
)

// RemoveFileIfSame, one non-clobbering actor: the hook swaps a foreign file into the
// tombstone (so the comparison fails and putBack runs), and a goroutine creates a NEW
// file at the original name with O_EXCL (never replaces anything) after a varying
// delay. If the new file is created between putBack's Lstat and its Rename, the
// Rename replaces it. Any loss of a NEWCOMER file is caused by putBack.
func TestIdentityDeletion_PutBackReplacesNewcomer(t *testing.T) {
	base := resolvedTemp(t)
	losses, created := 0, 0
	for i := 0; i < 20000; i++ {
		d := filepath.Join(base, "d")
		os.RemoveAll(d)
		auxWrite(t, filepath.Join(d, "m"), "checked")
		root := mustRoot(t, d)
		want, _ := root.Lstat("m")
		delay := i % 400
		var wg sync.WaitGroup
		var made atomic.Bool
		FileRemoveAfterRename = func(tomb string) {
			tp := filepath.Join(d, tomb)
			os.Rename(tp, filepath.Join(d, "checked-aside"))
			os.WriteFile(tp, []byte("refused"), 0o600)
			wg.Add(1)
			go func() {
				defer wg.Done()
				for s := 0; s < delay; s++ {
				}
				for k := 0; k < 200; k++ {
					f, err := os.OpenFile(filepath.Join(d, "m"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
					if err == nil {
						f.Write([]byte("NEWCOMER"))
						f.Close()
						made.Store(true)
						return
					}
				}
			}()
		}
		RemoveFileIfSame(root, "m", want)
		FileRemoveAfterRename = nil
		wg.Wait()
		root.Close()
		if made.Load() {
			created++
			found := false
			es, _ := os.ReadDir(d)
			for _, e := range es {
				if b, _ := os.ReadFile(filepath.Join(d, e.Name())); string(b) == "NEWCOMER" {
					found = true
				}
			}
			if !found {
				losses++
				if losses == 1 {
					es, _ := os.ReadDir(d)
					for _, e := range es {
						b, _ := os.ReadFile(filepath.Join(d, e.Name()))
						t.Logf("  after loss: %s = %q", e.Name(), b)
					}
				}
			}
		}
	}
	t.Logf("putBack: newcomer files created=%d destroyed=%d", created, losses)
	if losses > 0 {
		t.Errorf("putBack replaced a file that appeared at the original name in %d runs (doc: 'Nothing at the original name is ever removed')", losses)
	}
}
