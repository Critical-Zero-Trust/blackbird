# Troubleshooting

Every command on this page is written `blackbird hats <command>`, and it runs today when you build the `blackbird` program from the source tree. A word in angle brackets, such as `<name>` or `<path>`, stands for a value that you choose or that the program prints.

Each entry starts with the message or check name that `blackbird hats prove`, `blackbird hats doctor` or another command prints. `prove` prints one line per check, in this order: `config`, `start-page`, `install-record`, `root-folder`, `root-marker`, `hat-folders`, `hat-markers`, `proxy-file`, `policy`, `browser`. A line is `pass`, `FAIL` (a finding) or `not checked` (it could not be looked at; never shown as a pass). The last line counts them. `prove` exits 0 only if every check passes. `doctor` repeats the same checks and then lists what it can see that is not this installation's; those extra lines never change its exit code.

When `config` fails, every later check is `not checked` and says so: fix the configuration first.

## Reading prove and doctor output

Each `prove` check has a test in the program's own test suite that plants the fault and expects the named failure.

### config FAIL

The configuration could not be loaded or is not valid. The line carries the path and every problem found. Common ones:

- `schema_version 1 has no installation_id; set schema_version: 2 and add an installation_id line (run blackbird hats init --config <new path> to see one generated)`: a version 1 file. See [examples/refused/schema-1.yaml](examples/refused/schema-1.yaml) and [Upgrade and uninstall](upgrade-and-uninstall.md).
- A message that names a key (for example `bogus_key`): the file has a key the program does not know. Unknown keys are errors. See [examples/refused/unknown-key.yaml](examples/refused/unknown-key.yaml).
- `profiles_root must not be the home directory`: see [examples/refused/root-is-home.yaml](examples/refused/root-is-home.yaml) and "A refusal of the profiles root" below.
- `class must be exactly "durable" or "throwaway"`, `default_hat "x" is not one of the declared hats`, and `--user-data-dir is set by the launcher from the hat; it cannot be overridden`: see [examples/refused/](examples/refused/bad-class.yaml).
- `not a regular file (it is ...); it was not opened` (`prove` and `doctor` look at the path first and never open it, so it cannot make them wait): the configuration path is a folder, pipe or device. Point `--config` at a file.

### start-page FAIL

`start_page is hats but no hat is durable, so no hat can open the hats page (add one: blackbird hats add NAME --class durable)`: the start page is `hats`, which a durable hat opens on, and the configuration has no durable hat. Add a durable hat, or run `blackbird hats start-page browser`. The check passes with `browser: a hat opens on Chrome's own page` or `hats: a durable hat opened without --url opens the hats page`.

### install-record FAIL

- `there is no install record at <path> (blackbird hats apply writes it)`: run `blackbird hats apply`. Before `apply`, `prove` exits 1 because of this line; it does not mark any other check as depending on the record.
- `... does not list what is on disk and is this installation's; uninstall will not remove it`: something on disk carries this installation's marker but is not in the record. This happens when `launch` created the folders before `apply` ran (or marked the profiles root while the first `apply` was making it), and after recovering from a lost configuration (see [Upgrade and uninstall](upgrade-and-uninstall.md)), where it cannot be cleared. `uninstall` removes only what the record lists.
- `a folder in the profiles root has the name of a declared or recorded hat folder except for letters' case`: hats makes no such name (the check also catches the Kelvin sign, the long s, sharp s for `ss`, the f-ligatures and capitals in the `hat-` prefix). Rename or move that folder.
- `cannot tell whether these folders in the profiles root are this installation's ... is a named pipe, not a regular file; it was not opened` (a device, link or folder likewise): an undeclared folder holds something named like a hats marker that is not a file. `prove` reports `not checked` and exits 1. Remove or move that entry.
- `... cannot be used: ...`: the record belongs to another installation, or to another root. Remove the record only if you know it is stale.

### root-folder FAIL

- `<root> is absent (blackbird hats apply creates it)`: run `blackbird hats apply`.
- `... is a symbolic link (never followed)` or `... is not a folder`: the profiles root path is not a plain folder. Choose another `profiles_root`.

### root-marker FAIL

- `the profiles root is ... and carries no ownership marker (blackbird hats apply writes it)`: the folder exists without a marker. If it is empty, `blackbird hats apply` marks it. If it holds anything, hats refuses it and nothing in it is touched: choose a new or empty folder.
- `... its marker belongs to another installation ...`: the marker carries another installation id. Either this is not your root, or the `installation_id` in your configuration changed. Restore the original id (see [Concepts](concepts.md)).
- `... carries a version 1 marker ... accepted only by the explicit adoption step (blackbird hats launch --adopt-legacy-markers)`: the folder was made by an earlier version. Run `blackbird hats launch HAT --adopt-legacy-markers` once for each hat; it rewrites the profiles folder's marker and the marker of the hat it opens (the other hats' markers stay version 1 until you do the same for them). Each run also opens Chrome in that hat, and a throwaway hat is emptied first, as at every launch.

### hat-folders FAIL

`hat "<name>": <folder> is absent`, `is a symbolic link (never followed)` or `is not a folder`. Run `blackbird hats apply` for an absent folder. For a link or a file, move it aside.

### hat-markers FAIL

