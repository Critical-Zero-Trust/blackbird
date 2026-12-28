# Security

## Scope of this document

hats keeps each browser identity in its own Chrome profile folder and opens Chrome into one of them. This
file summarises its threat model, says how to report a problem, and lists what is out of scope. The
sections of `hats/docs/reference/behaviour.md` on the profiles root, the machine-wide policy, `apply`, `uninstall`, `prove` and
`doctor` give the detail, including the windows that remain open.

## Status of review

This project has had no independent security review and holds no audit or certification. Its tests show
the specific properties listed under "What is tested"; they do not show the absence of other flaws.

## Threat model summary

- **Assets:** the profile data of each hat, kept apart from the other hats; every other file under your home
  directory, which hats must not delete; and the browser's own data and the machine-wide Chrome policy,
  which hats must not overwrite when another owner holds them.
- **Trust boundaries:** the profiles root, where any program running as your user can write; the machine-wide
  policy file, which every Chrome profile on the Mac reads and which root can write; and the configuration
  file, which hats trusts as written by you.
- **Code no command calls:** the `browser` package holds code that inspects a profile (it copies the cookie and
  login databases of a profile and lists domains and sign-in addresses, never values) and code that wipes parts of
  a profile (the inspecting code runs its output through a secret-pattern check; the wiping code does not use it). No `blackbird hats` command calls it; a search of the source
  for its entry points finds callers only in tests.
- **Defended against:**
  - A profiles root that is the home directory, a parent of it, a system folder, another application's data
    folder, or a non-empty folder hats did not create is refused before anything is written or deleted
    (`hats/main_test.go`: `TestUnownedRootRefusedAndReported` and the test of a case-variant spelling of the
    home folder; `TestOtherApplicationsDataRootsRefused`, in a test file under `hats/`).
  - A throwaway hat's folder is deleted only if it is a real folder directly inside the root, carries this
    installation's marker for that hat and class, holds no nested marker, and no browser is using it
    (`TestLaunchThrowawayOutsideRootNeverPurged`, `TestUnmarkedProfileInsideMarkedRoot`,
    `TestNestedRootRefusedEndToEnd`; the browser-in-use condition: `TestThrowawayPurge_SkippedWhenProfileInUse`).
  - `uninstall` removes only this installation's markers and folders that hold nothing else, never profile
    data, and treats the install record as a list of candidates to verify
    (`hats/uninstall_test.go`: `TestUninstallProfileDataIsKept`,
    `TestUninstallRecordEntriesOutsideTheRootRemoveNothing`, `TestUninstallForeignAndLegacyMarkersSurvive`).
  - `init`, `launch`, `plan`, `status`, `apply`, `uninstall`, `remove`, `setup`, `add`, `edit`, `home`, `update` and `start-page` with a value refuse to run as root (`prove`, `doctor` and `version` do not check), where they would read,
    create or remove files in your home as root (`TestRootRefusedForLaunchPlanStatus`,
    `TestApplyRefusesAsRootAndWritesNothing`, `TestUninstallRefusesAsRoot`, `TestRemoveRefusesRoot`).
  - `blackbird hats policy install` refuses a policy file that has no owner line or another owner's line
    (`hats/internal/browser/policy_owner_test.go`: `TestPolicyOwner_RefusesWhatItDoesNotOwn`, which also
    checks that `Remove` leaves such a file unchanged). `blackbird hats policy remove` takes the owner from the
    configuration it is given (`hats/policy_test.go`: `TestPolicy_RemoveUsesThisInstallationsOwner`).
    The builder never emits `ForceEphemeralProfiles` or `ClearBrowsingDataOnExitList`.
  - `prove` and `doctor` write nothing (`hats/doctor_test.go`, `hats/prove_test.go`).
