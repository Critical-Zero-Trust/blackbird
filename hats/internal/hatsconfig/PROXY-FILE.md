# The proxy file (hats configuration, `proxy:` section)

`hats` can generate a proxy auto-configuration (PAC) file from a short rule list in its
configuration. This package generates the text (`File.ProxyFile`), writes it
(`File.WriteProxyFile`) and compares a file with it. In this version no command writes the file;
`blackbird hats prove` compares one that is present.

```yaml
proxy:
  default: direct              # REQUIRED when the section exists: "direct", or the name of a proxy below
  proxies:
    - name: work
      address: proxy.example.test:3128      # host:port, host a plain name or IPv4 address
  direct:                      # hosts that go straight out
    - localhost
    - "*.intranet.example.test"
  via:                         # hosts that go through a named proxy
    - proxy: work
      hosts: ["*.corp.example.test", "wiki.example.test"]
```

## The default (privacy)

A host that no rule names takes `proxy.default`. It is never guessed: a section without
`default` is rejected with a message, whether or not it names proxies. `default: direct`
means the file answers `DIRECT` for those hosts; `default: <proxy name>` means it answers that
proxy for them. A `PROXY` answer in the file is never followed by `; DIRECT`.

An empty section is rejected too: `proxy: {}`, a bare `proxy:`, `proxy: ~`, or a section whose
`default` and lists are all empty is an error with a message, not the same as leaving the section out.
Leaving the section out generates no file.

## What the file answers, and what it does not (read before wiring it to a browser)

The file answers one question: for a host, which of `DIRECT` or `PROXY host:port` the rules give.
How, or whether, a browser is given the file is not decided here (no command gives it to a browser), and
nothing here promises what the browser does with traffic when it cannot use it. Delivering the file
would have to settle the delivery and the mandatory flag, and test them in a browser.
What follows is from documentation, not tested here:

- Chromium's `net/docs/proxy.md` says that when a proxy file cannot be fetched or loaded, proxy
  resolution silently falls back to `DIRECT`, unless the file is marked mandatory (the policy
  field `ProxyPACMandatory`). With the flag, requests fail instead.
- `file://` addresses for proxy files are reported unsupported in current Chrome (Chromium issue
  839566, cited in Mozilla bug 1532168; Microsoft's Edge policy documentation says the same:
  http, https or ftp only). This package does not tell any caller to use one.
- Chrome sends `localhost`, names below `localhost`, `127.0.0.0/8`, `[::1]`, `169.254.0.0/16` and
  `fe80::/10` direct whatever the proxy file answers. For that reason a rule that sends such a
  host through a proxy is rejected (see below). `default: <proxy name>` therefore means "the file
  answers that proxy for every host no rule names", not that every such host is proxied: the
  addresses above are not.

## What a rule is

- An exact host name (`a.example.test`) matches only that name.
- A suffix rule (`*.example.test`) matches any host below that name and not `example.test`
  itself. This is the only wildcard form; a wildcard before a name that ends in digits is
  refused (it could match part of an address; write addresses as exact rules).
- Case: the host asked about is lower-cased, and rules are written in either case (stored
  lower-case; `A.Example.Test` and `a.example.test` are the same rule).
- Trailing dots: trailing dots on the host asked about are ignored (`a.example.test..` is
  `a.example.test`); a rule that ends in a dot is refused.
- Order of matching: exact rules first, then suffix rules with the longest suffix first, then the
  default. The order of the lists in the configuration does not matter; the same rules always give
  the same bytes.

## What is rejected

Each message names the rule (`proxy.direct[1]`, `proxy.via[0].hosts[2]`, `proxy.proxies[0]`):
an empty host; a scheme, path, query, port, space, control or non-ASCII character, quote,
backslash, semicolon, bracket or any other character outside letters, digits, hyphen and dot;
a trailing, leading or doubled dot; a label over 63 or a host over 253 characters; a wildcard in
any other form; a rule longer than 253 characters (a suffix rule counts its `*.`); a host
that is an address but not four decimal numbers from 0 to 255 without leading zeros (so `127.1`,
`2130706433`, `0x7f000001`, `0177.0.0.1`, `127.0.0.01` and `1.2.3.4.5` are invalid, in `direct` and
`via` alike); a host that a browser sends direct (`localhost`, a name below it, `0.0.0.0`, an address in
`127.0.0.0/8` or `169.254.0.0/16`) listed under `via`: it may be listed under `direct`. This list is
from the browser's documentation (loopback, link-local, `0.0.0.0/32`; IPv6 `::1`, `fe80::/10`, `::`
cannot be written as a rule), not tested here; a proxy name not defined (or `direct` used as a proxy name); a duplicate host, or
one host given two different targets; an address that is not `host:port` with a port of 1-65535.
Nothing is escaped or repaired.

## Writing

`WriteProxyFile(dir)` writes `<dir>/proxy.pac`, `dir` being the hats folder (the folder of the
configuration file and install record). It refuses to run as root and requires an absolute, clean
`dir` that is a real directory with no link in any component of the path. The folder is opened once;
the link check and a check that the path still names the folder that was opened are made against that
handle, and everything after (reading, the temporary file, the rename) goes through the
handle with no link followed. A folder swapped for another or for a link after the open is refused;
a link in the path is refused whether it is the last component or a parent. The file is written to
a temporary file created exclusively and renamed into place, mode 0600.

- One size limit, 256 KiB (`MaxProxyFileBytes`): the generator refuses a rule list whose file would be
  larger, with a message, and an existing file larger than that is not read as this tool's. What the
  tool writes is always something it recognises later.
- An existing `proxy.pac` is replaced only if it is a regular file whose first line is this
  installation's header (`// hats proxy file (version 1) for installation <installation_id>`);
  anything else is left untouched with a message. The header is a convention, not proof: whoever
  can write in the folder can forge it.
- A file with the right text but a mode other than 0600 is rewritten with 0600 and reported as
  `mode restored`, not `unchanged`.
- Nothing is deleted, by this write or any later one. A write that fails or is killed can leave
  a `proxy.pac.tmp-*` file in the folder (emptied through its own handle in most failures, not when closing or renaming the file fails); it is harmless and may be deleted by the user.
- A file swapped in just before the rename is detected and refused (the check compares the file
  itself, its size and its modification time), and so is a foreign file put at the temporary
  name (compared by identity with the file this write created, through its open handle); a swap
  in the instant between those checks and the rename cannot be excluded. Two writes in the same folder at the same moment (the same
  installation twice, say) each succeed or fail with a message that the file changed while it was
  being written; the file is always one complete text, and the write that failed can be repeated.
- Residual: the link check and the check that the path names the opened folder are separate
  steps; a parent folder flipped between a link and the real folder at exactly the right
  instants could pass them. The file is still created only through the handle of the folder that
  was opened, and still never replaces a file without this installation's header. Seen once in
  12,000 attempts in a test run; not excluded.

Whether the generated function behaves as intended inside a browser is not verified here. The unit
tests compare rule lists to exact expected text; one test also evaluates the generated function with
`node` when it is on the PATH (skipped otherwise).
