# Changelog

Format: one entry per release, newest first. Breaking changes, when a release has any, come first in its entry.
Versions follow semantic versioning. During 0.x a minor version may break the interface and then carries a migration
note. From 1.0 a breaking change to the configuration schema or the command line is a major version.

0.1.0 is the first release, so it has no breaking, changed or fixed entries: it lists what the release contains.

## [0.1.0] - 2026-12-24

### Added
- The program is `blackbird`, and hats is its first word: `blackbird hats <command>` (the word in angle brackets is a hats command). `blackbird version` prints the
  program's version, `blackbird hats version` the hats code's. Build with `CGO_ENABLED=0 GOFIPS140=certified go build -trimpath -o blackbird ./cmd/blackbird`. The
  root-owned copy for the policy steps is `/usr/local/libexec/blackbird/blackbird`.
- `init`, `plan`, `status`, `launch`, `apply`, `uninstall`, `prove`, `doctor`, `policy install`, `policy remove`
  and `version`.
- `setup [--start-page hats|browser] [--yes]`: first-time setup. On a Mac with no configuration it writes the starter
  file, applies it, asks where durable hats start and proves the result; with a configuration of yours it changes
  nothing and runs the checks.
- `add NAME --class durable|throwaway` and `edit NAME`: change the configuration from Terminal, keeping every byte of
  the file except the changed lines, with a lock, a revision check and a `config.yaml.previous` copy. A name and a
  class cannot be changed by `edit`.
- `home [HAT]`: starts the hats page (a local web server that listens only on this Mac, only while the page is in
  use, and stops 15 minutes after its last page tab is closed, after 12 hours at the latest, or after 2 minutes if the browser never opened it; an open tab counts as use) and opens it in a durable hat. It has a landing view with one button
  per hat and a Configuration view to add a hat, change a label or color, choose the default hat and choose the start page.
- `start-page [hats|browser]`: shows or sets where durable hats start.
- `remove HAT [--yes] [--dry-run]`: deletes the profile data of one durable hat (its folder and marker) after
  checking it again; refuses as root, for a throwaway hat, while the browser runs and for a folder it does not own.
  The configuration is not edited; the next launch of the hat starts empty.
- `install.sh` at the top of the source folder, and the Homebrew recipe in `Formula/`. The recipe's address and
  checksum lines belong to the release archive, which leaves `Formula/` out. The installer warns when another program
  called `blackbird` comes first on the `PATH`, records on the marked start-up line (`nl=`) that it ended a last line
  that had no newline, and `--uninstall` takes that newline away again when nothing else was added after the line; in any doubt it stays. The installer was run in one macOS guest, from a local copy of the source.
- `hats/docs/guide.md` and `hats/docs/guide.html`: the documentation on one page, with screenshots.
- Two hat classes: `durable` and `throwaway`.
- Ownership markers that carry an installation id; configuration schema version 2.
- An install record written by `apply` and read by `uninstall`.
- An optional `proxy:` section in the configuration, checked by `prove`; no command writes the file.
- `launch`, `plan` and `status` refuse to run as root, as `apply`, `uninstall` and `remove` do. A configuration path
  that is not a regular file is refused. A throwaway profile left under a temporary name by an interrupted deletion is
  finished by a later throwaway launch, if it still verifies as this installation's. `prove` reports a folder named like
  a hat folder except for Unicode case folding as a finding.
- `apply`, `uninstall` and `remove` take an exclusive lock on the configuration's folder while they change the install
  record and the folders and markers it describes, so commands started at the same moment run one after the other and
  no record entry is lost. The lock goes with a killed command. A command that cannot get it within 30 seconds stops and
  says another command is changing the install record.
- A folder whose marker file another command is creating at that moment is judged again, for up to about half a second,
  instead of being refused. A marker that stays empty, and a folder that holds anything without a marker, are refused as before.
- The hats page counts 10 seconds from the moment a change or a launch request arrives. A change that has not been
  written by then is answered "busy" and is not saved; a launch whose client has gone, or whose turn did not come in
  time, is not started. An added hat that was written, but whose folder could not be made in time, is saved, and the page
  says to run `blackbird hats apply`. A label has at most 64 characters, a limit stated once and taken by the page from the
  program. The page says which hat is opening when another is still opening.
- `remove NAME` with no terminal and no `--yes` says that a terminal or `--yes` is needed; the null device is not a terminal.
- Not built: `update`. The Homebrew route was run in tests from a local recipe and a local archive, not from the repository's address, and is marked Planned in the documentation.

### Evidence

- The proof program (`hats/proof`) ran on real Chrome, version 159, in a clean macOS guest: all four properties were proven and every control failed as expected. The evidence files are not published.
- The test suite of this repository ran in a macOS guest that has no Chrome, from a copy that holds only this repository's files.
- There is no earlier release, so there is no upgrade test from one.
