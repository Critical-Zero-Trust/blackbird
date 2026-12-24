# Maintenance policy

Maintained by one person. This policy says what to expect so that expectations are the same for everyone.

## Supported

| Item | Supported | Notes |
|---|---|---|
| Operating systems | The latest macOS release only | Set for the first release |
| Browsers or other upstream software | Chrome, stable channel only | Set for the first release. A workflow in this repository runs the proof against Chrome's beta channel; see Checks against new upstream releases |
| Architectures | arm64 (Apple silicon) | |
| Versions of this project | The latest release | Older releases receive no fixes |

During the 0.x preview, interfaces may change between minor versions. The README and `CHANGELOG.md` say
what changed. This version has no `migrate` command: a configuration with an older schema version is
refused with a message that says what to change. From 1.0 the configuration schema and the command line
are under a compatibility promise.

The program is `blackbird`, and hats is its first word: the command line is `blackbird hats <command>`, where the word in angle brackets is a hats command.

## Response expectations

| Kind of report | What to expect |
|---|---|
| Vulnerability, high or critical | Target of 7 days to fix |
| Vulnerability, medium | Target of 15 days to fix |
| Vulnerability, low | Target of 30 days to fix |
| Bug on a supported platform with steps to reproduce | Triage within 30 days |
| Breakage after an upstream update | Pinned in the limits of `hats/docs/reference/behaviour.md` when found, then fixed in a later release |
| Question | Answered when time allows; the documentation is the first resort |

These are targets from one maintainer, not commitments or a service level: the maintainer works to them. The day
counts are targets to fix.

## What will be declined

- Platforms and versions not listed above
- Features that would send data off the machine, add telemetry, or do not serve the program's purpose
- Support for a browser other than Chrome, and for hat classes other than `durable` and `throwaway`
- Changes that make `hats` delete anything beyond a throwaway hat's own folder at launch, the markers
  and empty folders that `blackbird hats apply` created, and the one hat a user names to `blackbird hats remove`
- Support for another tool's copy of the machine-wide policy file, and any change that lets `blackbird hats policy
  install` overwrite a file that has no owner line or another owner's line
- Requests for help using the project in a way that breaks the rules of an organisation the user belongs to

## Checks against new upstream releases

The workflow `.github/workflows/canary.yml` is set to run the proof program (the `proof` folder inside `hats/`) every night, and on request, on a macOS runner, against Chrome's beta channel. The proof sets a cookie and a local storage item in one hat. It then checks that another hat does not see them, that a throwaway hat launched again does not keep them, and that a durable hat launched again does. It also checks, from the process table, that each hat runs with a folder of its own. Each check is paired with a control that breaks the property on purpose, and a property counts as proven only when its control fails. A run that does not prove every property fails, and its evidence files, when the run got far enough to write any, stay as a build artifact for 30 days. The workflow opens no issue.

No check runs the proof against a macOS release that the runner does not have yet.

The proof program is separate from `blackbird`: nothing imports it, and neither `install.sh` nor the Homebrew recipe builds or installs it. It serves a few pages on the loopback address of the machine for the length of one run. `blackbird hats` itself makes no outgoing connection.

The schedule runs in this repository, and its runs are listed on the repository's Actions page.

## Retirement

If the project stops being maintained, the repository is archived with a notice and a pointer. It is not
deleted. Published versions stay available under their licence.
