# Behaviour in detail

Every command on this page is written `blackbird hats <command>`, and it runs today when you build the `blackbird` program from the source tree. A word in angle brackets, such as `<name>` or `<path>`, stands for a value that you choose or that the program prints.

This page holds the long account of what hats checks and what it leaves open. The short pages are [Concepts](../concepts.md), [Troubleshooting](../troubleshooting.md) and [Policy](../policy.md); this page is the detail behind them, kept as the program's own tests pin it (several tests read this file).

## The browser and the configuration path

The browser is the program at `browser.binary_path`. That path must be an executable file (a symbolic
link to one is fine); if it is missing, is a directory or is not executable, `plan` and `status` say
`launch will refuse: ...` and `launch` stops with that message without starting any browser. It never
falls back to another browser. For a throwaway hat the browser is looked for before the folder is emptied, so a `launch` that stops because the browser is missing leaves the folder as it was. With no `binary_path`, the standard Chrome locations are searched. The
browser's own output is not shown in your terminal.

Exit codes: 0 ok, 1 runtime failure, 2 usage error. The default configuration path is
`blackbird/hats/config.yaml` under the user's configuration directory.

The `proxy:` section of the configuration describes hosts that go direct and hosts that go through a named
proxy. `blackbird hats prove` checks a proxy file against it when one is present. No command writes the file in this
version, and no command gives it to Chrome; the details are in `hats/internal/hatsconfig/PROXY-FILE.md`.

## The profiles root: what hats will and will not touch

`profiles_root` is the one directory under which every profile lives. Each hat's profile is
`<profiles_root>/hat-<name>`; the fixed `hat-` prefix means a hat name can never coincide with a
directory that another program creates in the same place (for example `Default`). There is no migration from an earlier layout.

**Dedicated root.** Use a new directory that only this tool uses. The tool creates it, or adopts it if
it is empty, and writes a root marker (`.hats-root.json`) into it. A directory that holds anything at
all (hidden files such as `.DS_Store` count) and has no root marker is refused, and nothing in it is
used or deleted. Any error while reading a directory is a refusal, never "empty". When two commands
start together on a Mac with no profiles root (two `launch`, or a `launch` and an `apply`), the one that
finds the root and its marker already made by the other checks that marker like any other and goes on;
it does not refuse. When a `launch` writes the marker into the folder that an `apply` had just made, the
apply goes on as well and exits 0: apply records a folder it made only with its own marker, so it lists
that folder as kept and leaves it out of the install record, as if the launch had made it. What follows
is what follows a `launch` run before `apply`: `prove` fails the `install-record` check and names the
root's marker as not listed, and `uninstall` leaves the root and its marker. Before, the apply refused
and a second `apply` passed, with the same record and the same `prove` result. A marker of another
installation found there is still refused.

**Markers.** Each profile directory carries `.hats-profile.json`, which names the hat and its class.
A marker is a small file with an exact format (this tool's identifier, a version, the kind, and for a
profile the hat and class); a file with unknown, repeated or differently spelled keys, extra bytes, or
more than 4 KiB is not a marker. The marker is a convention, not proof: it shows that a marker file is
present, not who put it there. Anyone who can write into the directory can forge one.

**What is refused as a root** (by path, whether or not it exists, and by file identity, so another
spelling, letter case, Unicode form, symlink or firmlink of the same directory is caught): the home
directory and every parent of it; system directories (`/`, `/Users`, `/Library`, `/Applications`,
`/System`, `/usr`, `/opt`, `/private`, `/tmp`, `/var`, ...); `/usr/local` and `/opt/homebrew` and
anything inside or containing them; a volume root; `~/Library` and `~/Library/Application Support`
themselves; and a root that is, is inside, or contains any of these: any
browser's data directory under `~/Library` (Google, Chromium, BraveSoftware, Microsoft Edge, Arc,
Vivaldi, Opera, Firefox, Safari), `~/Library/Keychains`, `Containers`, `Group Containers`,
`Mobile Documents` (iCloud Drive), `CloudStorage`, and `~/Desktop`, `~/Documents`, `~/Downloads`,
`~/Pictures`, `~/Movies`, `~/Music`, `~/Public`. A root under `~/Library/Application Support/` is fine
as its own dedicated subdirectory (the default is `~/Library/Application Support/blackbird/hats/profiles`), and
it is created if absent. An existing empty folder directly inside `~/Library/Application Support/` (or
`~/Library/Caches` and the other per-user Library data folders) is refused unless it already carries
this tool's root marker, because it belongs to another application. An existing empty folder anywhere
else is adopted. The refusal is decided before anything is created, and it does not depend on how the
path is spelled, including for a location that does not exist yet: a path written through
`/System/Volumes/Data/...` is compared by the identity of its deepest existing parent.
The home directory is taken from both the environment (`$HOME`) and the operating system's account
record; when they differ, the checks apply to both.

**No nesting.** A root is refused if any directory above it, up to `/`, carries a root marker or a
profile marker, so a root can never sit inside another root's (throwaway) profile. Before deleting a
throwaway profile the tool also scans it: if it holds a root marker or another profile marker at any
depth, it reports that and deletes nothing.

