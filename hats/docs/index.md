# blackbird_hats

> **Released as source (v0.2.0) on 2026-12-28.** The GitHub release holds the source archive, and the Homebrew recipe in `Formula/` names it. Homebrew has not installed from this repository's address, so that route is marked **Planned.** Commands are written with the program name first, as in `blackbird hats plan`. A command or step marked **Works today.** runs when you build the `blackbird` program from the source, or run `./install.sh` from a copy of it or from the release archive. One marked **Planned.** is not built, or has not been run as written. There is one exception in this release: a block that names this repository or its release keeps the **Planned.** label even where a scripted run has used it, as does a step that has been run only in part against the real release; the text beside it says what was run.

hats gives each of your browser identities its own Chrome profile folder, its own colour, and a launcher that opens Chrome into one of them.

## The problem

One Chrome profile holds every login, cookie and setting you have. If you use the same browser for work, for personal accounts and for pages you do not trust, a cookie set in one is readable in the others, and clearing one clears all of them. hats keeps each identity in a folder of its own, so that a hat you throw away takes only its own data with it.

A word in angle brackets, such as `<profiles_root>` or `<name>`, stands for a value that you choose or that the program prints.

## Two classes of hat

| Class | What happens to its data | Use it for |
|---|---|---|
| `durable` | The profile folder keeps its data between launches. hats deletes it only when you run `blackbird hats remove` on that hat. | An identity you come back to: work, personal. |
| `throwaway` | The profile folder is emptied at each launch, then recreated, and never while a browser is using it. | Pages you do not trust, or a clean start every time. |

Each hat is a separate profile folder, `<profiles_root>/hat-<name>`, so two hats are given different folders. The tests, which use a stand-in browser, show that the folders differ and that a throwaway folder is emptied while a durable one is not. In real Chrome the separation of sign-in and bookmarks, and a durable hat keeping them, is shown in scripted journeys on a clean macOS guest (checks `j2-signed-in-visible`, `j3-second-hat-not-signed-in`, `j3-second-hat-no-bookmark`, `j5-still-signed-in-after-relaunch`, `j5-bookmark-present-after-relaunch`; see [What has been tested](guide.md#what-has-been-tested)). See [Concepts](concepts.md) for the terms and [Quickstart](quickstart.md) for the first run.

## What hats does

- Sets up your first two hats in one command (`blackbird hats setup`), adds a hat or changes its label, color or default (`blackbird hats add`, `blackbird hats edit`), and chooses where durable hats start (`blackbird hats start-page`).
- Opens a local page, in a durable hat, that lists your hats and lets you add or change one (`blackbird hats home`). The page listens only on this Mac, only while it is in use (an open page tab counts as use; the page stops 15 minutes after its last tab is closed, and after 12 hours at the latest), and contacts nothing.
- Writes a starter configuration (`blackbird hats init`), shows what it would do (`blackbird hats plan`, `blackbird hats status`), and creates the profiles root, the hat folders and their ownership markers (`blackbird hats apply`).
- Opens Chrome into one hat (`blackbird hats launch`). A throwaway hat is emptied first, only if every ownership check passes.
- Checks that what is installed matches the configuration (`blackbird hats prove`), and explains what it finds, including things that are not its own (`blackbird hats doctor`).
- Removes what `apply` created and recorded, and never profile data (`blackbird hats uninstall`). Removes one hat's profile data, only when you ask and after checking it again (`blackbird hats remove`).
- Backs up by hand with a `tar` command that you run yourself: see [Back up and restore](guide.md#back-up-and-restore).
- Optionally writes a machine-wide Chrome policy file, as root, only when you ask (`blackbird hats policy install`). See [Policy](policy.md).

## What hats does not do

- It has had no independent security review and holds no audit or certification.
- No claim is made that a durable hat keeps its site settings in real Chrome, or that it does not, except that a per-site zoom setting was kept in the scripted runs; the evidence and its limits are in [What has been tested](guide.md#what-has-been-tested). Sign-in and a bookmark were kept in scripted journeys in real Chrome on a clean macOS guest (checks `j2-signed-in-visible`, `j5-still-signed-in-after-relaunch`, `j5-bookmark-present-after-relaunch`).
- `blackbird hats update` has replaced an older version only in tests against a stand-in release page; against the real release page it was run once, with the latest version installed, and changed nothing. Homebrew has not installed from this repository's address: it ran from a local tap, also with the release archive downloaded from GitHub. What else was run and what was not is in [What has been tested](guide.md#what-has-been-tested).
- It is not for evasion and not a security product. It separates profile folders on one Mac; a hat is an ordinary Chrome window, and Chrome's own features are not changed by it, with one exception: every hat starts Chrome with Sync turned off. Bookmarks and passwords of a Google account do not arrive in a hat and do not leave it, and that is not a setting today. [Concepts](concepts.md) lists every flag.
- It has no `migrate` command, no background clean-up agent, and no command that writes a proxy file. See [Upgrade and uninstall](upgrade-and-uninstall.md).
- It supports macOS (the latest release) and Chrome (stable channel) only. No other browser, no other operating system. No ready-made program is offered: a release is source only, and the Homebrew recipe builds it on your Mac. Nothing is signed with a developer identity or notarized.
- It does not disguise a browser or make accounts look unrelated. It separates profile folders on one machine and nothing more.
- It does not run in your home as root: `init`, `launch`, `plan`, `status`, `apply`, `uninstall`, `remove`, `setup`, `add`, `edit`, `home`, `update` and `start-page` with a value refuse to run as root. `prove`, `doctor` and `version` do not check; only `blackbird hats policy install` and `blackbird hats policy remove` need root.
- The root-only steps, `blackbird hats policy install` and `blackbird hats policy remove`, were run as the root user (not through `sudo`) by one scripted scenario in one clean macOS guest (see [What has been tested](guide.md#what-has-been-tested)). No test runs the `sudo` lines in this documentation; they are written from the code.

## Who it is for

A person who uses Chrome on a Mac for more than one identity, is comfortable building a Go program from source and running commands in a terminal, and wants separation by profile folder rather than by browser tab. Nothing needs administrator rights except the optional policy step.

## Where to go next

- [Guide](guide.md): everything most readers need on one page, with screenshots. The same page for a browser is [guide.html](guide.html).
- [Quickstart](quickstart.md): the install routes, then init, apply, launch, prove.
- [Concepts](concepts.md): the root, hats, markers, the install record, the policy owner line and the guards.
- [Command reference](reference/commands.md) and [configuration reference](reference/configuration.md): generated from the program.
- [Troubleshooting](troubleshooting.md): keyed to the messages of `prove`, `doctor` and the refusals.
- [Upgrade and uninstall](upgrade-and-uninstall.md), with how to back up and restore, and [Policy](policy.md).
- [Examples](examples/starter.yaml): configuration files that the tests load.
- [Claims](CLAIMS.md): each statement in these pages, with the test or file behind it.
