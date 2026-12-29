# blackbird_hats: upgrade, back up and uninstall

Commands are written with the program name first, as in `blackbird hats plan`. A block marked **Works today.** runs in the source. A block marked **Planned.** is not built, or has not been run as written; it is a label, not a promise to build it. There is one exception in this release: a block that names this repository or its release keeps the **Planned.** label even where a scripted run has used it, as does a step that has been run only in part against the real release; the text beside it says what was run. A word in angle brackets, such as `<new path>` or `<path>`, stands for a value that you choose or that the program prints.

## Upgrade

To move to a new version by hand, fetch the new source from the repository, run `./install.sh` again or rebuild and install as in the [Quickstart](quickstart.md), then run `blackbird hats prove`. Update by the same route you installed with: if you installed with `--bin DIR`, give the same `--bin DIR` to `./install.sh` again. A different route can leave two copies of the program, and the old one may be the one that runs. The installer keeps the program it replaces as `blackbird.previous`. The configuration schema is version 2.

**Planned.** A program that `./install.sh` installed updates with `blackbird hats update`: it runs the update script that `./install.sh` put next to the program, which reads the latest release from GitHub, refuses it unless GitHub marks it immutable and the archive matches GitHub's SHA-256 digest, runs the release's `./install.sh`, keeps the old program as `blackbird.previous` and runs `blackbird hats prove`, putting the old program back if prove fails. It was run in tests against a stand-in release page. On 28 December 2026 it was run once against the real one with the latest version installed, and changed nothing; replacing an older version has not been run against the real page. An install made by version 0.1.0 has no update script and is updated by hand once. A Homebrew install updates with `brew update`, then `brew upgrade blackbird`. See [the guide](guide.md#update).

The upgrade from version 0.1.0 is not tested in this release. The test that takes a fresh copy of the source, rebuilds and reinstalls shows that after doing so `plan` works, the configuration is unchanged and a durable hat's state is still there after a launch; it ran against the same version, not an older one. The upgrade scenario and the upgrade journey (below) put this version over an older build of the same source with a lower version number (0.0.9), made by changing the number only; it is not the 0.1.0 release. Both builds use the folder `~/Library/Application Support/blackbird/hats`.

### A version 1 configuration

"Version 1" is the format of a configuration file with `schema_version: 1` and of ownership markers written before installation ids existed. Nothing in this version writes it. hats refuses such a file or marker instead of guessing what it meant.

A configuration with `schema_version: 1` is refused with a message that says what to add: set `schema_version: 2` and add an `installation_id` line. Run `blackbird hats init --config <new path>` to see one generated. There is no `migrate` command in this version.

Markers written before installation ids (version 1) are accepted only by `blackbird hats launch --adopt-legacy-markers`, which rewrites them. `apply` never adopts a version 1 marker.

### If you lost your configuration

The installation id ties your profiles to this installation. If you lost the file and ran `blackbird hats init` again, set `installation_id` in the configuration to the value of the `installation` field in the root marker of your existing profiles root (the `.hats-root.json` file; the field is called `installation` there, not `installation_id`) to use that root again. If that root is not the default one that `init` writes as `profiles_root`, set `profiles_root` to its folder too: the new configuration names the default folder. This procedure is not run by any test. If the install record, which lives beside the configuration, was lost too, `blackbird hats uninstall` will not reach the folders made before; delete them yourself if you want them gone. In that case `blackbird hats prove` reports `install-record` as FAIL (`does not list what is on disk and is this installation's`) and keeps doing so: `apply` writes a record that lists nothing for those folders, and no command repairs it. Everything else keeps working.

## Back up and restore

Back up `~/Library/Application Support/blackbird/hats`, which holds `config.yaml`, `install-record.json` and the `profiles` folder. The [guide](guide.md#back-up-and-restore) has a backup block and a restore block that you run by hand, and the Time Machine cautions: Chrome should be closed for a consistent copy, a backup can keep a throwaway hat's data after hats emptied it, and a fixed-path exclusion is what keeps a throwaway hat's folder out of Time Machine, because hats deletes and recreates that folder.

The markers hold the tool, version, installation id, kind, hat name and class, and no path, inode or machine name, so a copy put back with the same configuration passes the ownership checks. The install record holds absolute paths, so a different home folder or profiles folder breaks `blackbird hats uninstall`'s reach. Chrome encrypts sign-ins and saved passwords with a key in the login Keychain, so they don't move to another Mac. Never run two copies against one set of folders.

## Uninstall

**Works today.** Run it in Terminal.

```text
blackbird hats uninstall --dry-run
blackbird hats uninstall
```

`launch` writes the hat's display name into the browser's own `Local State` and `Default/Preferences` files in the hat's folder, so after any launch that hat's folder holds content and `uninstall` keeps it, with its marker. `uninstall` removes only what `apply` recorded, and only after checking each entry again: this installation's markers, and hat folders and a root that hold nothing else. It never removes profile data: a folder with content is kept, named in the output as `kept`, with its marker in place. It refuses to run as root and never follows a link. `--dry-run` writes and removes nothing. It is idempotent: with no record it says there is nothing to do and exits 0.

**Planned.** A Homebrew install is removed with `brew uninstall blackbird`; see [Uninstall](guide.md#uninstall) for the steps it does not cover.

![The output of blackbird hats uninstall, saved to a file by the test run](screenshots/j9-01-uninstall-output.png)

`uninstall` leaves the configuration file. While it is there, `blackbird hats launch` would create the profiles root, hat folders and markers again, outside the install record. To stop using hats, delete the configuration file as well. If you want any hat's data deleted, first run `blackbird hats remove` for each such hat (see [Remove one hat's data](#remove-one-hats-data) below), because `remove` needs the configuration. A launch with no configuration stops with `no configuration at <path>; run: blackbird hats init` and nothing opens.

![A launch attempt after uninstall and deleting the configuration](screenshots/j9-02-launch-after-uninstall.png)

What is yours to delete afterwards: the configuration file, the install record (`install-record.json`, beside the configuration, which stays while any folder is kept), the profile data and the `blackbird` program itself (`./install.sh --uninstall`, run from the source folder, removes the program, its `.previous` copy and the one line it added to a shell start-up file (and, if the installer had ended that file's last line, takes the added newline away again), leaves the folders the install made (such as `~/.local/bin`), says so and leaves the marked line if it cannot write the start-up file, and leaves your hats and configuration alone. If you installed with `--bin DIR`, give the same `--bin DIR` to `--uninstall`: without it the script looks in `~/.local/bin`. It removes a `blackbird` program that is there, or prints "No program found in" that folder if there is none; either way the program in DIR stays, and the script still removes the one line it added to the start-up file, so a `PATH` entry that line made for DIR is gone. Its closing message says the program is gone whatever it found, which is not true of the program in DIR. It exits 0.), including the root-owned copy in `/usr/local/libexec/blackbird` if you made one for the policy. `uninstall` never touches the machine-wide policy. If you installed it, remove it first, as root, with `blackbird hats policy remove` (see [Policy](policy.md)), and only then delete the configuration, because `policy remove` takes the owner from the configuration.

If `launch` created your folders before `apply` ran, `uninstall` does not reach them. Run `apply` before the first `launch` if you want `uninstall` to remove them.

## Remove one hat's data

`uninstall` never removes profile data. To delete the data of one hat, close that hat's browser and run:

**Works today.** Run it in Terminal.

```text
blackbird hats remove everyday --dry-run
blackbird hats remove everyday
```

![The output of blackbird hats remove, saved to a file by the test run](screenshots/j6-02-remove-output.png)

It checks the hat again (this installation's marker, no running browser, nothing nested), asks you to type the hat's name, and then deletes the hat's folder and marker, and nothing else. `--yes` skips the question; without a terminal and without `--yes` it refuses; `--dry-run` shows what would be removed and changes nothing. For a throwaway hat it deletes the data the hat's last session left, which otherwise stays until the hat is opened again; if the folder holds only its marker it says there is nothing to remove. It refuses a hat whose browser is running (a lock file whose process is gone, left by a browser that crashed, is not a running browser), and a folder it does not own, and it refuses as root. Other hats, the profiles root and files outside the hat's folder are not touched.

Remove and uninstall differ in what they remove. `uninstall` removes the markers and empty folders `apply` made and keeps every folder that holds data. `remove` removes one hat's data and leaves the rest of the installation, the install record (minus that hat's two entries) and the configuration in place. `remove` does not edit the configuration file: the hat stays configured, and the next `blackbird hats launch` of it starts with an empty profile. To drop the hat for good, delete its entry from the configuration yourself after removing its data. If it is your `default_hat`, choose another default first (`blackbird hats edit NAME --default`). In scripted journeys in real Chrome on a clean macOS guest (see [What has been tested](guide.md#what-has-been-tested)), the hat's data was gone, the relaunched hat was signed out with no bookmark, and the other hat's data was untouched (checks `j6-remove-deletes-hat-data`, `j6-remove-relaunch-starts-signed-out`, `j6-remove-relaunch-has-no-bookmark`, `j6-remove-leaves-sibling-hat`).

![The durable hat after the relaunch that follows blackbird hats remove: signed out, no bookmark](screenshots/j6-03-relaunch-after-remove.png)

## After an upgrade, check

Launch the durable hat and then the second hat, as in the Quickstart. The same results are expected as before the upgrade. The scripted upgrade check shows, with a stand-in browser, that a durable hat's planted state is still there and the configuration is unchanged; what real Chrome shows after an upgrade (the durable hat still signed in with its bookmark, the second hat still separate) is shown in scripted journeys in real Chrome on a clean macOS guest, with this version put over an older build of the same source with a lower version number (see [What has been tested](guide.md#what-has-been-tested); checks `j7-still-signed-in-after-upgrade`, `j7-bookmark-present-after-upgrade`, `j7-second-hat-still-separate`).

![The durable hat after an upgrade: still signed in, bookmark star filled](screenshots/j7-01-after-upgrade-durable.png)

![The second hat after an upgrade: still separate, not signed in](screenshots/j7-02-after-upgrade-separate.png)
