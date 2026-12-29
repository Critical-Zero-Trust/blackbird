# blackbird_hats quickstart

> **Released as source (v0.2.0) on 2026-12-28.** The GitHub release holds the source archive, and the Homebrew recipe in `Formula/` names it. Homebrew has not installed from this repository's address, so that route is marked **Planned.** The `blackbird` command works when you build it from the source, or run `./install.sh` from a copy of it or from the release archive, and a block marked **Works today.** runs there. A block marked **Planned.** has not been run as written. There is one exception in this release: a block that names this repository or its release keeps the **Planned.** label even where a scripted run has used it, as does a step that has been run only in part against the real release; the text beside it says what was run. The [guide](guide.md) has the full install story, the checksum check and the web page version.

This page builds hats from source, makes a first configuration, creates the hats, proves the result and opens Chrome in one of them. Each `blackbird hats` command below that is marked Works today is run by the test suite, in a temporary home folder with a stand-in browser. The `install` line is not run by the test suite. The steps were also run in real Chrome on clean macOS guests by scripted journeys; what those runs covered and what they did not is stated once, in [What has been tested](guide.md#what-has-been-tested). The screenshots below come from scripted journeys in real Chrome that ran `blackbird hats` from an earlier build, on 23 December 2026; the checks named in the text are checks of those journeys. Homebrew was run in tests from a local tap, not from this repository's address.

A word in angle brackets, such as `<tag>` or `<path>`, stands for a value that you choose or that the program prints. Replace it, angle brackets included.

## Prerequisites

- The latest macOS release and Chrome, stable channel.
- Go 1.26.0 or newer, to build from source (the Homebrew route builds with its own Go). The Go version of the test runs is stated in the [guide](guide.md#install-go-with-homebrew). No ready-made program is offered for download, and none is signed with a developer identity or notarized.
- `git`, to get the source; it comes with Apple's Xcode Command Line Tools. See [Get a copy of the source](#get-a-copy-of-the-source).
- About 415 MB of free disk space for Go and the build (measured on one Mac with Go 1.27.5), plus room for Chrome data.
- Nothing here needs administrator rights.

## Choose how to install

| Route | Status |
|---|---|
| Homebrew: `brew tap` with the repository's address, then `brew install Critical-Zero-Trust/blackbird/blackbird`, then `blackbird hats setup`. A recipe that builds from source with a pinned Go. Run from a local tap, also with the release archive downloaded from GitHub; not from this repository's address. | Planned |
| The installer in the GitHub release: download, compare the checksum, unpack, run `./install.sh`. | Works today |
| `./install.sh` from a copy of the source: it builds, installs into `~/.local/bin`, offers to set your `PATH` and runs `blackbird hats setup`. | Works today |
| By hand from the source, below. | Works today |

**The source is in this repository.** The routes marked Works today use a copy of it or the archive of the GitHub release; the Homebrew recipe is the other route, and is marked Planned.

The guide explains each route and the checks in order: [Quickstart in the guide](guide.md#quickstart).

## Get a copy of the source

The `./install.sh` and by-hand routes start in a copy of the source. Clone the repository and go into its folder; the steps below run there. The [guide](guide.md#get-a-copy-of-the-source) says more, including the ZIP file for a Mac without `git`.

**Planned.** A scripted run on 28 December 2026 cloned this repository with `--branch v0.2.0` added to the first line and installed from that copy; the block as written here has not been run.

```text
git clone https://github.com/Critical-Zero-Trust/blackbird.git
cd blackbird
```

## Build and install by hand

**Works today.** In the project's source tree:

```text
CGO_ENABLED=0 GOFIPS140=certified go build -trimpath -o blackbird ./cmd/blackbird
mkdir -p "$HOME/bin" && install -m 0755 blackbird "$HOME/bin/blackbird"
"$HOME/bin/blackbird" version
```

`install` replaces a file already at `$HOME/bin/blackbird` without asking. Put `$HOME/bin` on your `PATH`, or type the full path in the commands below.

`CGO_ENABLED=0` builds a program with no C code. `GOFIPS140=certified` selects the Go Cryptographic Module version that has a CMVP validation certificate, according to the Go documentation. The Go documentation also says that using a validated module may not, on its own, satisfy all relevant regulatory requirements. hats does not depend on it, and no compliance claim is made for hats.

## Your first hat

**Works today.** `blackbird hats setup` creates the first two hats for you, applies them, asks where durable hats should start (on the hats page or on Chrome's own new tab) and proves the result. On a Mac that already has a configuration of yours it changes nothing and only runs the checks. The steps below do by hand what it does (`init`, `apply`, `prove`), and add `plan`, which `setup` does not run, and `launch`, which `setup` never runs.

**Works today.** Run it in Terminal.

```text
blackbird hats setup
```

**Works today.** Or run the steps yourself, in Terminal.

```text
blackbird hats init
blackbird hats plan
blackbird hats apply
blackbird hats prove
blackbird hats launch everyday --url https://example.test/
```

1. `blackbird hats init` writes a commented starter configuration with two hats: `everyday` (durable) and `scratch` (throwaway). It never overwrites a file. The file is `blackbird/hats/config.yaml` under the user's configuration directory, which on macOS is `Library/Application Support/blackbird/hats/config.yaml` under your home folder. `--config PATH` on any command names another file. The starter is shown in [Configuration reference](reference/configuration.md) and as [examples/starter.yaml](examples/starter.yaml).
2. Open the file and read it. The installation id was generated for you; keep it. Change hat names, classes, `display_name` and `theme_color` as you like. Set `browser.binary_path` if Chrome is not in a standard location; leave it empty to search the standard places.
3. `blackbird hats plan` shows each hat, its folder, and what `launch` would do. It changes nothing.
4. `blackbird hats apply` creates the profiles root with its ownership marker, one folder per hat with that hat's marker, and an install record beside the configuration. It refuses to run as root. `blackbird hats apply --dry-run` prints what it would create and writes nothing.
5. `blackbird hats prove` checks, read-only, that what is installed matches the configuration. It prints one line per check and exits 0 only if every check passes. On a Mac that already has a machine-wide Chrome policy file written by another tool, `prove` fails the policy line even after a correct `apply`, while `doctor` does not; see [Troubleshooting](troubleshooting.md).
6. `blackbird hats launch everyday` opens Chrome in that hat. With no hat named, `launch` opens `default_hat`. `--url` takes an `http` or `https` address.

![The launch command typed in a terminal](screenshots/j1-01-launch-command.png)

![The durable hat's window, open in front](screenshots/j1-02-durable-window.png)

The window is Chrome on the local test page, with the durable hat's blue theme. The red "1" on the System Settings icon in the Dock is a macOS update badge; hats does not cause it.

A hat name that is not configured stops with an error and opens no window:

![A launch with a hat name that is not configured: the error, and no new window](screenshots/j1-03-wrong-hat-error.png)

Run `launch` as your own user, without `sudo`. It refuses to run as root, and then creates nothing and opens nothing.

## See that the hats are separate

Launch the second hat and open the same page. The two hats use different profile folders, so the second hat starts without the first hat's sign-in and bookmarks. The tests show that the two folders differ, and the second hat's page reads signed out and lists no bookmark, shown in scripted journeys in real Chrome on a clean macOS guest (checks `j3-second-hat-not-signed-in`, `j3-second-hat-no-bookmark`; see [What has been tested](guide.md#what-has-been-tested)).

**Works today.** Run it in Terminal.

```text
blackbird hats launch scratch --url https://example.test/
```

![The second hat's window on the same page, with its own theme color: not signed in](screenshots/j3-01-second-hat-window.png)

For comparison, the durable hat on the same page after signing in, and just after a bookmark was added (the star is filled):

![The durable hat's page after signing in](screenshots/j2-01-signed-in-page.png)

![The durable hat just after a bookmark was added](screenshots/j2-02-bookmark-added.png)

A throwaway hat's folder is emptied at its next launch. If Chrome is still running in that hat, `launch` joins the open session and empties nothing, so quit Chrome first. It is also not emptied when hats cannot rule out a running browser (for example when the list of running programs cannot be read); `launch` then says so on stderr, with the reason. Quit Chrome and launch `scratch` again. The tests show that a planted file in the folder is gone; the page starts fresh, shown in scripted journeys in real Chrome on a clean macOS guest (check `j4-throwaway-signed-out-after-relaunch`).

The throwaway hat, signed in before the quit:

![The throwaway hat after it was used the same way](screenshots/j4-01-throwaway-used.png)

And after the second launch, signed out again:

![The throwaway hat after a second launch: not signed in](screenshots/j4-02-throwaway-relaunch-empty.png)

A durable hat's folder is not emptied. Quit Chrome and launch `everyday` again. The tests show that a planted file in the folder survives. Real Chrome kept the sign-in and the bookmark there, shown in scripted journeys on a clean macOS guest (checks `j5-still-signed-in-after-relaunch`, `j5-bookmark-present-after-relaunch`; see [What has been tested](guide.md#what-has-been-tested)). Of site settings, only a per-site zoom setting was checked; no claim is made about others, and [What has been tested](guide.md#what-has-been-tested) tells of one that was lost.

![The durable hat after a relaunch: still signed in, with the bookmark star filled](screenshots/j5-01-durable-relaunch-signed-in.png)

After the bookmark was deleted and the page's logout link followed, the durable hat shows the page signed out:

![The durable hat after logging out](screenshots/j6-01-signed-out.png)

What the tests show about these two behaviours is stated in [Concepts](concepts.md), with the limit: the tests use a stand-in browser. What real Chrome showed, and what it did not, is in [What has been tested](guide.md#what-has-been-tested). No claim is made about site settings, either way.

## When something is wrong

`blackbird hats prove` and `blackbird hats doctor` print a reason for each failed check. [Troubleshooting](troubleshooting.md) lists the messages.

## Removing it

**Works today.** Run it in Terminal.

```text
blackbird hats uninstall --dry-run
blackbird hats uninstall
```

See [Upgrade and uninstall](upgrade-and-uninstall.md).