- `hat "<name>": the folder is ... and carries no ownership marker (blackbird hats apply writes it)`: the folder exists but has no marker. If it is empty, `blackbird hats apply` marks it.
- `... (no ownership marker); it will not be deleted or used. Move it aside or rename the hat`, in a refusal that begins `profile directory for hat "<name>"`: the folder holds data hats did not create. hats never marks a folder that holds data.
- `... carries a marker for a different hat`: the marker names another hat.

### proxy-file

`pass` with `no proxy file is present` is the normal state: no command writes a proxy file in this version. `FAIL` with `differs from what the current configuration renders (stale; it must be written again)` or `is present although the configuration has no proxy: section` (hats leaves such a file for you to remove) means a file named `proxy.pac` beside the configuration, with this installation's header, no longer matches the configuration.

### policy

- `pass`, `no machine-wide policy file (it is optional; blackbird hats policy install writes it)`: the normal state.
- `pass`, `present, marked as owned by hats:<id> (this installation)`: the policy is installed and is yours.
- `FAIL`, `present, ...` with the words `would refuse to overwrite or remove it`: a policy file exists that has no owner line or another owner's line, or a marker that cannot be read; a link, a folder or a file over 1 MiB at that path gives the same FAIL. hats leaves it alone. In `doctor` a readable file of this kind is listed under "seen elsewhere" and does not make the exit 1. See [Policy](policy.md).
- `not checked`, `the machine-wide policy path exists only on macOS`: on another platform this line does not by itself make the exit 1.
- `not checked`, `cannot be read: ...`: a permissions or file problem; the exit is 1.

### browser FAIL

`browser binary_path "<path>": ...`: `browser.binary_path` is missing, a folder or not executable. hats never falls back to another browser. With no `binary_path` it searches the standard Chrome locations and, if it finds none, prints every path it tried. Install Chrome, or set `binary_path` to the Chrome program.

### doctor: seen elsewhere

`doctor` has three sections. The first is the checks of `prove`, line for line. The second, "the hats page and editing", only looks: how many hats pages are running, whether an opener folder of a hats page is left in the temporary folder, and whether files of an interrupted edit are beside the configuration; none of it changes the exit code. The third, "seen elsewhere", describes things that are not this installation's: a policy file (by its number of keys and whether it sets the two keys that act on every profile's data), launch agent files that carry hats' own label prefix (counted by kind; this version writes none), and markers of other installations or older versions in the profiles root (counted by kind). It names none of them and changes none of them. The closing line says `no other item(s) seen` when there are none.

## Refusals by other commands

### A refusal of the profiles root

`blackbird hats launch: profiles_root <path> exists, is not empty and is not a directory this tool created; refusing to use it`, and the `apply` equivalent, which ends `nothing was written`. The folder holds something and has no hats marker. Choose a new or empty folder for `profiles_root`. Nothing in the refused folder was read as hats' own, written to or deleted.

`profiles_root must not be the home directory`, `... a parent of the home directory`, or a path inside another application's data folder: choose a dedicated subfolder, such as the default.

### no configuration

`blackbird hats plan` and `blackbird hats launch` print `no configuration at <path>; run: blackbird hats init`; `blackbird hats status` prints `valid: no (file not found; run: blackbird hats init)`. The file is absent at the default path or at the `--config` path. Run `blackbird hats init` (add `--config PATH` for another path).

### unknown hat

`blackbird hats launch: unknown hat "<name>"; configured hats: a, b`. The name is not in the configuration. No browser started and nothing was deleted.

### refusing to run as root

`blackbird hats launch: refusing to run as root`, and the same message from `plan`, `status`, `apply`, `uninstall`, `remove`, `setup`, `add`, `edit`, `home`, `update` and `start-page` with a value. Run them as your own user. Only `blackbird hats policy install` and `blackbird hats policy remove` need root.

### launch: a throwaway profile that will not be deleted

`profile directory for hat "<name>" contains another profiles root or profile (<path>); not deleting it. Move that directory out of the profile`: something inside the throwaway folder carries a hats marker, so hats deletes nothing. Move the marked folder out.

If a run was killed while a throwaway profile was being emptied, a folder named `.hats-del-` followed by random characters is left in the profiles root, with the data that was in it. The next launch of a throwaway hat tries to finish the deletion. A folder that no longer verifies as this installation's throwaway profile is left in place; delete it yourself if you no longer need it.

### usage errors (exit 2)

`blackbird hats launch: --url must be an http or https URL`, `unexpected argument`, `expected at most one hat name`, and `blackbird hats policy: expected install or remove` all exit 2. The `--url` message is printed alone; the others are followed by the usage text.

### uninstall: kept and REFUSED

`kept` means the folder was left: it holds your data (its marker stays), or it existed before `apply` (only the marker `apply` wrote was removed). That is normal for a hat you have used, and the exit is 0. `REFUSED` means an entry failed a check and was left; the exit is 1 and nothing else is removed because of it. The output says how to finish when a run was interrupted: run `blackbird hats apply`, which marks the empty folder again, then `blackbird hats uninstall`.

### The configuration is not a regular file

`configuration <path> is not a regular file (a named pipe, socket, device or directory is refused)`: the configuration path names something other than a file. Point `--config` at a file, or replace what is there.

## If none of these match

Run `blackbird hats doctor` and keep its output. It prints no text taken from foreign files, only counts and descriptions. It does print paths, including the home folder, and a home folder path usually contains your account name, so read the output before you attach it to a report. Do not remove files by hand inside the profiles root unless you know they are yours: a marker is what lets hats tell its own folders from yours.
