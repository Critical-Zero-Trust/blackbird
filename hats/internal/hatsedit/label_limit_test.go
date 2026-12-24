package hatsedit

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Critical-Zero-Trust/blackbird/hats/internal/hatshome"
)

// The editor's limit is the page's limit: a label the page accepts is a label the
// editor accepts, and one more character is refused by both.
func TestLabelLimitIsThePagesLimit(t *testing.T) {
	if MaxLabelRunes != hatshome.MaxLabelRunes {
		t.Fatalf("editor %d, page %d", MaxLabelRunes, hatshome.MaxLabelRunes)
	}
	if err := CheckLabel(strings.Repeat("a", hatshome.MaxLabelRunes)); err != nil {
		t.Errorf("a label at the limit was refused: %v", err)
	}
	if err := CheckLabel(strings.Repeat("a", hatshome.MaxLabelRunes+1)); err == nil {
		t.Error("a label over the limit was accepted")
	}
}

// An editor that waited while the folder was moved away and made again does not
// end up holding the lock of the old folder as if it were the configuration's.
func TestLockDirFollowsAFolderThatWasReplacedWhileWaiting(t *testing.T) {
	base := t.TempDir()
	dir := base + "/cfg"
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	un, err := lockDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	got := make(chan func(), 1)
	go func() { u, _ := lockDirUntil(dir, time.Now().Add(5*time.Second)); got <- u }()
	time.Sleep(200 * time.Millisecond)
	os.Rename(dir, dir+".old")
	os.Mkdir(dir, 0o700)
	un()
	u1 := <-got
	if u2, err := lockDirUntil(dir, time.Now().Add(300*time.Millisecond)); err == nil {
		t.Error("two editors hold the lock of one configuration folder")
		u2()
	}
	u1()
}
