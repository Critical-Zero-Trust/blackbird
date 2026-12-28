package hatsconfig

import (
	"strings"
	"testing"
)

// The starter's comment on the durable class must not say hats never empties a
// durable folder: `blackbird hats remove` deletes one. It names remove instead.
// Control: the old sentence is caught by the same check.
func TestStarterDurableLineNamesRemove(t *testing.T) {
	const old = "hats never empties the profile folder"
	s := Starter(testID)
	if strings.Contains(s, old) {
		t.Errorf("starter still says %q", old)
	}
	for _, want := range []string{"durable   = the profile is kept between launches", `"blackbird hats remove" deletes it`} {
		if !strings.Contains(s, want) {
			t.Errorf("starter lacks %q", want)
		}
	}
	if bad := "#   class         durable   = " + old; !strings.Contains(bad, old) {
		t.Fatal("control: the check cannot see the old sentence")
	}
}
