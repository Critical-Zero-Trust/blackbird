package hatsedit

import (
	"strings"
	"testing"
)

// fixtures returns the corpus of configuration texts every operation is run over.
func fixtures(t *testing.T) map[string]string {
	t.Helper()
	base := map[string]string{"starter": starter()}
	for k, v := range exampleFiles(t) {
		base[k] = v
	}
	base["comments-between-and-after"] = `# top
schema_version: 2
installation_id: ` + testID + `
profiles_root: ~/Library/Application Support/blackbird/hats/profiles
default_hat: work
hats:
  # the first hat
  - name: work
    class: durable
    display_name: Work   # shown in the chip
    theme_color: "#1E6E3C"  # green

  # between hats

  - name: play
    class: throwaway
    # trailing comment of play
    display_name: Play
    theme_color: '40,90,200'
  # after the last hat, indented
# before browser
browser:
  binary_path: ""
  launch_flags: []
# the very end
`
	base["hats-not-last"] = `schema_version: 2
installation_id: ` + testID + `
browser:
  binary_path: ""
profiles_root: ~/Library/Application Support/blackbird/hats/profiles
hats:
  - name: work
    class: durable
    display_name: Work
default_hat: work
proxy:
  default: direct
`
	base["hats-first-and-last-flags"] = `hats:
  - name: work
    class: durable
    launch_flags:
      - --disable-features=Translate
      - --lang=en
schema_version: 2
installation_id: ` + testID + `
profiles_root: ~/Library/Application Support/blackbird/hats/profiles
default_hat: work
`
	base["sequence-not-indented"] = `schema_version: 2
installation_id: ` + testID + `
profiles_root: ~/Library/Application Support/blackbird/hats/profiles
default_hat: work
hats:
- name: work
  class: durable
  display_name: Work
- name: play
  class: throwaway
browser:
  binary_path: ""
`
	base["sequence-wide-dash"] = `schema_version: 2
installation_id: ` + testID + `
profiles_root: ~/Library/Application Support/blackbird/hats/profiles
default_hat: work
hats:
    -   name: work
        class: durable
        theme_color: "#112233"
    -   name: play
        class: throwaway
`
	base["missing-label-and-colour"] = `schema_version: 2
installation_id: ` + testID + `
profiles_root: ~/Library/Application Support/blackbird/hats/profiles
default_hat: a
hats:
  - name: a
    class: durable
  - name: b
    class: durable
    theme_color: red-ish-not-checked-here-so-use-valid
`
	base["missing-label-and-colour"] = strings.Replace(base["missing-label-and-colour"], "red-ish-not-checked-here-so-use-valid", "#abcdef", 1)
	base["quoted-values"] = `schema_version: 2
installation_id: ` + testID + `
profiles_root: "~/Library/Application Support/blackbird/hats/profiles"
default_hat: "work"
hats:
  - name: "work"
    class: "durable"
    display_name: 'It''s work'  # single quoted
    theme_color: '#1E6E3C'
  - name: play
    class: throwaway
    display_name: "Play \"time\""
    theme_color: "200,40,40"
`
	base["empty-values"] = `schema_version: 2
installation_id: ` + testID + `
profiles_root: ~/Library/Application Support/blackbird/hats/profiles
default_hat: work
hats:
  - name: work
    class: durable
    display_name:   # nothing yet
    theme_color:
  - name: play
    class: throwaway
    display_name: ~
    theme_color: null
`
	base["document-markers"] = `---
schema_version: 2
installation_id: ` + testID + `
profiles_root: ~/Library/Application Support/blackbird/hats/profiles
default_hat: work
hats:
  - name: work
    class: durable
...
`
	out := map[string]string{}
	for k, v := range base {
		for vk, vv := range variants(k, v) {
			out[vk] = vv
		}
	}
	return out
}
