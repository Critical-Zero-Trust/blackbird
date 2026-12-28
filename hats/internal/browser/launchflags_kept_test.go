package browser

import (
	"reflect"
	"testing"
)

// LaunchFlagsKept is what BuildLaunchArgs passes, and it says what it dropped.
func TestLaunchFlagsKeptNamesDropped(t *testing.T) {
	cfg := Config{LaunchFlags: []string{"--a=1", "--a=2", "--disable-sync"}}
	h := Hat{Name: "h", LaunchFlags: []string{"--a=3", "--b", "--b=2"}}
	kept, dropped := LaunchFlagsKept(cfg, h)
	if want := []string{"--a=1", "--b"}; !reflect.DeepEqual(kept, want) {
		t.Errorf("kept %v, want %v", kept, want)
	}
	want := []DroppedFlag{
		{Flag: "--a=2", Hat: "", KeptFrom: ""},
		{Flag: "--disable-sync", Hat: "", KeptFrom: FixedFlag},
		{Flag: "--a=3", Hat: "h", KeptFrom: ""},
		{Flag: "--b=2", Hat: "h", KeptFrom: "h"},
	}
	if !reflect.DeepEqual(dropped, want) {
		t.Errorf("dropped %+v, want %+v", dropped, want)
	}
	args := BuildLaunchArgs(cfg, h, "/p", "")
	if want := []string{"--user-data-dir=/p", "--no-first-run", "--disable-sync", "--a=1", "--b"}; !reflect.DeepEqual(args, want) {
		t.Errorf("BuildLaunchArgs %v, want %v", args, want)
	}
	// Control: every name once drops nothing.
	if _, d := LaunchFlagsKept(Config{LaunchFlags: []string{"--a=1"}}, Hat{Name: "h", LaunchFlags: []string{"--b"}}); len(d) != 0 {
		t.Errorf("nothing repeated, dropped %+v", d)
	}
}
