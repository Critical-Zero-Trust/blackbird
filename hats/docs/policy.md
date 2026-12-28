# blackbird_hats policy: the optional machine-wide Chrome policy

Every command on this page is written `blackbird hats <command>`, and it runs today when you build the `blackbird` program from the source tree. A word in angle brackets, such as `<name>` or `<path>`, stands for a value that you choose or that the program prints. See the [guide](guide.md) for the install routes.

Nothing in hats writes the machine-wide Chrome policy unless you run `blackbird hats policy install`. It is a separate step, it needs administrator rights, and no other hats command writes it. `blackbird hats apply`, `launch` and `uninstall` never do.

One scripted scenario has run the root-only steps in a clean macOS guest (one guest, one run; see [What has been tested](guide.md#what-has-been-tested)). It ran as the root user, not through `sudo`: it copied the built program to a root-owned folder, ran `blackbird hats policy install` as an ordinary user (it exited with an error), ran `blackbird hats policy install --dry-run` (it exited 0), ran `blackbird hats policy install` as root, and then showed that the file carried the immutable flag, that `defaults` read `BrowserSignin` as 0, that the file held an owner line beginning `hats:`, and that `blackbird hats doctor` reported the file as this installation's. It then ran `blackbird hats policy remove` as root and showed that the file was gone. No other root-only step on this page has been run: the `sudo` lines themselves, the `ls -ld` check of the folders, the hand removal, the recovery from a lost configuration, and a file delivered by another tool. Those lines are written from the code and from `install(1)`. The owner and mode of the installed file (`root:wheel`, 0644) are read from the code; the scenario did not check them.

## Why you might want it

- It stops Chrome sign-in for every profile on the Mac, and stops Sync everywhere. A hat that hats launches already has Sync off; the policy is what covers your ordinary Chrome profiles.
- It stops Chrome from saving passwords.
- It blocks websites from reading and writing files on your Mac through Chrome's file access feature.
- Chrome's own settings can't turn these off. Removing the policy file is the way back.

## Why you might not

- It changes your ordinary Chrome too. Every Chrome profile on the Mac reads the file, not only your hats.
- The separation of hats does not depend on it. Each hat has its own profile folder, cookies and history without the policy.

## Rolling back, in short

Yes, you can roll it back. Check whose file it is, then remove it as root with `blackbird hats policy remove`; the steps are in [Opting out](#opting-out). Do it before you delete your configuration, because the command takes the owner from it. Then fully quit and reopen Chrome. With the file gone Chrome stops forcing these settings. Removing the file does not sign you back in to Chrome: the policy signed every profile out, so you sign in again. That sequence of effects after a removal has not been tested.

## What it does to your browser

The file `/Library/Managed Preferences/com.google.Chrome.plist` is read by every Chrome profile on the Mac, not only by your hats. What it sets applies to your ordinary browsing too, for as long as the file is installed.

- Sign-in is disabled for every Chrome profile on the Mac, and Sync stops. The file sets `BrowserSignin` to 0. Chromium's definition of that policy says that with value 0 browser-level features such as Chrome Sync cannot be used, and that on macOS profiles are signed out the next time they run Chrome (<https://chromium.googlesource.com/chromium/src/+/main/components/policy/resources/templates/policy_definitions/Miscellaneous/BrowserSignin.yaml>, read 2026-12-09).
- The download folder (`DownloadDirectory`, written literally as `~/Downloads`; it was not tested whether Chrome expands the `~`) and the WebRTC setting (`WebRtcIPHandling`, `disable_non_proxied_udp`) are set for every profile.
- Chrome's password manager is turned off (`PasswordManagerEnabled` false) and web pages' file system read and write access is blocked (the two `DefaultFileSystem...GuardSetting` keys, 2) in every profile.
- The file is made immutable (`uchg`) as `root:wheel` 0644. While that flag is set a plain removal of the file fails. `blackbird hats policy remove` clears the flag and removes the file.

The builder never writes `ForceEphemeralProfiles` or `ClearBrowsingDataOnExitList`, the two Chrome keys that delete profile data; a throwaway hat is kept clean by the purge at launch instead. `blackbird hats plan` and `blackbird hats policy install` print part of this list before anything is written.

hats writes neither `HomepageLocation` nor `NewTabPageLocation`: the keys are left out when they have no value, and hats gives them none. hats writes `SyncDisabled` as false and `BrowserSignin` as 0 in every policy file (a test compares the whole generated text, and the scenario above read `BrowserSignin` from the installed file). With `SyncDisabled` false, what Sync does under `BrowserSignin` 0 follows Chrome's own definition of that key, and no test checked it. Separately, every hat is started with Chrome's `--disable-sync` flag.

![Chrome's policy page listing the installed policy](screenshots/j8-01-policy-page.png)

The notice at the top of that page, that this instance of Chrome is running with command line flags manually set, is Chrome's own. It lists the flags this launch was given (including `user-data-dir`, the hat's folder); it is not part of the policy.

![The password manager switched off by the installed policy](screenshots/j8-02-blocked-action.png)

## Every key hats writes

For a configuration written by `blackbird hats init`, each setting takes the builder's default.

| Policy key | What hats writes |
|---|---|
| `AutoLaunchProtocolsFromOrigins` | an empty list |
| `AutoSelectCertificateForUrls` | not written (only when a certificate issuer and URL patterns are set; hats sets none) |
| `BuiltInDnsClientEnabled` | false |
| `BrowserSignin` | 0 |
| `DefaultFileSystemReadGuardSetting` | 2 (block) |
| `DefaultFileSystemWriteGuardSetting` | 2 (block) |
| `DownloadDirectory` | the text `~/Downloads`, written literally (not tested whether Chrome expands the `~`) |
| `DnsOverHttpsMode` | `off` |
| `DnsOverHttpsTemplates` | not written |
| `ExtensionInstallBlocklist` | an empty list |
| `ExtensionInstallAllowlist` | an empty list |
| `HomepageLocation` | not written (only when a home page address is set; hats sets none) |
| `ImportEnterpriseRoots` | false |
| `NewTabPageLocation` | not written (only when a new-tab address is set; hats sets none) |
| `PasswordManagerEnabled` | false |
| `ProxySettings` | not written (only when a proxy address is set; hats sets none) |
| `SyncDisabled` | false |
| `WebRtcIPHandling` | `disable_non_proxied_udp` |

`DnsOverHttpsMode` at `off` turns off Chrome's secure DNS in every Chrome profile on the Mac, and `BuiltInDnsClientEnabled` at false makes Chrome use the Mac's own DNS resolver. Unless that resolver uses encryption, your network or internet provider can see the names of the sites you look up. Neither effect was tested.

## Opting in

The `sudo` lines run the `blackbird` program as root. If that program is in a folder your own account can write, such as `$HOME/bin`, any program running as your user can replace it and gain root the next time you run the `sudo` line (a recent `sudo` password may still be cached). So copy the program you just built to a place only root can write, and run that copy. The copy narrows the window and does not close it: the program you copy, and the toolchain that built it, are in folders your account can write.

First look at what would happen. The dry run needs no administrator rights and says whether a real install would be refused:

```text
blackbird hats policy install --dry-run
```

Then the lines below. A scripted scenario ran the two `install` lines and the `policy install` line as root in a guest, without `sudo` and with the configuration path written out; no test runs the `sudo` form or the `ls -ld` line:

```text
sudo install -d -o root -g wheel -m 0755 /usr/local/libexec/blackbird
sudo install -o root -g wheel -m 0755 blackbird /usr/local/libexec/blackbird/blackbird
ls -ld /usr /usr/local /usr/local/libexec /usr/local/libexec/blackbird
sudo env HOME="$HOME" /usr/local/libexec/blackbird/blackbird hats policy install --config "$HOME/Library/Application Support/blackbird/hats/config.yaml"
```

Run the `install` lines from the folder that holds the `blackbird` file you built, straight after the build. `./install.sh` does not leave a `blackbird` file in the source folder: it installs into `~/.local/bin`, so with it build once more by hand (as in the guide) in the source folder, or put `~/.local/bin/blackbird` in place of `blackbird` in the second line, knowing that this is a file your own account can write. Read each line of the `ls` output as `drwxr-xr-x  3 root  wheel ...`: the first column is the mode, then the owner, then the group. Every folder must be owned by `root`, and the last six characters of the mode (what the group and everyone else may do) must not contain a `w`: `drwxr-xr-x` passes, `drwxrwxr-x` does not. If one folder fails either test, choose another path. The configuration file stays in your home and is read by the root process; a program running as your user can edit it, which changes the owner name root uses.

**Planned.** With a Homebrew install, the program Homebrew installs belongs to your account, so it is the same case as `$HOME/bin`: never run it with `sudo` directly. In the test, the program and every folder from it up to Homebrew's prefix were owned by the test account, and `/opt/homebrew/bin/blackbird` is a link to it. Make the root-owned copy from it, and run the copy. `install` follows the link, so the copy is the program itself:

```text
sudo install -d -o root -g wheel -m 0755 /usr/local/libexec/blackbird
sudo install -o root -g wheel -m 0755 "$(brew --prefix)/bin/blackbird" /usr/local/libexec/blackbird/blackbird
ls -ld /usr /usr/local /usr/local/libexec /usr/local/libexec/blackbird
sudo env HOME="$HOME" /usr/local/libexec/blackbird/blackbird hats policy install --config "$HOME/Library/Application Support/blackbird/hats/config.yaml"
```

Read the `ls` output as above. A scripted run did these steps as the root user, without `sudo`, on a guest set up with a local recipe and a local archive: the copy was a regular file with the same SHA-256 as the Homebrew program, it and every folder above it were owned by `root` (owner and mode read; flags and ACLs not), `policy install` from it exited 0 and wrote the owner line, and `policy remove` from it removed the file. The `sudo` form and the `ls -ld` line were not run. Homebrew does not touch the copy: in a test of version 0.2.0, after `brew upgrade` to 0.2.1 the copy was still the old program, byte for byte, and it still ran after `brew uninstall`. Copy again after each upgrade. On an Intel Mac, Homebrew's prefix is `/usr/local`, where your account may own folders; if the `ls` output shows a folder not owned by `root`, choose another path. Intel Macs were not tested. After you remove the policy, delete the copy: it has no further use.

## Ownership: whose file it is

The file carries one owner line, a comment:

```text
<!-- policy-owner: hats:<installation id> -->
```

`blackbird hats policy install` refuses to overwrite a policy file that has no owner line or another owner's line, and `blackbird hats policy remove` removes a file only when it carries this installation's line. A file with no line is taken to belong to another tool that manages the same file. For example, a device-management (MDM) profile can deliver this file; hats has not been tested against a file delivered that way (not tested). That other tool owns the file whenever it is present, and hats leaves it alone: it writes the file only when none is there or the one there carries this installation's line. When no other tool's file is present, hats can write the file, and a tool that owns this file may replace it later. `blackbird hats plan` reports the owner, not a policy URL (hats writes none).

The owner line is a name and not proof of ownership. The file is readable by every user, and `blackbird hats policy remove` takes the name from the configuration it is given, so a configuration naming another installation's id removes that installation's file.

## Opting out

First check whose file it is. Read the owner line:

```text
grep policy-owner "/Library/Managed Preferences/com.google.Chrome.plist"
```

The `grep` and `plan` output below were taken from the code and its tests. The `policy remove` line was run as root in a guest by the scripted scenario described at the top of this page, without `sudo`; the owner check by `grep` and the by-hand removal were not run by any test. The line you expect is `<!-- policy-owner: hats:<32 hexadecimal characters> -->`, and exactly one such line. If `grep` prints two or more `policy-owner` lines, the file is not one hats wrote: hats refuses to remove it, and so should you. Your installation's id is the `installation_id` line of your configuration. With the configuration present, `blackbird hats plan` also prints `state now: present, marked as owned by hats:<id> (this installation)` when the file is yours, and says `another owner` or `no owner marker` when it is not.

**If the file has no `policy-owner` line, or the line names any other id, the file is not yours. Do not remove it with these steps.** It belongs to another tool, or to another account's hats installation on this Mac, and that owner manages it. hats leaves it alone too.

If the line carries your id, remove it. The scripted scenario ran this command as root, without `sudo`; the `sudo` form is not run by any test:

```text
sudo env HOME="$HOME" /usr/local/libexec/blackbird/blackbird hats policy remove --config "$HOME/Library/Application Support/blackbird/hats/config.yaml"
```

`policy remove` leaves the `/Library/Managed Preferences` folder in place. After removal, fully quit and reopen Chrome. Remove the policy before you delete the configuration. `blackbird hats uninstall` never touches the machine-wide policy.

### If the configuration is lost

If the owner line carries your id and the configuration is gone, `policy remove` has no way to know the owner. The code supports one way out: make a new configuration with that installation id, and remove with that. Use it only if that id was your lost installation's (an older copy or backup of the configuration shows it); if you cannot tell, treat the file as not yours. No test runs these steps.

First make the new configuration:

```text
blackbird hats init --config "$HOME/hats-recover.yaml"
```

Then open `$HOME/hats-recover.yaml` and change its `installation_id` to the 32 hexadecimal characters after `hats:` in the `grep` output. Save the file. Only then run the removal; with the id still the one `init` made, the command refuses, because that id is not the file's owner:

```text
sudo env HOME="$HOME" /usr/local/libexec/blackbird/blackbird hats policy remove --config "$HOME/hats-recover.yaml"
```

Alternatively, a user with root can clear the flag and delete the file by hand. These two lines do not check who owns the file, so run them only after the owner check above. No test runs them:

```text
sudo chflags nouchg "/Library/Managed Preferences/com.google.Chrome.plist"
sudo rm "/Library/Managed Preferences/com.google.Chrome.plist"
```

## Limits of the policy step

- Install and remove take an exclusive advisory lock (`flock`) on the policy folder. It binds only programs that take the same lock. Between the check and the change another root writer can still act; hats compares the file's identity again just before it replaces or removes it, and creates a new file with a link that fails if one appeared, which narrows the window.
- After a hard-link placement, a temporary name that cannot be removed is not reported: the install says it succeeded and the file then has two names.
- The handle on the policy folder follows a link at that folder, and opening it blocks if a named pipe has been put in its place. Both need write access to that folder's parent, which is root's. Read from the code, not run.