`plan` and `status` run the same validation as `launch` (root checks, nesting scan, symbolic-link
checks) and print the reason `launch` would give, so they never report a profile as usable that
`launch` would refuse.

**What is deleted, and when.** Only a throwaway profile directory, at launch, and
only if: the root passes every check above and carries its marker; the profile is a real directory
(not a symlink) directly inside the root, named `hat-<name>`; its marker is valid, names this hat and
says `throwaway` (a profile created as `durable` is never deleted or converted, even if the
configuration later says `throwaway`); nothing nested inside it carries a marker; and no browser is
using it. Deletion goes through an open handle on the verified root, so it cannot follow a link out of
it. A durable profile is never deleted by launch, by the clean-up of leftover throwaway folders (`reap` in the code), by apply or by uninstall; only `blackbird hats remove` (below) deletes one, and only on request. Everything inside a throwaway profile is deleted,
including files you or the browser put there.

**Residual risks, in plain words.**

- A forged marker: someone who can write into a directory can make it look like this tool's, and a
  throwaway launch then deletes it. The marker is not a security boundary.
- A race: someone who can change files inside your profiles root between the final check and the
  delete can swap a directory. The check and the delete are close together but not one step.
- A volume you mount inside a throwaway profile directory: if it carries a marker the launch is
  refused; otherwise the delete stops at the mount point ("resource busy") and the volume's contents
  are not deleted, but this depends on the system and is not something the tool guarantees.
- On macOS the account record is read even in a build without cgo; only a build with the `osusergo`
  tag makes the account home equal `$HOME`. In that case a wrong `$HOME` weakens the home-directory
  checks, though a non-empty directory without a marker is still refused.
- If a throwaway profile directory is removed by someone else between the ownership check and the
  delete, the launch fails with a "no such file or directory" error instead of treating it as absent;
  nothing is deleted. Run the launch again.
- The browser is started with the profile's path, not through the checked handle: someone who can
  swap the profiles root path for another directory in that instant makes the browser use that
  other directory (it writes there; this tool deletes nothing there).
- Another program that later writes into a directory this tool created and marked (inside
  `hat-<name>`) is treated as part of that profile.


## `blackbird hats apply`

