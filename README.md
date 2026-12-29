# blackbird_hats

hats gives each of your browser identities its own Chrome profile folder, its own colour, and a launcher that opens Chrome into one of them. It is a small Go program for macOS, used from Terminal or from a local page in your browser. The full documentation is in [docs/](hats/docs/index.md).

> **Released as source (v0.2.0) on 2026-12-28.** The GitHub release holds the source archive, and the Homebrew recipe in `Formula/` names it. Homebrew has not installed from this repository's address, so that route is marked **Planned.** A step marked **Works today.** was run as written, by a test or a scripted run. There is one exception in this release: a block that names this repository or its release keeps the **Planned.** label even where a scripted run has used it, as does a step that has been run only in part against the real release; the text beside it says what was run.

## The problem

One Chrome profile holds every login, cookie and setting you have. If you use the same browser for work, for personal accounts and for pages you do not trust, a cookie set in one is readable in the others, and clearing one clears all of them. hats keeps each identity in a folder of its own, so that a hat you throw away takes only its own data with it.

## Property proven

Two hats run side by side without sharing a profile folder, and hats deletes only a throwaway hat's own folder, the markers and empty folders `blackbird hats apply` made, and one hat's folder when you run `blackbird hats remove` on it.

What shows this today: unit tests and scripted scenarios that build the program and run it against a stand-in browser (a shell script that records its arguments), scripted runs of this version with real Chrome in disposable macOS virtual machines, and the proof program described below, run once on real Chrome. Each check that ran is paired with a control, the same check against a planted fault or the opposite state, where it must fail. What was run, what was not and the known limits are stated once, in [What has been tested](hats/docs/guide.md#what-has-been-tested); each statement and the check behind it are listed in [hats/docs/CLAIMS.md](hats/docs/CLAIMS.md). What the scripted scenarios show (some run in macOS guests with scripts that are not published; [hats/docs/CLAIMS.md](hats/docs/CLAIMS.md) says how to read their check ids): two hats start with different `--user-data-dir` folders, neither inside the other; a throwaway hat's planted state is gone on its second launch; a durable hat's survives; a profiles root that is the home folder or a non-empty folder hats did not create is refused with its contents intact; a throwaway hat's folder replaced by an unmarked folder is not deleted.

What is not shown, in short (the full list is in [What has been tested](hats/docs/guide.md#what-has-been-tested)):

- VoiceOver and pressing through the accessibility interface (the test checks that press through it do not pass, and version 0.2.0 claims no fix), the upgrade from version 0.1.0, Homebrew from this repository's address (the tests used a local tap), Homebrew installed with its usual installation script by an administrator account (the test guest used Homebrew's installer package, for a standard account), `blackbird hats update` replacing an older version from the real release page, Intel Macs, a Chrome managed by an organisation's policy service, and the page's 15-minute and 12-hour limits waited out in full.
- Site settings in a durable hat. This README makes no claim about them either way.
- The root-only steps beyond what the guide lists. No test runs the `sudo` lines in the documentation, the by-hand removal or the recovery from a lost configuration; they are written from the code. See [hats/docs/policy.md](hats/docs/policy.md).
- The raw evidence files of the scripted runs, and of the proof program's run. The screenshots of the scripted journeys are in this repository (hats/docs/screenshots); the evidence files are not published.

## Quickstart

Prerequisites: the latest macOS release, Chrome (stable channel) and Go 1.26.0 or newer, and, to get the source with `git`, Apple's Xcode Command Line Tools, which hold `git`. The Go version of the test runs is stated in the [guide](hats/docs/guide.md#install-go-with-homebrew). Count on about 415 MB of free disk space for Go and the build (measured on one Mac with Go 1.27.5), plus room for Chrome data, which hats doesn't limit. The Homebrew route needs no Go of your own: it builds with its own pinned Go (downloaded at build time and kept in Homebrew's cache) and installs about 15 MB (the built program measured 14.6 MB). No ready-made program is offered, and none is signed with a developer identity or notarized.

Repository: [github.com/Critical-Zero-Trust/blackbird](https://github.com/Critical-Zero-Trust/blackbird).

A word in angle brackets, such as `<tag>`, stands for a value that you choose or that the program prints; replace it, angle brackets included.

There are four install routes. The [guide](hats/docs/guide.md#quickstart) has each one in full, with the checks in order.

- **Homebrew, planned.** A recipe in the `Formula` folder of this repository that builds hats from source with a pinned Go. It takes three commands (tap, install and setup), because the short form with only the GitHub account name and the program's name did not work in the tests. Homebrew has run the recipe from a local tap, also with the release archive downloaded from GitHub, and not from this repository's address; the guide says what was and was not run.
- **The installer in the GitHub release, works today.** Download the archive from the Releases page of the repository, compare its checksum with the one GitHub shows for the release, unpack it to a folder named `blAckbIrd_hats-<tag>`, and run `./install.sh`. A scripted run did this with the v0.2.0 release on 28 December 2026.
- **`./install.sh` from a copy of the source, works today.** It checks your Mac, builds with your Go, installs into `~/.local/bin`, offers to put that folder on your `PATH`, and runs `blackbird hats setup`.
- **By hand, works today** in the source.

**The source is in this repository.** The routes marked Works today use a copy of it or the archive of the GitHub release; the Homebrew recipe is the other route, and is marked Planned.

**Planned.** Homebrew installs the program; the third command creates your first two hats. Run in tests from a local tap in place of this repository's address; in one run the release archive was downloaded from GitHub.

```text
brew tap Critical-Zero-Trust/blackbird https://github.com/Critical-Zero-Trust/blackbird
brew install Critical-Zero-Trust/blackbird/blackbird
blackbird hats setup
```

The `./install.sh` and by-hand routes start in a copy of the source. To get one, clone the repository and go into its folder; the [guide](hats/docs/guide.md#get-a-copy-of-the-source) says more, including the ZIP file for a Mac without `git`.

**Planned.** A scripted run on 28 December 2026 cloned this repository with `--branch v0.2.0` added to the first line and installed from that copy; the block as written here has not been run.

```text
git clone https://github.com/Critical-Zero-Trust/blackbird.git
cd blackbird
```

**Works today.** From the source folder, with the installer, then your first two hats.

```text
./install.sh
```

**Works today.** Or by hand, from the source folder. Every line of this block was run as written by the scripted quick-start run in a macOS guest ([hats/docs/CLAIMS.md](hats/docs/CLAIMS.md)). The lines give the program's full path, so they work before `$HOME/bin` is on your `PATH`.

```text
CGO_ENABLED=0 GOFIPS140=certified go build -trimpath -o blackbird ./cmd/blackbird
mkdir -p "$HOME/bin" && install -m 0755 blackbird "$HOME/bin/blackbird"
"$HOME/bin/blackbird" hats setup
"$HOME/bin/blackbird" hats launch everyday --url https://example.test/
```

To type `blackbird` without its path, put `$HOME/bin` on your `PATH`; the [guide](hats/docs/guide.md#build-by-hand) shows how. To open the hats page, run `blackbird hats home`; to add or change a hat from Terminal, `blackbird hats add` and `blackbird hats edit`. Each step is explained in [hats/docs/quickstart.md](hats/docs/quickstart.md). To remove what `apply` made, run `blackbird hats uninstall`. A hat folder you have launched holds the browser's files and is kept; to delete one hat's data, close its browser and run `blackbird hats remove` with the hat's name. To back up and restore, see [the guide](hats/docs/guide.md#back-up-and-restore).

## How the proof works

`blackbird hats prove` runs on your machine and checks that the installed state is the declared state, using the same ownership checks that `launch`, `apply` and `uninstall` use. If `prove` exits 0, the install record lists everything that verifies as this installation's, so `uninstall` reaches all of it; a hat folder that holds content is kept, with its marker. The scripted scenario takes a fresh copy of the source, builds `hats` offline, drives it against a stand-in browser inside a temporary home folder, and pairs each check with a control, the same check against a planted fault or the opposite state, where it must fail. `blackbird hats prove` prints its result and writes no evidence file. See [hats/docs/concepts.md](hats/docs/concepts.md) and [hats/docs/reference/behaviour.md](hats/docs/reference/behaviour.md).

The proof program does not replace `prove`. `blackbird hats prove` checks, read-only, that the installed state matches your configuration, and writes no evidence file. The proof program, `hats/proof`, is a separate program: it is not part of `blackbird`, it is not installed, and `install.sh` and the Homebrew recipe do not build it. It makes its own temporary home folder, configuration and four hats (`a`, `b` and `u` durable, `t` throwaway) in a work folder you give it, starts Chrome in them, sets a cookie and a local storage item through small pages that it serves on this Mac's loopback address for the length of one run, and writes evidence for each property below: a `.json` file named for the property and a dated copy of it in a `history` folder. Each property is tested, then tested again with a control that breaks it on purpose, and a property counts as proven only when its control fails. A page that never reports is an error, not a pass. Each evidence file says `proven` or `unproven` for one property, with the checks and controls behind it.

**Works today.** The proof program is built, its tests pass with a stand-in browser, and it has run on real Chrome (version 159) in a clean macOS guest. All four properties were proven and every control failed as expected. The evidence files of that run are not published. Run it from a logged-in session with no Chrome running.

```text
CGO_ENABLED=0 GOFIPS140=certified go build -trimpath -o blackbird ./cmd/blackbird
CGO_ENABLED=0 GOFIPS140=certified go build -trimpath -o proof ./hats/proof
./proof --blackbird ./blackbird --out ./evidence --workdir ./proof-work --version VERSION --runner user
```

Flags: `--blackbird` the program under test; `--browser` the browser program (Chrome stable by default; give the path of another Chrome build to test it); `--out` the folder for the evidence files; `--workdir` a new or empty folder (a folder that holds anything is refused); `--version` the version or commit of the program under test; `--runner` `github-hosted`, `clean-machine` or `user`; `--timeout` how long to wait for each page (60 seconds by default). Exit status 0 means every property is proven. A workflow in the repository is set to run it every night against Chrome's beta channel; it has not run on a schedule yet. See `MAINTENANCE.md`.

| Property id | Claim | Control, a setup that breaks it on purpose |
|---|---|---|
| `hats-share-no-state` | A cookie and a local storage item set in one hat are not seen in another hat, and are seen again in the hat that set them. | The browser was started directly on hat a's folder, standing in for hat b, so both share one folder. |
| `throwaway-leaves-nothing` | A throwaway hat's cookie and local storage item are gone when that hat is launched again. | The browser was started directly on the throwaway hat's folder, so no purge happened between the launches. |
| `durable-keeps-its-data` | A durable hat's cookie and local storage item are still there when that hat is launched again. | The browser was started on an emptied copy of hat a's folder. |
| `hats-delete-only-their-own` | Two hats run side by side without sharing a profile folder, and hats deletes only a throwaway hat's own folder, the markers and empty folders `blackbird hats apply` made, and one hat's folder when you run `blackbird hats remove` on it. | A faulty remove was imitated on real files: the other durable hat's folder was deleted, and the same facts were read again. |

How the fourth property is checked, part by part, on real folders. The work folder holds hats `a` and `b` (durable), `t` (throwaway) and `u` (durable, never launched), and a file of the proof program's own, which hats did not make, beside the hat folders. Hat `u` exists only so that `apply` makes a folder and a marker that `uninstall` can then remove. "Two hats run side by side without sharing a profile folder": the process table of the running Chrome shows a different `--user-data-dir` for each hat, neither inside the other. "hats deletes only a throwaway hat's own folder": after `t` is launched again, the folders of `a` and `b` still hold their data and the foreign file is unchanged. "The markers and empty folders `blackbird hats apply` made": `apply` made the folder and marker of `u`; after `blackbird hats uninstall` they are gone, while `b`'s folder, data and marker, and the foreign file, are still there. "One hat's folder when you run `blackbird hats remove` on it": after `blackbird hats remove a --yes` the folder of `a` is gone, `b` still holds its data (a page reads it back) and the foreign file is unchanged. The control deletes `b`'s folder, as a faulty remove would, reads the same facts again, and the same judge (the part of the proof program that reads the facts and decides whether the property holds) must fail.

## Limits

- hats has had no independent security review and holds no audit or certification. The tests do not show the absence of other flaws.
- hats is not for evasion. It separates profile folders on one Mac. It does not hide your identity, your address or your browser from a site, and it makes no account look unrelated to another.
- hats is not a security product. It keeps one identity's browser data out of another's folder, and it deletes only what it can show it made. It is not a sandbox, it does not stop malware or a program running as you, and a hat is an ordinary Chrome window.
- The hats page is a local web server that can change your configuration and open your hats. It listens only on this Mac, only while the page is in use (an open page tab counts as use; the page stops 15 minutes after its last tab is closed, and after 12 hours at the latest), and contacts nothing. It does not defend against a program running as you or an extension in the hat that shows it; see `SECURITY.md`. Editing the configuration from a command or the page has limits on some volumes and with a program that keeps the file open; see [the guide](hats/docs/guide.md#create-and-change-your-hats).
- A throwaway hat's data stays on disk until that hat is opened again, or until you delete it with `blackbird hats remove`.
- It supports the latest macOS release and Chrome's stable channel only. No other browser, no other operating system. Nothing is signed with a developer identity or notarized.
- There is no `migrate` command, no background clean-up agent, and no command that writes the proxy file. A version 1 configuration is refused with a message that says what to add.
- `init`, `launch`, `plan`, `status`, `apply`, `uninstall`, `remove`, `setup`, `add`, `edit`, `home`, `update` and `start-page` with a value refuse to run as root. `prove`, `doctor` and `version` do not check; only `blackbird hats policy install` and `blackbird hats policy remove` need root.
- A program running as your user can act between a check and the action that follows it, and a marker is a convention that anyone who can write into the folder can forge. The windows that remain, with measured figures, are in [hats/docs/reference/behaviour.md](hats/docs/reference/behaviour.md) and `SECURITY.md`.
- Every hat starts Chrome with Sync turned off (the flag `--disable-sync`). Bookmarks, passwords, history and settings of a Google account do not arrive in a hat through Sync, and what you save in a hat does not leave it that way. That is not a setting today: there is no option to turn Sync back on in a hat.
- The optional machine-wide Chrome policy, if you install it, changes every Chrome profile on the Mac, not only your hats (it signs every profile out and stops Sync, among other settings). Nothing writes it unless you run `blackbird hats policy install`, as root. See [hats/docs/policy.md](hats/docs/policy.md).
- `uninstall` removes only what `apply` recorded. If you run `launch` before `apply`, `uninstall` leaves the folders `launch` made.

## Documentation

| Page | What it holds |
|---|---|
| [hats/docs/guide.md](hats/docs/guide.md) | Everything most readers need on one page: install routes, hats, backup and restore, the policy; also as a web page, [hats/docs/guide.html](hats/docs/guide.html) |
| [hats/docs/index.md](hats/docs/index.md) | What hats is, the two classes, what it does not do, who it is for |
| [hats/docs/quickstart.md](hats/docs/quickstart.md) | The install routes, then init, apply, launch, prove |
| [hats/docs/concepts.md](hats/docs/concepts.md) | The root, hats, markers, the install record, the policy owner line, the guards |
| [hats/docs/reference/commands.md](hats/docs/reference/commands.md) | Command reference, generated from the program |
| [hats/docs/reference/configuration.md](hats/docs/reference/configuration.md) | Configuration reference, generated from the schema |
| [hats/docs/reference/behaviour.md](hats/docs/reference/behaviour.md) | Behaviour in detail, with the residual windows |
| [hats/docs/troubleshooting.md](hats/docs/troubleshooting.md) | Keyed to the messages of `prove`, `doctor` and the refusals |
| [hats/docs/upgrade-and-uninstall.md](hats/docs/upgrade-and-uninstall.md) | Upgrade, back up and restore, version 1 files, uninstall |
| [hats/docs/policy.md](hats/docs/policy.md) | The optional machine-wide policy: opt in, opt out, ownership |
| [hats/docs/examples/](hats/docs/examples/) | Configuration files that the tests load |
| [hats/docs/CLAIMS.md](hats/docs/CLAIMS.md) | Each claim, with the test or file behind it |

The files [SECURITY.md](SECURITY.md), [MAINTENANCE.md](MAINTENANCE.md) and [CHANGELOG.md](CHANGELOG.md) sit beside this one.

## How this repository is laid out

The repository has one Go module at its root. hats is the `hats/` folder, and the `blackbird` program that carries it is `cmd/blackbird`; `blackbird hats <command>` runs a command of hats. `install.sh` builds and installs the program, and `Formula/` holds the Homebrew recipe.