- **Known weaknesses of the program:** `add --default`, and `edit --default` together with `--label` or `--color`, make two separate writes of the configuration, so `config.yaml.previous` then holds the half-changed file, not the original, and if the second write fails the first stays. `launch_flags` with the same name are passed once and the later ones are dropped; `plan`, `prove` and `launch` print a warning that names each dropped flag and where it was. Opening a throwaway hat, also from the hats page, empties it.
- **Not defended against:**
  - Recovery of deleted data. Deleting a hat's data is ordinary file deletion, not secure erasure: the files are
    unlinked, and their contents can remain on the disk, in a backup or in a snapshot until the space is reused.
  - A forged marker. A marker shows that a marker file is present, not who put it there; anyone who can
    write into a folder can forge one, and a throwaway launch then deletes that folder's contents.
  - A program running as your user that changes files between a check and the action that follows. The
    windows that remain, with measured figures, are in `hats/docs/reference/behaviour.md` under `blackbird hats apply`, `blackbird hats uninstall` and
    "Limits".
  - A throwaway profile left under a temporary name by a run that was killed during a purge, until a later
    throwaway launch finishes the deletion. A folder that no longer verifies as this installation's is left.
  - A throwaway hat that is taken to be in use, and so opens without being emptied, though no browser runs on it.
    A hat counts as in use when a running browser's command line names its folder, or when Chrome's lock file in the folder names a live process. A hat whose name merely begins with another's (`scratch2` for `scratch`) no longer counts as that hat. When hats cannot tell (the process table or the lock file cannot be read), it leaves the data in place. `launch` says so on stderr, with the reason (the word in angle brackets is the hat's name): `hat "<name>" was not emptied before launch: REASON;
    it opens with the data of the previous session`.
  - A wrong `$HOME` in a build with the `osusergo` tag, which weakens the home-directory checks. The
    documented build, without that tag, reads the account record as well; the checks apply to both.
  - A program running as your user that replaces the `blackbird` program the `sudo` lines run. The policy step
    runs the `blackbird` program as root; if that file is in a folder your account can write (for example `$HOME/bin`), such
    a program gains root the next time you run the `sudo` line. The policy page (`hats/docs/policy.md`) installs a
    root-owned copy and runs that. That path is not run by any test. It narrows the window and does not
    close it: the `blackbird` file that is copied, and the toolchain that built it, can be replaced by a program
    running as your user before the copy is made; the copy protects only against a replacement after it.
  - What Chrome does inside a profile folder. One trial with real Chrome found a site setting from a
    durable hat gone after a restart; the cause is not known. The scripted runs of this version kept a per-site zoom setting
    after a graceful quit and a forced kill (a different site for each). No claim is made about other settings; see
    [What has been tested](hats/docs/guide.md#what-has-been-tested).
  - Another root-level writer acting on the policy file between the check and the change.
  - The effects of the machine-wide policy on your ordinary browser, if you opt in. The file signs out
    every Chrome profile on the Mac and stops Sync, fixes the download folder and the WebRTC setting for
    every profile, and is made immutable, so a plain removal fails. The policy page (`hats/docs/policy.md`) lists every
    key, how to remove the file with `blackbird hats policy remove`, and what to do when the configuration is lost.

## The hats page

`blackbird hats home` starts a small web server on this Mac and opens a page from it in one of your durable hats.
The page can add a hat, change a label, a color, the default hat or the start page, and open a hat. It has no
delete function and cannot change a hat's name or class; opening a throwaway hat from it empties that hat, as every launch does. Its code is in `hats/internal/hatshome` and the program
that starts it is `home.go`.

- **What it promises.** It listens only on this Mac, only while the page is in use (an open page tab counts as use), and contacts nothing. It
  stops 15 minutes after its last page tab is closed, at the latest after 12 hours, or after 2 minutes if the browser never opened it; an open page tab counts as use.
- **Assets:** the configuration file the page can edit, and the ability to open your hats.
- **Defended against:**
  - Another computer: the server listens on the loopback addresses only (`127.0.0.1` and `::1`), on one port, and
    refuses a request whose host name is not exactly this start's name.
  - A web page in your browser that tries to talk to it: the address is different at each start, `h-` followed by
    32 random characters under `.localhost`. A change needs a same-origin request that says it comes from the same
    site, a JSON content type and a session key in a header; the page never sets a cookie and no cross-origin
    permission is ever sent.
  - Someone who sees the address: the address carries a one-time 256-bit ticket in its fragment, which a browser
    does not send to the server. The ticket is handed to the browser through a file only you can read, it works
    once and for two minutes, and the page removes it from the address bar before it uses it. Chrome has already
    recorded the address, ticket included, by then: in real Chrome (seen in more than one run, with one Chrome version)
    the History file of the hat that shows the page held a row with the page's address and its ticket. That does not
    open the page again, because the ticket works once and for two minutes, and the page's address and port name are
    new at each start. The ticket and the session key are made with the random-number package and compared in constant time.
  - A request that asks for more than a hat's settings: the page can name only a hat that is in the
    configuration, a request body is at most 16 KiB, and a label or a color is checked as strictly as on the
    command line. A launch that fails shows the program's own error text, cleaned: one line, at most 300 characters in all, your home folder shown as `~`, addresses and secret-looking values replaced.
  - Script from outside the page: it is served with a strict content security policy and no inline code.
- **Not defended against:**
  - A program running as your user. It can read the same files the page can, including the configuration file,
    and can edit them without the page.
  - An extension in the hat that shows the page, which can read the page and the session key it holds.
  - Anyone at the keyboard while a page is open.
  - What the browser does with the page: a hat is an ordinary Chrome window, and Chrome's own features such as
    sync, extensions and update checks are not changed by the page.
- **Editing limits.** `add`, `edit` and the page replace the configuration file with a new one, keep the old one
  as `config.yaml.previous`, and refuse a file in a form they cannot edit without risk. A program that kept the
  old file open and saves it later writes into a file that is no longer the configuration. On a volume that cannot
  exchange two files at once or clone a file (exFAT, an older HFS+ volume), the replacement is an ordinary rename
  after one more check, and the window for another program's save to be lost is wider.

The tests of the page are in `hats/internal/hatshome` (the names of those for the protections listed above begin `TestControl`) and of the commands in `hats/internal/hatsedit`.

## What is tested

What ran in real Chrome, what ran only against a stand-in browser, what was not tested and the known limits are stated once, in
[What has been tested](hats/docs/guide.md#what-has-been-tested); this page does not repeat them. The table below lists checks of a scripted
scenario that builds the program and runs it with a stand-in browser, not Chrome. The check ids name its checks. The scenario scripts run in macOS guests and are not published, and neither are the raw evidence files.

| Property | Check |
|---|---|
| Two hats start with different profile folders, neither inside the other | `tier1:hats-separate` |
| A throwaway hat's planted state is gone on its second launch | `tier1:throwaway-second-launch-purges` |
| A durable hat's planted state survives a second launch | `tier1:durable-survives` |
| A root that is the home directory is refused, contents intact | `tier1:refuse-root-is-home` |
| A non-empty unmarked root is refused, contents intact, no marker written | `tier1:refuse-root-occupied` |
| A throwaway folder replaced by an unmarked folder is not deleted | `tier1:refuse-replaced-throwaway-dir` |

`hats/docs/CLAIMS.md` lists every statement in the documentation with the test or check behind it.

## Reporting a vulnerability

Report privately through https://github.com/Critical-Zero-Trust/blackbird/security/advisories/new. Do not open a public issue for a vulnerability. Include the version, the platform, and
steps to reproduce. Run `blackbird hats doctor` first and include its output with paths you do not want to share
removed.

Response expectations are in `MAINTENANCE.md`. The maintainer decides whether a report is accepted, and
publishes a fix and a note in `CHANGELOG.md` when one is made.

## Out of scope

- Compromise of the user's operating system, browser or administrator account
- A program that already runs as root, which can write the policy file and any folder directly. (A
  program running as your user that can replace the `blackbird` file the `sudo` lines run is not out of scope;
  see "Not defended against".)
- Chrome's own defects, and the content of the machine-wide policy keys beyond what hats writes
- Use of the program to avoid an obligation to an organisation the user is accountable to
