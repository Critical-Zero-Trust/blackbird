package hatshome

import (
	"os"
	"regexp"
	"strconv"
	"testing"
)

// A hat's name is 1 to 32 characters everywhere the program and the pages say so, so the page's Name
// field stops at 32 and does not let someone type a name that the program then refuses.
func TestNameFieldStopsAtTheProgramsLimit(t *testing.T) {
	b, err := os.ReadFile("web/index.html")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`<input id="add-name"[^>]*\smaxlength="(\d+)"`).FindSubmatch(b)
	if m == nil {
		t.Fatal("the Name field has no maxlength")
	}
	n, _ := strconv.Atoi(string(m[1]))
	if n != 32 {
		t.Errorf("the Name field has maxlength %d; a hat's name is at most 32 characters", n)
	}
}

// The control: the check reads the number, so a field with another number is reported.
func TestNameFieldControl(t *testing.T) {
	bad := []byte(`<input id="add-name" name="name" type="text" maxlength="64" required>`)
	m := regexp.MustCompile(`<input id="add-name"[^>]*\smaxlength="(\d+)"`).FindSubmatch(bad)
	if m == nil || string(m[1]) != "64" {
		t.Fatalf("the pattern does not read the planted field: %v", m)
	}
}
