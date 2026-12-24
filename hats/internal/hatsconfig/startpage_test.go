package hatsconfig

import (
	"strings"
	"testing"
)

func TestStartPageAbsentMeansBrowser(t *testing.T) {
	f := valid()
	if f.StartPage != "" || f.EffectiveStartPage() != StartPageBrowser {
		t.Fatalf("absent start_page: %q / %q", f.StartPage, f.EffectiveStartPage())
	}
	if err := f.Validate(home); err != nil {
		t.Fatal(err)
	}
}

func TestStartPageValues(t *testing.T) {
	for _, v := range []string{"browser", "hats"} {
		f, err := Parse([]byte(strings.Replace(Starter(testID), "default_hat: everyday\n", "default_hat: everyday\nstart_page: "+v+"\n", 1)))
		if err != nil {
			t.Fatal(err)
		}
		if f.StartPage != v || f.EffectiveStartPage() != v {
			t.Fatalf("start_page %q read as %q", v, f.StartPage)
		}
		if err := f.Validate(home); err != nil {
			t.Fatalf("%s: %v", v, err)
		}
	}
}

func TestStartPageRefusesOtherValues(t *testing.T) {
	for _, v := range []string{"Hats", "home", "https://example.test/", `""`, `"browser "`} {
		text := strings.Replace(Starter(testID), "default_hat: everyday\n", "default_hat: everyday\nstart_page: "+v+"\n", 1)
		f, err := Parse([]byte(text))
		if err != nil {
			t.Fatalf("%q: %v", v, err)
		}
		err = f.Validate(home)
		if v == `""` {
			// an explicit empty value is the same as absent
			if err != nil {
				t.Fatalf("empty start_page should be accepted as absent: %v", err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), "start_page") {
			t.Fatalf("start_page %q should be refused, got %v", v, err)
		}
	}
}
