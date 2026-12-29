# Changelog

Format: one entry per release, newest first. Breaking changes, when a release has any, come first in its entry.
Versions follow semantic versioning. During 0.x a minor version may break the interface and then carries a migration
note. From 1.0 a breaking change to the configuration schema or the command line is a major version.

0.1.0 is the first release, so it has no breaking, changed or fixed entries: it lists what the release contains.

## [0.2.0] - 2026-12-28

### Added
- The hats page says which hat it was started for: a line "Started for:" with that hat's label, name and colour, above
  the buttons of both views. `blackbird hats home` sets it when it starts the page, and nothing the page sends can
  change it. The page's one-time ticket is bound to that hat: presented for another hat, it is refused.
- `blackbird hats update` updates a program that `./install.sh` installed, from the latest release on GitHub. It runs
  the update script that `./install.sh` now puts next to the program (`blackbird-update.sh`); the script contacts
  GitHub, the program does not. It refuses a release that GitHub does not mark immutable and an archive whose SHA-256
  does not match GitHub's digest, runs the release's own `./install.sh`, keeps the old program as `blackbird.previous`,
  and runs `blackbird hats prove`, putting the old program back if prove fails. It was run in tests against a stand-in
  release page before the release, not against the real one. A Homebrew install is told to use `brew upgrade`. It refuses to run as root.
- `./install.sh` writes an install marker next to the program, `blackbird.install-route`, holding the route and the
  SHA-256 of the program it installed, and installs the update script. `--uninstall` removes both. A program installed
  by 0.1.0 has neither and is updated by hand once.

### Known limits
- Pressing through macOS accessibility: the test checks that press "Open" that way do not pass. This version does
  not claim a fix. VoiceOver was not tried.
- The upgrade from 0.1.0 is not tested in this release.

### Changed
- A launch flag that has the same name (the text before any `=`) as one before it is still not passed, and which one
  counts is unchanged: the first one, the general `browser.launch_flags` before a hat's own. `plan`, `prove` and
  `launch` now print a warning for each dropped flag, naming it and the list it was in. A file that repeats a flag is
  not refused.
- `init` refuses to run as root, as the other commands that write in your home do.
- `launch` looks for the browser before it empties a throwaway hat. With no browser found it stops, and the hat's
  folder is left as it was.
- `remove` works on a throwaway hat. It deletes the data the hat's last session left (which otherwise stays on disk
  until the hat is opened again), with the checks a durable hat gets: this installation's marker, no running browser,
  the typed name or `--yes`, and `--dry-run`. A throwaway folder that holds only its marker is reported as nothing to
  remove. Before, `remove` refused a throwaway hat and said there was nothing to remove while its data was on disk.

### Fixed
- `remove` refused a hat whose folder held a lock file left by a browser that crashed, even when the process the lock
  names was gone. It now judges the lock as `launch` does: a lock refuses when it names a running process or cannot be
  read, and also, for `remove`, when it names another computer. A running browser that the process table shows using
  the folder still refuses.
- Two commands started together on a Mac with no profiles root (two `launch`, or a `launch` and an `apply`): the one
  that found the root and its marker already made by the other refused with "file exists". It now checks that marker
  like any other and goes on. When a `launch` wrote the marker into the folder an `apply` had just made, the apply
  now goes on too and exits 0: it keeps that folder and leaves it out of the install record, as if the launch had
  made it. As after a `launch` run before `apply`, `prove` then fails the `install-record` check naming the root's
  marker, and `uninstall` leaves the root; a second `apply` gave the same result before this change.
- Two `launch` runs started together on a Mac with no profiles root: rarely, one refused with `managed root ... is a
  dangling symbolic link` although no link existed; the other launch had just made the folder. The root check now
  judges what it finds at the name as if it had been there from the start, and reports a dangling link only for a
  symbolic link that still leads nowhere. A dangling link, a link to a protected folder, a protected folder or a
  nested root is refused as before. A symbolic link to an ordinary folder that appears at that moment is now accepted,
  as the same link there from the start always was (before, it was refused as a dangling link). Something that keeps
  appearing and vanishing at the root while it is checked is refused with `kept changing while it was checked`, and
  nothing is made or recorded.
- Documentation: the README, the quickstart and the guide now show how to get a copy of the source (clone
  the repository with `git`, then `cd` into its folder), marked Planned because no run has used that block as
  written, and say that `git` comes with the Xcode Command Line Tools.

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