Creates the profiles root with its ownership marker, one folder per configured hat with that hat's
marker, and an install record, `install-record.json`, in the configuration file's folder. It writes
nothing else (it creates no parent folder of the profiles root: if the root's parent does not exist it refuses, names it and writes nothing; and never the machine-wide policy, which is only `blackbird hats policy install`), never deletes or
moves anything, and never runs as root (it refuses, and writes nothing, so no folder or marker is
created as root in your home). It refuses every profiles root and hat folder `launch` refuses, and
checks all of them before writing anything: a non-empty folder with no marker, another installation's
marker and a version 1 marker (accepted only by `blackbird hats launch --adopt-legacy-markers`) are refused. An
existing empty folder is adopted: only its marker is added. The output lists what was created and what
was left as it was. The install record lists the folders and markers `apply` created, and nothing that
existed before (a folder or marker that appears while `apply` runs, made by anything else, is not listed); a second run changes nothing, and `--dry-run` prints what a real run would create and
writes nothing, the record included. A folder and its marker are written to the install record together, right after this run's own creating calls returned: a folder is recorded only when this run's `mkdir` made it, a marker only when this run's exclusive create made it, and nothing is ever attributed on a later run (the record has no "pending" entries; a record that carries a `pending` field is refused). Before each write the record is read again and every entry it holds is kept. If the record cannot be written, `apply` stops, exits non-zero and names what it made and did not record; the next run does not adopt it. That is the accepted loss: an unrecorded empty folder or marker left behind by a run that was killed or could not write the record stays where it is, unrecorded. A record that is read is refused, and nothing written, if it is over 1 MiB or lists any path that is not absolute and clean, holds a NUL byte, is not the profiles root or inside it, or is or lies below a link.

A folder is recorded only after every check that follows its creation passed: the handle opened on it, the handle is the folder at the path, it is empty, its marker was written by this run's own exclusive create, and the handle is the folder at the path again. A folder this run's `mkdir` made that turns out to carry a marker this run did not write is not this run's folder: it is not recorded and `apply` exits non-zero. A folder that existed before the run and already carries this installation's marker is left as it is (nothing recorded, exit 0). On any error after this run's `mkdir` the folder is left out of the record and the message says a folder at that path was created by this run and is NOT recorded (a folder that moved is said to have moved; a marker that went with it is not named). The refusal is by default, not by kind of error.

Windows that remain, inherited from `launch` and stated rather than closed, with measured figures: (1) between the folder's creation and its opening, a program that replaces the new folder with an *empty* folder of its own cannot be told from it, and it is recorded; for the profiles root, a folder that carries this installation's root marker (with or without other content) swapped in during the instant between the creation and the look that takes the new folder's identity is kept like a root a `launch` marked: it is not recorded, and the hat folders are made and recorded inside it, as in a marked root that existed before the run; (2) a file dropped into a folder after the emptiness check and before the marker is written is not seen: in a forced-run harness (an adversarial program dropping the file as fast as it can) the marker was written into a folder that had received data in 2 to 78 of 300 runs, the count depending on host load; (3) the record is locked for the commands of this tool that change it, and the window between two such commands is closed: `apply` (and the apply that `add` and the hats page run), `uninstall` and `remove` hold an exclusive lock on the configuration's folder from before they read the record until they have written it, folders and markers included, and they read the configuration again once they hold it and decide from that; so two runs started at the same instant run one after the other. The apply that `add` and the page run does nothing if the record is gone by then (an `uninstall` ran meanwhile). `remove` refuses, and deletes nothing, if `profiles_root` (or the hat's presence or class) changed while it waited, and `uninstall` if `profiles_root` or the installation id did; a `remove` that finds nothing left says so and exits 1. Before the lock, in a harness that started two runs at once, 7 to 57 of 150 pairs lost an entry, and 2 of 10 rounds of 60 simultaneous `add` left an install that `prove` failed while every command exited 0 (a third round of the 10 had an `add` that exited 1). With the lock, in a long run of the harness on a version of the editor's lock that differs slightly from the final one (the shorter default rounds pass on the final code; the raw figures of the long run are not published): 100 rounds of 20 simultaneous `add`, 100 rounds of the same behind a lock holder that was killed with SIGKILL, and 100 rounds of 8 `add`, 6 `edit` and 6 `apply` together all ended in an install that `prove` passes (0 failed rounds, no command gave up); 10 rounds of 60 simultaneous `add` also had 0 failed rounds, and some of the 600 `add` gave up after the wait and said so, exit 1 (20 in one run, 71 in another on a more loaded host): of the 71, 48 on the configuration editor's lock (the same folder; that `add` did not save its hat, so nothing follows from it) and 23 on the install record lock (that `add` saved its hat; its folder is made by the next `apply`, and the message names the command). The wait is 30 seconds on the command line; the hats page opens one hat at a time and counts 10 seconds from the moment a launch arrives: a launch whose client has gone is not started, and one whose turn does not come in time is answered "busy" and is never started later, while one that has begun is finished (the page itself opens one hat at a time, and a press made while another hat is opening opens nothing and the page names the hat it waits for; behind the page, launch requests that arrive together, from several tabs or clients, are taken in turn, nine of them in a row all open when each turn comes in time, and one whose turn does not come in 10 seconds is answered "busy" and not opened; 200 at once do not leave the page opening browsers for a minute after the clients left); the hats page counts 10 seconds from the moment a change arrives, for its turn behind earlier changes and for both locks together; a change that has not had its turn or the locks by then is answered "busy", was not saved and is not saved afterwards, and the answer comes well inside the page's 30-second write timeout (an add that was saved but whose folder could not be made is answered with the command to run). The lock is on an open file description of the folder, so a killed holder leaves nothing behind; after getting it the command checks that the folder is still the one the path names. What stays open: `launch` does not take the lock for the folder it makes; a launch of a hat whose folder is missing (`launch`, `home`, `launch` with `start_page: hats`, and the hats page's own launch) waits at most 5 seconds for a running apply and then looks again, which closes the case measured earlier (a launch during a first apply left an install that `prove` failed) but not a launch that starts just before an apply and makes its folder unrecorded, as before; a program that is not this tool is not stopped by an advisory lock; on a file system without file locking (some network folders) `apply`, `uninstall` and `remove` refuse and say so, and a configuration folder that can be written but not listed is refused with a message; nothing is attributed on a later run, as before; (4) the record is a list of candidates, not proof: on each re-read the record keeps whatever entries the record on disk holds after the form checks (absolute, clean, inside the root, no link, same installation), including entries no run of this tool made, so anything that acts on the record (`blackbird hats uninstall`, for one) must verify each entry itself, marker, installation and emptiness, before removing anything. (5) between the last identity check and the write of the record the folder can still be moved away: the path is then recorded after this run's folder left it (1 to 11 of 300 forced runs under load); (6) a program that writes this installation's marker into the new folder by path, moves the folder away and renames a data folder in is recorded (9 to 18 of 300 forced runs under heavy load); this is accepted, and bounded by the rule that uninstall verifies marker, installation and emptiness before removing anything. All figures are ranges from an adversarial harness on a loaded host, not rates of normal use. `plan` and `status` show the result: the root and hats as marked.


## `blackbird hats uninstall`

Removes what `blackbird hats apply` created, and nothing else. The install record is only a **list of candidates**:
each entry is checked again, now, before anything is removed, and an entry that fails a check is left,
named in the output as `REFUSED`, and makes the exit status 1; nothing else is removed because of it and
nothing is removed anyway.

What may be removed: (1) a marker file that is this installation's (version 2, this installation's id, the
kind and hat its place says), read through an open handle, in a folder that holds nothing else; (2) a
hat folder the record says `apply` made, once it is empty; (3) the profiles root, if the record says
`apply` made it, once it is empty. The checks are launch's own (`CheckManagedRoot`, the root and profile
marker readers, `ProfileOwnership`'s state check, the nested-marker scan), and a folder (a hat folder, the
root) is removed only by `unlinkat` with `AT_REMOVEDIR` on the parent's open handle, which the kernel
answers for a file or a link with "not a directory" (nothing is touched) and for a folder with content with
"not empty": it can remove an empty directory and nothing else. `uninstall` has no recursive delete. The only files it deletes are a marker and the install record, each moved aside under a random name and compared with the file that was checked first (see the residuals below), so it cannot remove a folder's content even if a check were
wrong. (On darwin the call is reached through the `syscall` package's own `unlinkat`, because darwin
refuses a raw system-call number; on a platform with neither, the folder is kept and the output says so.) A
folder with **any other content** is never deleted (profile data is yours): it is reported
as `kept`, its marker stays (launch needs it), the exit status is still 0, and the record keeps listing it
so a later run finishes after you have emptied it; `uninstall` has no flag to remove data (`blackbird hats remove` is the separate command that removes one hat's data, described below). A folder with content is
kept without being walked (a nested marker or an unreadable folder inside your profile is not a refusal).
If data arrives in a folder after its marker was removed (a browser writing into it), the marker is put
back, written the way `apply` writes it (exclusive create), and the folder is reported `kept`. A folder that existed
before `apply` (adopted empty) loses only the marker `apply` wrote and stays. Entries that are not exactly
the root, `<root>/hat-<name>`, or the markers at their fixed places (a `..`, a link, the home folder, an
absolute path elsewhere, a deeper path) are refused. A hand-edited record can add a folder; it is removed
only if it carries this installation's valid marker and nothing else, which is the same test a real entry
passes.

It refuses to run as root, as `apply` does, and it never touches the machine-wide browser policy: the
output states the policy's state and that `blackbird hats policy remove`, run as root, is the only command that
removes it. It never follows a link. `--dry-run` writes and removes
nothing and prints what a real run would do. It is idempotent: with no record, or an empty one, it says
there is nothing to do and exits 0. The record is rewritten only after the removals it describes
succeeded (each removed or already-gone entry is dropped right after), and deleted once it lists
nothing.

Residuals, stated rather than closed:
(1) **Check to act, markers.** A marker is removed by moving it aside, through the folder's handle, under a random name (a rename that never replaces), after it was
re-read and compared, byte for byte and by file identity; the moved file is compared again and only then deleted. A file put at the marker's name in the meantime is left alone. A program running as the same user can still list the folder, learn the random name and swap the moved-aside file before it is deleted, and the swapped-in file is deleted. In a forced-run
harness (an adversarial program renaming a file over the marker at a random moment, 600 runs) the replacing file was removed in 0 runs. That does not show the window is empty.
(2) **Check to act, folders.** The folder removal cannot remove anything but an empty directory, so a file
or a link swapped in at the folder's name (the hat folder, or the root in its parent) is left and the entry
is `REFUSED`; the remaining consequence of a swap in that interval is that an *empty* folder of the user's
at that name, in that parent, is removed (a folder the user made, with nothing in it). Data that arrives
in the folder after the emptiness check makes the call fail with "not empty": the marker is put back and the
folder is `kept`. A marker that cannot be put back because a file took its name is reported `REFUSED`, and
the folder is then left without a marker, which launch will not use (`blackbird hats apply` cannot mark a folder that
holds data); that needs data and a file at the marker's name in the same few microseconds.
(3) **A kill between a marker's removal and its folder's, for a hat folder and for the root.** The folder is
then empty and has no marker. A hat folder: the next run drops the marker's entry and reports the folder
as `REFUSED`, because an empty folder with no marker is not shown to be the one `apply` made, and a root
that holds it is kept for the same reason. The root: killed after the root's marker was removed and before
the root was, the root is the empty folder; the next run reports it `REFUSED`. In both cases the output
says the way to finish: run `blackbird hats apply`, which marks the empty folder again, and then `blackbird hats uninstall`
finishes it (both are tested). There is no pending-identity record. (4) The record is locked: `uninstall` holds the
same lock as `apply` (see `apply`'s residuals, window 3), so an `apply`, another `uninstall` or a `remove` started at
the same instant waits; a program that is not this tool is not stopped by it. (5) **The install record file.** `uninstall` replaces or removes the record only
while the name still refers to the file it read (an open handle on it, the name looked at again with
`Lstat` and compared by file identity, size and modification time, immediately before the rename or the
unlink); otherwise the record is left as found, named, and the exit status is 1. The rewrite uses its own
code, not `hatsconfig.WriteInstallRecord` (which `apply` uses and which is unchanged: its rename-over has the
same window in `apply`). The window that remains is the interval between that last look and the rename or
unlink, microseconds. Forced-run harness (an adversarial program renaming a foreign file over the record at a random moment, run alone on a loaded host): a full `uninstall`, 600 runs, the foreign file was replaced in 8 to 22 of 600 runs (the rename-over inside the rewrites); the removal of an empty record alone, 1000 runs, 0. These are figures from a harness, not rates of normal use. (6) Hat names are
compared as bytes, but the default macOS volume is case- and normalization-insensitive: a case or Unicode
variant of a hat folder (`hat-KEEP`, a decomposed spelling of an accented name) can resolve to the real folder; it is
refused because the marker's hat name differs from the entry's, and the run exits 1 with nothing removed.
(7) A root that holds other things (a `.DS_Store` Finder made) is kept with its marker, the exit status is 0,
and the output names up to three of the other entries.


## `blackbird hats remove`

`blackbird hats remove HAT` deletes the profile data of one hat, durable or throwaway: its folder under the profiles root, with the folder's ownership marker, and nothing else. For a throwaway hat that is the data its last session left, which otherwise stays until the next `launch` empties the folder; a throwaway hat gets every check a durable hat gets, and a throwaway folder that holds nothing but its marker is reported as nothing to remove (exit 0; the folder and marker are kept, and so is the install record). It is deletion code and is written to refuse first and delete only what it checked.

It refuses, before it touches anything, and exits 1, when: it runs as root; the hat is not in the configuration; a browser is running in the hat (Chrome's `SingletonLock` is in the folder as a symbolic link and names a running process, cannot be read or understood, or names another computer than this one (a plain file of that name, which Chrome never makes, is ignored, as `launch` ignores it), or the process table shows the folder as a `--user-data-dir`, or the process table cannot be read); the profiles root fails any check `launch` makes; the folder is not a real folder directly inside the root, has no ownership marker (an empty unmarked folder too), carries another installation's marker, a version 1 marker, another hat's or another class's marker, or holds a nested root or profile marker. It asks for the hat name to be typed back; `--yes` skips the question; with no terminal and no `--yes` it refuses; `--dry-run` runs every check and prints what a real run would remove, and changes nothing. A hat with no folder is reported as nothing to do (exit 0).

The deletion is the identity-checked one `launch` uses for a throwaway folder: the folder that was checked is renamed, through the open handle on the root, to a tombstone name, opened, compared with the folder that was checked (same file) and checked again through that handle (marker, nested markers, running browser), and only then emptied through the handle, its marker last, and removed. A folder swapped in after the check is put back and left alone; the original is not removed either. Nothing is removed by path. A removal that is killed after the rename leaves the hat's whole profile in a tombstone folder (`.hats-del-` and 32 hex digits) in the profiles root. The throwaway sweep does not take a durable one, but `blackbird hats remove` does: every run first looks in the profiles root for tombstones whose marker is this installation's profile marker for this hat and its class (durable, or throwaway for a throwaway hat, whose tombstones `launch`'s sweep would also finish), and, once every other refusal has passed, finishes them the way the purge finishes a throwaway one (identity-checked; the nested-marker and running-browser checks and the delete go through the one open handle, with no reopening by name between them; marker last) and lists them in its output; a dry run lists them and removes nothing; a resumed removal drops the hat's folder and marker from the install record like a normal one. A tombstone of this hat that cannot be finished (a nested marker, a running browser) is an error that names its path and exits 1; `remove` never says there is nothing to do while a tombstone of the hat exists. A tombstone with another hat's or another class's marker, another installation's, or none is not this hat's and is left alone. The other residual windows are those of the throwaway purge (see the deletion notes above and `hats/internal/browser/managed.go`): between the last comparison and the final removal of the emptied tombstone a program of the same user can still act on the tombstone name, and data moved into the folder after the last nesting check is deleted with it. A `SingletonLock` that names a running process, that cannot be read, or that names another computer also refuses the removal (one left on this computer by a crashed browser whose process is gone does not: the lock is judged by `launch`'s rule, which reads the process id after the last `-` and asks whether that process exists; `remove` adds the host rule, comparing the text before that `-` byte for byte with this computer's name, because a process id says nothing about another computer; a name that differs only because macOS renamed the computer therefore refuses too); the message names the lock file and says to quit the browser, or remove that lock file if no browser runs.

It then drops the folder and marker from the install record when the record lists them (the record is otherwise unchanged; no record is also fine). It does not edit the configuration file: the hat stays configured, and the next `blackbird hats launch` of that hat creates a new, empty profile. It never touches another hat's folder, the root marker, the machine-wide policy or any file outside the hat's folder. One line, `hats.remove` (or `hats.remove.refused` with the reason), goes to the event log when the program is given a logger; the `blackbird hats` commands are given none, so they print their result instead.

## `blackbird hats prove`

Checks, without writing anything and as any user, that what the configuration declares is what is installed.
One line per check, then a summary: `pass`, `FAIL` (a finding) or `not checked` (it could not be looked at;
never shown as a pass). Exit 0 only if every check passes; 1 if any check fails or could not be made; 2 for
a usage error. The checks: `config`, `start-page`, `install-record`, `root-folder`, `root-marker`, `hat-folders`,
`hat-markers`, `proxy-file`, `policy`, `browser` (on a platform without the machine-wide policy path the
policy line is `not checked` and does not by itself make the exit status 1).

It has no rule of its own for what is this installation's: it uses the same ownership checks `launch`,
`apply` and `uninstall` use. The rule it keeps: if `prove` exits 0, the install record lists everything that
verifies as this installation's, so `uninstall` reaches all of it; a hat folder that holds content is kept, with its marker. So `install-record` also fails when something on disk is this installation's
and the record does not list it (uninstall removes only what the record lists), and when a folder in the
root is named like a declared or recorded hat folder except for the folding a volume that ignores case may
apply: capitals (also in the `hat-` prefix), the Kelvin sign, the long s, sharp s for `ss` and the f-ligatures.
Letters are not Unicode-normalised, so a recorded name with a composed letter against a decomposed one is not
recognised as a twin; hats writes only ASCII names and no such record. A folder or marker it cannot
read is `not checked`, never "not ours"; so is a marker, in a folder no hat declares, that is not a regular file
(a pipe, device, link or folder; its contents are never read). It opens a file only without blocking and never follows a link: a named pipe, device, socket or
folder where a file is expected is a finding, and its contents are never read. It follows links above the profiles root and at
the configuration path as `launch` does and says where they lead; a link inside the installation is a
finding. The proxy file, if present, must be this installation's and equal what the configuration renders
now (no command writes it yet in this version). The time it takes grows with the number of folders in the
root that the configuration does not declare.



## `blackbird hats doctor`

Read-only diagnostics, as any user. `prove` answers only whether this installation matches its
configuration; `doctor` shows the same checks line for line, then a section "the hats page and editing" (running hats pages, left-over opener folders in the temporary folder, files of an interrupted edit beside the configuration; looked at only), and then lists what it can see that is not
this installation's. Exit 0 or 1 by `prove`'s rule over this installation's own checks (1 if one fails or
could not be made, 2 for a usage error). There is one difference from `prove`'s exit, and only one: when
the machine-wide policy file is a readable regular file that is unmarked or marked by another owner,
`prove` fails the policy check and `doctor` does not (the file is not this installation's to keep in
order). Every other state of that path (a link, a folder, a pipe, a file over 1 MiB, a file that cannot be
read, a malformed marker) is `prove`'s result and exit, unchanged. Nothing else in the other sections ever
changes the exit.

The last section, "seen elsewhere", describes each thing by what it is and how many there are, and never
names it: no marker text, label, file name or policy key of another component is printed (a policy file is
described by its number of keys and whether it sets the two keys that act on every profile's data; launch
agent files under hats' own label prefix (this version writes none) are read for their label and owner key and counted by kind; every other
file in the folder is only counted and not opened; markers in the profiles root that belong to another
installation or to an older version are counted by kind). Text taken from disk that does reach the output
(a path that `prove` itself quotes) is shown with control and format characters escaped. The closing line
counts only things that are not this installation's, and says so when there are none.

It opens only regular files, never a link, pipe, device or socket (these are reported and not opened). It
reads at most 1 MiB of the policy file, 64 KiB of an agent file and 4 KiB of a marker, and examines at most
2000 entries of a folder (and says so). It never runs `launchctl` and writes nothing; a test lists the whole
temporary tree (path, mode, size, mtime, content) before and after every scenario. The agent label prefix and
owner key are provisional; this version writes no launch agent and has no clean-up agent.


## `blackbird hats update`

`blackbird hats update` takes no options. It refuses to run as root. It finds its own file, with links resolved, and acts on the folder that holds it:

- a path with a `/Cellar/` folder in it is a Homebrew install: it says to use `brew update`, then `brew upgrade blackbird`, and exits 1;
- with no regular file `blackbird-update.sh` in that folder (a program built by hand, or one installed by version 0.1.0, whose `./install.sh` installed no script) it says how to update by hand and exits 1;
- otherwise it runs that script with `/bin/sh`, passes the terminal through, and exits with the script's code: 0, 2 for a usage error, 1 for anything else.

The program does no networking for this: the script does. `TestDocsNoNetworkingImport` still holds for the program.

The script (`update.sh` in the release, installed as `blackbird-update.sh` by `./install.sh`) stops at the first check that fails, prints why with "Nothing was changed.", and exits 1. Before it changes anything it checks, in this order: not root; macOS; the folder is not in a Homebrew `Cellar`; the program next to it is a regular file; the marker `blackbird.install-route` next to it is a regular file with `format=1`, `route=install.sh` and a `sha256=` equal to the program's SHA-256 (a missing marker, another route, another format or another program are each refused); the program answers `version` with a version number; GitHub's answer for the latest release (`<repository API address>/releases/latest`) is HTTP 200 (404: no release; 403 or 429: the hourly limit; no answer: no network); its tag is `vN.N.N`; `immutable` is the JSON value `true` (missing, false or the string "true" are refused); it lists `blAckbIrd_hats-<tag>.tar.gz` exactly once, with a digest of the form `sha256:` and 64 hexadecimal digits, and an asset address under the same repository's API address. If the installed version equals the release's it says so and exits 0; if it is newer (a version with a suffix, such as `-rc.1`, counts as older than the same number without one) it says so and exits 0. Then `blackbird hats prove` must pass; the archive is downloaded into a temporary folder; its SHA-256 must equal the digest; every entry must lie in its one top folder, with no `..`; and that folder must hold `install.sh`.

Only then does it run the release's `./install.sh --bin <folder> --no-path --no-setup` (standard input closed). Before that it keeps copies of the program, the marker and the script in its temporary folder. If the installer fails and has changed none of the three, the script says the old program is in place and exits 1. If it fails after changing any of them, or if it succeeds but the new program does not report the release's version or `blackbird hats prove` fails, the script puts back the old program, marker and script from those copies, each written beside its place and moved into it, checks that the program has the old SHA-256 again, and exits 1. The way back does not depend on the release's installer having kept `blackbird.previous`. On success it exits 0, and `blackbird.previous` holds the old program.

It reads the repository's API address from one setting, the environment variable `BLACKBIRD_UPDATE_API`, which exists for tests: unset, it is the public repository's address. It accepts an `https` address of a repository on `api.github.com` (`https://api.github.com/repos/` followed by an owner and a repository name), or an `http` address on this Mac (`127.0.0.1` or `localhost`, with an optional port); an address with a user name (an `@`), a space or a line break is refused. Redirects are held to the same scheme. curl is run with `-q`, so the `.curlrc` file in the user's home folder is not read. Every value taken from GitHub's answer that a check matches (the tag, the digest, the asset address) must be one line; `immutable` must be the boolean `true` itself, not a string or a list or dictionary holding it. Every check above is made whatever the setting is. Its tests run against a stand-in release page served on `127.0.0.1`; no automated test has run it against GitHub. One scripted run on 28 December 2026 did, with the latest version installed, and it changed nothing.

It never writes the configuration, the install record or a hat's folder, and it never runs `setup`. A stop by Ctrl-C removes its temporary folder; a stop after the release's installer has finished and before prove leaves the new program in place, with `blackbird.previous` holding the old one.

## Limits

What hats does not do, and what has not been shown. Each item is true of this version.

hats has had no independent security review and holds no audit or certification. It supports the latest
macOS release and Chrome's stable channel only.

Not provided:

- `hats migrate`, and the optional background clean-up agent and any command that writes the proxy file.
  There is no `migrate`: no command rewrites an older configuration, the upgrade from version 0.1.0 is not tested in this release, and a version 1 file is refused with a message that says what to add. There is no
  evidence file from `prove` because writing one was not built for this version. `plan` and `status` list the
  agent and the proxy-file command as not available. A `proxy:` section is read and checked, and
  `blackbird hats prove` compares a proxy file with it when one exists, but nothing creates the file. The policy does
  not point Chrome at it. Chrome falls back to a direct connection when it cannot load a proxy file unless
  the policy marks the setting mandatory, and `file://` proxy files are reported unsupported in current
  Chrome; neither was tested in a browser.
- Nothing is signed with a developer identity or notarized. Only the latest macOS release and Chrome's stable channel are supported.
  No other browser and no other operating system.

Not shown:

- What ran in real Chrome, what was not tested (VoiceOver and accessibility presses, Homebrew from this repository's address, an update to a newer version from the real release page, Intel Macs, a Chrome managed by an organisation's policy service, the page's limits waited out in full) and the known limits are stated once, in [What has been tested](../guide.md#what-has-been-tested). The tests and the scripted scenarios named in [Claims](../CLAIMS.md) check the behaviours listed in [Concepts](../concepts.md). The screenshots in the tree that are named `j1` to `j9` come from scripted journeys of `blackbird hats` run with an earlier build on 23 December 2026, and those named `j18` from a run with the released source on 28 December 2026 (`screenshots/README.md`); their evidence files are not published.
- Site settings in a durable hat: no claim, either way, beyond one measurement: a per-site zoom setting made in a durable hat was kept after a graceful quit and a forced kill (a different site for each) in the scripted runs. One trial with real Chrome lost a site setting made in a durable hat (it was gone after Chrome was quit and the hat reopened; both hats' cookie stores held no rows in that trial). The cause of that loss is unknown: the test set-up, `hats`, the page used, and timing are all candidates.
- `TestLaunchThrowawayPurgedDurableKept` fails in a test sandbox that does not allow `/bin/ps`. There `hats` cannot read the process list, treats the hat as in use and does not empty it (the test then reports that the throwaway planted file survived the launch). The test now supplies its own process list to `hats`, but it still runs `/bin/ps` itself to wait for its stand-in browser, so it still fails in such a sandbox. It passes in ordinary runs. A scripted scenario, run in macOS guests with scripts that are not published, checks the same behaviour independently (`tier1:throwaway-second-launch-purges`, `tier1:durable-survives`), and real-Chrome journeys check it on the real browser (`j4-throwaway-signed-out-after-relaunch`, `j5-still-signed-in-after-relaunch`).
- Root-only steps beyond one scripted scenario. `blackbird hats policy install` and `blackbird hats policy remove` were run as the
  root user in a clean macOS guest by a scenario. Every `sudo` line in these pages is written from the code and has not
  been run.
- Independent review. None. The tests named in [Claims](../CLAIMS.md) and in `SECURITY.md` do not show the
  absence of other flaws.

Known weaknesses of the program (each is open):

- `add --default`, and `edit --default` together with `--label` or `--color`, are two writes of the configuration, not one. Each keeps the file before it as `config.yaml.previous`, so after the second write that copy is the half-changed file, and the original is not kept. If the second write fails, the first stays and the command says the hat is not the default.
- `launch_flags` with the same name (the text before `=`) are passed once: the first is kept and the rest are dropped, a hat's flag included when `browser.launch_flags` has one of that name, and a repeat of `--no-first-run` or `--disable-sync`. A hat cannot override a general flag. `plan`, `prove` and `launch` print a warning on standard error for each dropped flag, naming it and the list it was in (`browser.launch_flags` or the hat's); a file that repeats a flag is not refused.
- Opening a throwaway hat from the hats page empties it, as every launch does.

Running as root:

- `init`, `launch`, `plan`, `status`, `apply`, `uninstall`, `remove`, `setup`, `add`, `edit`, `home`, `update` and `start-page` with a value refuse to run as root, before they read the
  configuration or create anything. `prove`, `doctor`, `version` and `start-page` with no value do not check. Only `blackbird hats policy install` and `blackbird hats policy remove` need root.

The machine-wide Chrome policy, if you opt in (details and the way out are in [Policy](../policy.md)):

- It signs out every Chrome profile on the Mac and stops Sync (`BrowserSignin` 0). It also fixes the
  download folder (the text `~/Downloads`, not tested in Chrome) and the WebRTC setting for every profile, turns off the password manager, blocks
  web pages' file system access, turns off secure DNS (`DnsOverHttpsMode` off, `BuiltInDnsClientEnabled` false), sets `ImportEnterpriseRoots` false and writes an empty extension block list, in every profile. The table in [Policy](../policy.md) is the full list.
- The file is immutable (`uchg`): a plain removal fails. Remove it with `blackbird hats policy remove`. If the
  configuration is lost, [Policy](../policy.md) gives the steps; no test runs them.
- The `sudo` lines run a `blackbird` program as root. A program in a folder your account can write can be
  replaced by any program running as you. The install path for the policy step in [Policy](../policy.md) uses a root-owned
  copy for that reason; that path is not run by any test. The copy narrows the window; it does not close it:
  the program you copy, and the toolchain that built it, are in folders your account can write, so a program
  running as you can replace them before the copy is made. The copy protects only against a replacement made
  after it.
- The owner line is a name and not proof of ownership: the file is readable by every user, and
  `blackbird hats policy remove` takes the name from the configuration it is given, so a configuration naming another
  installation's id removes that installation's file. After a hard-link placement, a temporary name that
  cannot be removed is not reported: the install says it succeeded and the file then has two names.
- Install and remove take an exclusive advisory lock (`flock`) on the policy folder. It binds only
  programs that take the same lock. Between the check and the change another root writer can still act;
  hats compares the file's identity again just before it replaces or removes it, and creates a new file
  with a link that fails if one appeared, which narrows the window.
- The handle on the policy folder follows a link at that folder, and opening it blocks if a named pipe
  has been put in its place. Both need write access to that folder's parent, which is root's. Read from
  the code, not run.
- `blackbird hats policy remove` leaves `/Library/Managed Preferences` in place, even when `blackbird hats policy install`
  created it. Recording that hats created the folder would need a second marker line, which was not
  judged worth the added mechanism.

What `uninstall` reaches:

- `uninstall` removes only what `apply` recorded. When `launch` is used first, with `apply` never run,
  `launch` creates the profiles root, hat folders and markers itself; they are not in the install record,
  so `uninstall` leaves them, and `prove` then fails `install-record`. Run `apply` before the first
  `launch` if you want `uninstall` to reach them. Read from the code, not run.

Known weaknesses in deletion and in reading files (each is open):

- A program running as you can act between a check and the action that follows it. For the markers and
  folders that `uninstall` removes, and for the install record, the windows are described in the sections
  above ([`blackbird hats apply`](#blackbird-hats-apply), [`blackbird hats uninstall`](#blackbird-hats-uninstall)) with the figures measured on a loaded host. The same shape remains in three more places (the last one concerns a file that is left, not deleted): the error
  paths that write a marker or adopt a legacy marker, the unlink of a marker in `uninstall`, and the
  temporary file `uninstall` writes when it replaces the install record. That file is never removed by name: if the write fails it is left beside the record (`install-record.json.tmp-` and a random suffix), so a file another program put at that name is not removed. Deleting a throwaway profile at
  launch acts on the folder that was checked: it is first renamed to a temporary name (`.hats-del-` and
  a random suffix), then emptied through an open handle. A run killed between the rename and the end
  leaves that folder, with its data, under the temporary name. A later throwaway launch finishes the
  deletion only if the folder still verifies as this installation's throwaway profile, or is empty, and
  leaves any other in place. An empty folder put
  at the temporary name by another program is removed (10 of 300 attempts by a program aiming at it,
  without a forced pause). If another program swaps a folder in at that temporary name during the purge, the purge reports success and the emptied, checked folder stays under the other name.
- The configuration loader refuses a path that is not a regular file, and checks again after opening it
  without blocking, so a named pipe at that path is refused and not waited on. Marker reads open without blocking and check
  the type of what was opened, so a pipe swapped in between the check and the open is refused instead of
  waited on (a test forces that swap at the seam; it is not a measurement of how often a real race lands).
- A hat counts as in use when a running browser's command line names its folder, or when Chrome's lock file
  in the folder names a live process. A hat whose name merely begins with another's (`scratch2` for `scratch`)
  no longer counts as that hat. When hats cannot tell (the process table or the lock file cannot be read), the throwaway hat is taken to be
  in use and opens without being emptied. `launch` says so on stderr, with the reason. Tested with a stand-in
  process table; not run against a real one.
- The walk over folders that no hat declares is slow when there are thousands.
- Names are folded, not normalised: see `prove` above for the one case this leaves.
- `doctor` repeats the `prove` lines that quote a path found inside a throwaway hat's folder, escaped. A
  declared hat folder beyond the first 2,000 entries of the profiles root is not described in the second
  section. A hard link under hats' own agent prefix that points at a foreign file is read into memory and
  nothing from it is printed.
- Marker removal states "marker put back, folder kept" when a different folder now sits at the name.

