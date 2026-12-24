# Contributing

This project does not take code from outside contributors. A pull request will be closed with a pointer to this
page.

What helps now:

- **A bug.** Open an issue in this repository with the version (`blackbird version`), the macOS and Chrome
  versions, the exact command, and what happened. Run `blackbird hats doctor` first and paste its output with any
  path you do not want to share removed.
- **A wrong or unclear sentence in the documentation.** Open an issue that quotes the sentence.
- **A security problem.** Do not open a public issue. Follow [SECURITY.md](SECURITY.md).

Before you ask for a feature, read what the project declines in [MAINTENANCE.md](MAINTENANCE.md). One person
maintains it, so replies come when time allows; [MAINTENANCE.md](MAINTENANCE.md) lists what to expect.

The code is in `hats/` and `cmd/blackbird/`. Each section of the documentation has a row in
[hats/docs/CLAIMS.md](hats/docs/CLAIMS.md) that names what supports its claims: a Go test, a file to read, or a check of a
scripted scenario whose script is not published. Some claims have no test: the rows say so, for example "Read from the code"
(no test runs them) or "Not run" (no test or scenario runs them). A change that alters a claim changes its row, and
its test where there is one, in the same commit.
