#!/bin/sh
# install.sh: build blackbird from this folder and install it for the current user.
#
# Run it from the unpacked release folder:  ./install.sh   (see --help)
#
# What it does, in this order, and stops at the first check that fails:
#   1. macOS            this must be macOS
#   2. macOS version    at least the lowest version the Go release supports (see below)
#   3. Go               present, and at least the version in go.mod
#   4. free space       at least 1 GB free
#   5. not root         refuses to run as root; it never uses sudo
#   6. build            CGO_ENABLED=0 GOFIPS140=certified, go build -trimpath, from the folder this script is in
#   7. install          into ~/.local/bin (or --bin DIR); the old program is kept as blackbird.previous
#                       and put back if the new one does not answer "version"; then, next to the program,
#                       the update script (blackbird-update.sh, from update.sh in this folder) and the install
#                       marker (blackbird.install-route: the route and the SHA-256 of the program installed),
#                       which "blackbird hats update" needs
#   8. PATH             only if the folder is not on PATH: shows the exact line and file, asks, adds one marked line
#   9. setup            blackbird hats setup
#
# It downloads nothing itself. The Go tool may fetch the one module this program needs (gopkg.in/yaml.v3)
# if it is not already in your Go module cache; GOTOOLCHAIN=local stops it fetching a Go toolchain.
#
# macOS minimum, from the Go release notes:
#   https://go.dev/doc/go1.26#darwin  "Go 1.26 is the last release that will run on macOS 12 Monterey.
#                                      Go 1.27 will require macOS 13 Ventura or later."
#   https://go.dev/doc/go1.27#darwin  "Go 1.27 requires macOS 13 Ventura or later"
# So the minimum is 12 while go.mod asks for Go 1.26 or lower, and 13 once it asks for Go 1.27 or higher.

set -eu
umask 022

PROG=blackbird
MARK='# blackbird-install-path'
MIN_FREE_KB=1048576

YES=0
NO_PATH=0
NO_SETUP=0
UNINSTALL=0
BIN_ARG=

# State that the cleanup below undoes if the script ends early. None of the installer's own changes is made until a step is
# complete, and each is undone as a unit. (Files that the Go tool keeps for itself, such as its counter files under
# ~/Library/Application Support/go, are not the installer's and are not undone.)
TMPD=
STAGE=
SWAPPED=0
HAD_PREV=0
BIN=
BIN_MADE=
BIN_MADE_TOP=
EDIT_FILE=
EDIT_NEW=0
EDIT_ACTIVE=0

say() { printf '%s\n' "$*"; }
err() { printf 'install.sh: %s\n' "$*" >&2; }
warn() { printf 'install.sh: note: %s\n' "$*" >&2; }
die() { err "$*"; exit 1; }

usage() {
	cat <<USAGE
Usage: ./install.sh [--bin DIR] [--yes] [--no-path] [--no-setup]
       ./install.sh --uninstall [--bin DIR]
       ./install.sh --help

Builds blackbird from this folder with your Go and installs it.

  --bin DIR     install into DIR (default: \$HOME/.local/bin)
  --yes         do not ask: the PATH line is added to your shell start-up file (zsh or bash), and
                setup is run with --yes, so it uses its default start page (browser)
  --no-path     never touch a shell start-up file
  --no-setup    do not run "blackbird hats setup" at the end
  --uninstall   remove the installed program, its .previous copy, the update script and install marker next to it,
                any .blackbird.new.* staging file and the one line this script added to a shell start-up file. Your hats, their data and your configuration are not touched;
                to delete a hat's data, run "blackbird hats remove NAME" first.
  --help        show this text

It needs macOS, Go (the version in go.mod or newer), 1 GB of free space, and a normal user account.
It does not use sudo and downloads nothing itself.
USAGE
}

usage_err() { err "$*"; usage >&2; exit 2; }

rollback() {
	if [ "$SWAPPED" = 1 ]; then
		if [ "$HAD_PREV" = 1 ]; then
			mv -f -- "${BIN:?}/$PROG.previous" "${BIN:?}/$PROG" 2>/dev/null || true
		else
			rm -f -- "${BIN:?}/${PROG:?}" 2>/dev/null || true
		fi
		SWAPPED=0
	fi
	if [ -n "$STAGE" ]; then
		rm -f -- "${STAGE:?}" 2>/dev/null || true
		STAGE=
	fi
	if [ "$EDIT_ACTIVE" = 1 ] && [ -n "$EDIT_FILE" ]; then
		if [ "$EDIT_NEW" = 1 ]; then
			rm -f -- "${EDIT_FILE:?}" 2>/dev/null || true
		elif [ -f "$TMPD/rc.save" ]; then
			cat -- "$TMPD/rc.save" > "$EDIT_FILE" 2>/dev/null || true
		fi
		EDIT_ACTIVE=0
	fi
}

cleanup() {
	_rc=$?
	# A Ctrl-C or a closed terminal signals every process of the group, the `rm` below included. Ignore the signals for the rest of the cleanup
	# (an ignored signal is inherited by the commands started from here), so that the undoing and the removal of the temporary folder run to the end.
	trap '' INT TERM HUP
	trap - EXIT
	if [ "$_rc" -ne 0 ]; then
		rollback
		# remove folders this run created, innermost first, only while empty
		_d=$BIN_MADE
		while [ -n "$_d" ]; do
			rmdir -- "$_d" 2>/dev/null || break
			[ "$_d" = "$BIN_MADE_TOP" ] && break
			_d=$(dirname -- "$_d")
		done
	fi
	if [ -n "$TMPD" ] && [ -d "$TMPD" ]; then
		rm -rf -- "${TMPD:?}"
	fi
	exit "$_rc"
}

trap cleanup EXIT
# The first stop is the one that counts: later ones are ignored, so a second Ctrl-C cannot cut the undoing short.
trap 'trap "" INT TERM HUP; exit 130' INT
trap 'trap "" INT TERM HUP; exit 143' TERM
trap 'trap "" INT TERM HUP; exit 129' HUP

# ---- options

while [ $# -gt 0 ]; do
	case $1 in
		--yes) YES=1 ;;
		--no-path) NO_PATH=1 ;;
		--no-setup) NO_SETUP=1 ;;
		--uninstall) UNINSTALL=1 ;;
		--bin)
			[ $# -ge 2 ] || usage_err "--bin needs a folder"
			BIN_ARG=$2
			shift
			;;
		--bin=*) BIN_ARG=${1#--bin=} ;;
		-h | --help) usage; exit 0 ;;
		*) usage_err "unknown option: $1" ;;
	esac
	shift
done

# ---- the folder to install into

[ -n "${HOME:-}" ] && [ -d "$HOME" ] || die "HOME is not set to an existing folder"
case $HOME in /*) ;; *) die "HOME is not an absolute path" ;; esac

if [ -z "$BIN_ARG" ]; then
	BIN=$HOME/.local/bin
else
	case $BIN_ARG in
		"~") BIN=$HOME ;;
		"~/"*) BIN=$HOME/${BIN_ARG#"~/"} ;;
		/*) BIN=$BIN_ARG ;;
		*) die "--bin needs an absolute folder (starting with / or ~/), not: $BIN_ARG" ;;
	esac
	while :; do
		case $BIN in
			*//*) BIN=$(printf '%s' "$BIN" | sed 's://*:/:g') ;;
			?*/) BIN=${BIN%/} ;;
			*) break ;;
		esac
	done
fi
case $BIN in
	*:*) die "the install folder must not contain a colon (it would break PATH): $BIN" ;;
esac
case $BIN in
	*'
'*) die "the install folder must not contain a line break" ;;
esac
[ "$BIN" != / ] || die "the install folder must not be /"

# ---- helpers

# Follow symbolic links by hand (macOS 12 has no readlink -f).
resolve_link() {
	_f=$1
	_n=0
	while [ -L "$_f" ]; do
		_n=$((_n + 1))
		[ "$_n" -le 20 ] || return 1
		_t=$(readlink "$_f") || return 1
		case $_t in
			/*) _f=$_t ;;
			*) _f=$(dirname -- "$_f")/$_t ;;
		esac
	done
	printf '%s\n' "$_f"
}

# The nearest folder at or above $1 that exists.
existing_ancestor() {
	_p=$1
	while [ ! -d "$_p" ]; do
		_p=$(dirname -- "$_p")
	done
	printf '%s\n' "$_p"
}

# free_kb DIR: free space in 1K blocks
free_kb() {
	df -k "$1" 2>/dev/null | awk 'NR > 1 { v = $4 } END { print v }'
}

# ver_ge A B: dotted numbers, missing parts are 0; true if A >= B
ver_ge() {
	_a1=0 _a2=0 _a3=0 _b1=0 _b2=0 _b3=0
	IFS=. read -r _a1 _a2 _a3 <<EOF2 || true
$1
EOF2
	IFS=. read -r _b1 _b2 _b3 <<EOF3 || true
$2
EOF3
	_a1=${_a1:-0} _a2=${_a2:-0} _a3=${_a3:-0} _b1=${_b1:-0} _b2=${_b2:-0} _b3=${_b3:-0}
	[ "$_a1" -gt "$_b1" ] && return 0
	[ "$_a1" -lt "$_b1" ] && return 1
	[ "$_a2" -gt "$_b2" ] && return 0
	[ "$_a2" -lt "$_b2" ] && return 1
	[ "$_a3" -ge "$_b3" ]
}

path_has_bin() {
	case ":$PATH:" in
		*":$BIN:"*) return 0 ;;
	esac
	return 1
}

# The start-up files this script may have written to, for --uninstall.
startup_candidates() {
	printf '%s\n' "${ZDOTDIR:-$HOME}/.zshrc" "$HOME/.zshrc" "$HOME/.bash_profile" "$HOME/.bash_login" "$HOME/.profile"
}

# The awk function that fingerprints one line: its length and a checksum of its printable ASCII
# characters. A start-up file whose last line has no newline gets one from the installer, and the
# marked line then records this fingerprint of that last line, so --uninstall can tell that the line
# above the marked one is still that line, unedited.
AWK_FP='function fp(s,   i, h, c, t) {
	for (i = 32; i < 127; i++) t = t sprintf("%c", i)
	h = 7
	for (i = 1; i <= length(s); i++) { c = index(t, substr(s, i, 1)); h = (h * 131 + c) % 1000003 }
	return length(s) ":" h
}'

# nl_token FILE: prints " nl=LENGTH:CHECKSUM" of the last line when the file is not empty and its last
# byte is not a newline; prints nothing otherwise.
nl_token() {
	[ -f "$1" ] && [ -s "$1" ] || return 0
	[ -n "$(tail -c 1 -- "$1" 2>/dev/null)" ] || return 0
	LC_ALL=C awk "$AWK_FP"' { last = $0 } END { printf " nl=%s", fp(last) }' "$1" 2>/dev/null || true
}

# Remove the marked line from one start-up file, in place. Without an "nl=" record on the marked line,
# also the one blank line this script put before it. With one, the installer ended the file's last line
# itself: that line's newline is taken away again, but only when the marked line is the last thing in
# the file and the line above it still has the recorded length and checksum. In any doubt the newline
# stays: an extra newline is harmless, a joined line is not.
remove_marked_line() {
	_f=$1
	[ -e "$_f" ] || [ -L "$_f" ] || return 0
	_tgt=$(resolve_link "$_f") || { warn "too many symbolic links: $_f"; return 0; }
	[ -f "$_tgt" ] || return 0
	grep -qF -- "$MARK" "$_tgt" 2>/dev/null || return 0
	if [ ! -w "$_tgt" ]; then
		warn "cannot write to $_tgt; delete the line that contains \"$MARK\" by hand"
		return 0
	fi
	cat -- "$_tgt" > "$TMPD/rc.save" || { warn "cannot read $_tgt; delete the line that contains \"$MARK\" by hand"; return 0; }
	LC_ALL=C awk -v m="$MARK" "$AWK_FP"'
		index($0, m) {
			if (match($0, / nl=[0-9]+:[0-9]+$/)) {
				if (n > 0 && out[n] != "" && substr($0, RSTART + 4) == fp(out[n])) strip = 1
			} else if (n > 0 && out[n] == "") n--
			next
		}
		{ out[++n] = $0; strip = 0 }
		END { for (i = 1; i <= n; i++) printf "%s%s", out[i], (i < n || !strip) ? "\n" : "" }
	' "$TMPD/rc.save" > "$TMPD/rc.new" || { warn "could not edit $_tgt"; return 0; }
	EDIT_FILE=$_tgt
	EDIT_NEW=0
	EDIT_ACTIVE=1
	if cat -- "$TMPD/rc.new" > "$_tgt"; then
		EDIT_ACTIVE=0
		say "Removed the marked line from $_tgt"
	else
		rollback
		warn "could not write $_tgt; delete the line that contains \"$MARK\" by hand"
	fi
	return 0
}

# ---- uninstall

if [ "$UNINSTALL" = 1 ]; then
	[ "$(id -u)" -ne 0 ] || die "do not run this as root or with sudo"
	TMPD=$(mktemp -d "${TMPDIR:-/tmp}/blackbird-install.XXXXXX") || die "cannot make a temporary folder"
	for _p in "$BIN/$PROG" "$BIN/$PROG.previous" "$BIN/$PROG-update.sh" "$BIN/$PROG.install-route"; do
		if [ -d "$_p" ] && [ ! -L "$_p" ]; then
			die "$_p is a folder; not removing it"
		fi
	done
	_removed=0
	for _p in "$BIN/$PROG" "$BIN/$PROG.previous" "$BIN/$PROG-update.sh" "$BIN/$PROG.install-route" "$BIN"/."$PROG".new.*; do
		if [ -e "$_p" ] || [ -L "$_p" ]; then
			rm -f -- "${_p:?}" || die "cannot remove $_p"
			say "Removed $_p"
			_removed=1
		fi
	done
	[ "$_removed" = 1 ] || say "No program found in $BIN"
	startup_candidates > "$TMPD/candidates"
	while IFS= read -r _f; do
		remove_marked_line "$_f"
	done < "$TMPD/candidates"
	say "Your hats, their data and your configuration were not touched."
	say "The program is gone, so \"blackbird hats remove NAME\" is no longer available. To delete a hat's data, install the program again (./install.sh) and run that command."
	exit 0
fi

# ---- 1. macOS

[ "$(uname -s)" = Darwin ] || die "this installer is for macOS only (this system is $(uname -s))"

# ---- the folder this script is in

SCRIPT_DIR=$(cd -- "$(dirname -- "$0")" && pwd -P) || die "cannot find the folder this script is in"
[ -f "$SCRIPT_DIR/go.mod" ] || die "no go.mod in $SCRIPT_DIR: run install.sh from the unpacked release folder"
[ -d "$SCRIPT_DIR/cmd/blackbird" ] || die "no cmd/blackbird in $SCRIPT_DIR: run install.sh from the unpacked release folder"
NEED_GO=$(sed -n 's/^go[[:space:]][[:space:]]*\([0-9][0-9.]*\).*$/\1/p' "$SCRIPT_DIR/go.mod" | head -n 1)
[ -n "$NEED_GO" ] || die "go.mod has no go line"

# ---- 2. macOS version

MAC_VER=$(sw_vers -productVersion 2>/dev/null) || die "cannot read the macOS version (sw_vers failed)"
MAC_MAJOR=${MAC_VER%%.*}
case $MAC_MAJOR in
	'' | *[!0-9]*) die "cannot read the macOS version from: $MAC_VER" ;;
esac
NEED_MINOR=$(printf '%s' "$NEED_GO" | cut -d. -f2)
case $NEED_MINOR in '' | *[!0-9]*) NEED_MINOR=0 ;; esac
if [ "$NEED_MINOR" -ge 27 ]; then MIN_MACOS=13; else MIN_MACOS=12; fi
if [ "$MAC_MAJOR" -lt "$MIN_MACOS" ]; then
	die "macOS $MAC_VER is too old: macOS $MIN_MACOS or later is needed (the lowest macOS that Go $(printf '%s' "$NEED_GO" | cut -d. -f1,2) supports)"
fi

# ---- 3. Go

command -v go >/dev/null 2>&1 || die "Go is not installed or not on PATH; install Go $NEED_GO or newer (for example: brew install go) and run this again"
GO_OUT=$(go version 2>/dev/null) || die "\"go version\" failed"
GO_VER=$(printf '%s\n' "$GO_OUT" | sed -n 's/^go version go\([0-9][0-9]*\.[0-9][0-9]*\(\.[0-9][0-9]*\)\{0,1\}\).*$/\1/p')
[ -n "$GO_VER" ] || die "cannot read the Go version from: $GO_OUT"
ver_ge "$GO_VER" "$NEED_GO" || die "Go $GO_VER is too old: go.mod needs Go $NEED_GO or newer"

# ---- 4. free space

for _d in "$HOME" "$(existing_ancestor "$BIN")"; do
	_kb=$(free_kb "$_d")
	case $_kb in '' | *[!0-9]*) die "cannot read the free space for $_d" ;; esac
	if [ "$_kb" -lt "$MIN_FREE_KB" ]; then
		die "not enough free space on the disk that holds $_d: $((_kb / 1024)) MB free, 1024 MB needed"
	fi
done

# ---- 5. not root

[ "$(id -u)" -ne 0 ] || die "do not run this as root or with sudo; it installs for your own account"

# ---- refuse a destination that is not a plain file

if [ -L "$BIN/$PROG" ] || [ -d "$BIN/$PROG" ] || { [ -e "$BIN/$PROG" ] && [ ! -f "$BIN/$PROG" ]; }; then
	die "$BIN/$PROG exists and is not a plain file (a symbolic link or a folder); remove it or use --bin"
fi
for _p in "$BIN/$PROG.previous" "$BIN/$PROG-update.sh" "$BIN/$PROG.install-route"; do
	if [ -L "$_p" ] || [ -d "$_p" ]; then
		die "$_p exists and is a symbolic link or a folder; remove it or use --bin"
	fi
done

TMPD=$(mktemp -d "${TMPDIR:-/tmp}/blackbird-install.XXXXXX") || die "cannot make a temporary folder"

# ---- 6. build (into a temporary folder; nothing is installed yet)

say "Building $PROG with Go $GO_VER on macOS $MAC_VER ..."
if ! (cd -- "$SCRIPT_DIR" && CGO_ENABLED=0 GOFIPS140=certified GOTOOLCHAIN=local go build -trimpath -o "$TMPD/$PROG" ./cmd/blackbird); then
	die "the build failed; nothing was installed"
fi
[ -f "$TMPD/$PROG" ] || die "the build made no program; nothing was installed"

# ---- 7. install

if [ ! -d "$BIN" ]; then
	_top=$BIN
	while [ ! -d "$(dirname -- "$_top")" ]; do _top=$(dirname -- "$_top"); done
	BIN_MADE_TOP=$_top
	BIN_MADE=$BIN
fi
mkdir -p -- "$BIN" || die "cannot create $BIN"
[ -w "$BIN" ] || die "cannot write to $BIN"

STAGE=$BIN/.$PROG.new.$$
cp -- "$TMPD/$PROG" "$STAGE" || die "cannot write to $BIN"
chmod 755 "$STAGE" || die "cannot set the mode of $STAGE"

if [ -f "$BIN/$PROG" ]; then
	# A hard link keeps the old program under a second name while the rename below replaces the first.
	if ! ln -f -- "$BIN/$PROG" "$BIN/$PROG.previous" 2>/dev/null; then
		cp -p -- "$BIN/$PROG" "$BIN/$PROG.previous" || die "cannot keep the old program as $PROG.previous"
	fi
	HAD_PREV=1
fi
# SWAPPED is set BEFORE the move: a stop that arrives between the move and the next line would otherwise find a program that was put in
# place and no record of it. Undoing a swap that has not happened yet is harmless (no program was there, or the old one is put back over itself).
SWAPPED=1
mv -f -- "$STAGE" "$BIN/$PROG" || die "cannot install $BIN/$PROG"
STAGE=

if ! "$BIN/$PROG" version >/dev/null 2>&1; then
	rollback
	if [ "$HAD_PREV" = 1 ]; then
		die "the new program did not answer \"version\"; the previous program is back in place"
	fi
	die "the new program did not answer \"version\"; it was removed"
fi
SWAPPED=0
BIN_MADE=
say "Installed $BIN/$PROG ($("$BIN/$PROG" version 2>&1 | head -n 1))"
say "Built with Go $GO_VER."
if [ "$HAD_PREV" = 1 ]; then
	say "The program it replaced is kept as $BIN/$PROG.previous"
fi

# ---- 7b. the update script and the install marker

# "blackbird hats update" runs the update script next to the program. The marker tells that script that this installer
# put the program there, and which program (its SHA-256): a program copied over it later, such as a hand build, no longer
# matches and is not updated. Each file is written beside its place and moved into it in one step, so a script that is
# running while it is replaced keeps reading its old copy.
if [ -f "$SCRIPT_DIR/update.sh" ]; then
	STAGE=$BIN/.$PROG.new.$$.update
	if cp -- "$SCRIPT_DIR/update.sh" "$STAGE" && chmod 755 "$STAGE" && mv -f -- "$STAGE" "$BIN/$PROG-update.sh"; then
		STAGE=
		say "Installed the update script $BIN/$PROG-update.sh"
	else
		rm -f -- "${STAGE:?}" 2>/dev/null || true
		STAGE=
		warn "could not install $BIN/$PROG-update.sh; \"blackbird hats update\" will not work until ./install.sh is run again"
	fi
else
	warn "there is no update.sh in $SCRIPT_DIR, so \"blackbird hats update\" will not work for this install"
fi
SUM=$(shasum -a 256 < "$BIN/$PROG" 2>/dev/null | sed -n 's/^\([0-9a-f]\{64\}\).*$/\1/p')
STAGE=$BIN/.$PROG.new.$$.marker
if [ -n "$SUM" ] &&
	printf '# Written by install.sh; read by blackbird-update.sh. Do not edit.\nformat=1\nroute=install.sh\nsha256=%s\n' "$SUM" > "$STAGE" &&
	chmod 644 "$STAGE" && mv -f -- "$STAGE" "$BIN/$PROG.install-route"; then
	STAGE=
	say "Wrote the install marker $BIN/$PROG.install-route"
else
	rm -f -- "${STAGE:?}" 2>/dev/null || true
	STAGE=
	warn "could not write the install marker $BIN/$PROG.install-route; \"blackbird hats update\" will refuse until ./install.sh is run again"
fi

# ---- 8. PATH

ADDED=0
if path_has_bin; then
	:
elif [ "$NO_PATH" = 1 ]; then
	say "$BIN is not on your PATH (left alone because of --no-path). Run the program as $BIN/$PROG."
else
	case $BIN in
		"$HOME"/*) LINE="export PATH=\"\$HOME/${BIN#"$HOME"/}:\$PATH\" $MARK" ;;
		*) LINE="export PATH=\"$BIN:\$PATH\" $MARK" ;;
	esac
	RC=
	case ${SHELL:-} in
		*/zsh | zsh) RC=${ZDOTDIR:-$HOME}/.zshrc ;;
		*/bash | bash)
			RC=$HOME/.bash_profile
			for _c in "$HOME/.bash_profile" "$HOME/.bash_login" "$HOME/.profile"; do
				if [ -e "$_c" ] || [ -L "$_c" ]; then RC=$_c; break; fi
			done
			;;
	esac
	UNSAFE=0
	case $BIN in
		*'"'* | *'$'* | *'`'* | *'\'*) UNSAFE=1 ;;
	esac
	if [ -z "$RC" ]; then
		say "$BIN is not on your PATH. Your shell is not zsh or bash, so nothing was changed."
		say "Add this line to your shell's start-up file:"
		say "  $LINE"
	elif [ "$UNSAFE" = 1 ]; then
		say "$BIN is not on your PATH, and its name has characters that are unsafe in a start-up file, so nothing was changed."
		say "Add $BIN to your PATH by hand, or reinstall with another --bin."
	elif grep -qF -- "$MARK" "$RC" 2>/dev/null; then
		say "$RC already has a line marked \"$MARK\"; not adding another."
	else
		_go=0
		if _tgt0=$(resolve_link "$RC" 2>/dev/null); then LINE="$LINE$(nl_token "$_tgt0")"; fi
		say "$BIN is not on your PATH."
		say "To fix that, this line would be added to $RC:"
		say "  $LINE"
		if [ "$YES" = 1 ]; then
			_go=1
		else
			printf 'Add it? [y/N] '
			_ans=
			read -r _ans || _ans=
			case $_ans in y | Y | yes | YES | Yes) _go=1 ;; esac
		fi
		if [ "$_go" = 1 ]; then
			_tgt=$(resolve_link "$RC") || { warn "too many symbolic links: $RC; add the line by hand"; _tgt=; }
			if [ -n "$_tgt" ]; then
				_ok=1
				if [ -e "$_tgt" ]; then
					if [ ! -f "$_tgt" ]; then
						warn "$_tgt is not a plain file; add the line by hand"
						_ok=0
					elif [ ! -w "$_tgt" ]; then
						warn "$_tgt is not writable; add the line by hand"
						_ok=0
					elif ! cat -- "$_tgt" > "$TMPD/rc.save"; then
						warn "cannot read $_tgt; add the line by hand"
						_ok=0
					fi
					EDIT_NEW=0
				else
					_pd=$(dirname -- "$_tgt")
					if [ ! -d "$_pd" ] || [ ! -w "$_pd" ]; then
						warn "cannot create $_tgt; add the line by hand"
						_ok=0
					fi
					: > "$TMPD/rc.save"
					EDIT_NEW=1
				fi
				if [ "$_ok" = 1 ]; then
					EDIT_FILE=$_tgt
					EDIT_ACTIVE=1
					if [ -s "$_tgt" ]; then _fmt='\n%s\n'; else _fmt='%s\n'; fi
					# Appending edits the file in place, so a symbolic link stays a link.
					# shellcheck disable=SC2059
					if printf "$_fmt" "$LINE" >> "$_tgt"; then
						EDIT_ACTIVE=0
						ADDED=1
						say "Added the line to $_tgt. Open a new Terminal window for it to apply."
					else
						rollback
						warn "could not write $_tgt; add the line by hand"
					fi
				fi
			fi
		else
			say "Left $RC alone. Add the line by hand, or run $BIN/$PROG directly."
		fi
	fi
fi

# ---- the program the shell would run

# Another program called blackbird earlier on PATH would run instead of the one just installed.
# It is said, and left alone. The line added above puts the install folder first in a new window,
# so the check applies when no line was added.
if [ "$ADDED" = 0 ]; then
	# Looked for by hand, as the shell does: an empty entry is the current folder, a relative entry is
	# kept, and only a regular file that can be executed counts (command -v is not the same in every sh).
	_first=
	# A trailing delimiter ends the last field, so an empty last entry needs one more.
	case $PATH in '' | *:) _p=$PATH: ;; *) _p=$PATH ;; esac
	_oldifs=$IFS
	IFS=:
	set -f
	for _d in $_p; do
		[ -n "$_d" ] || _d=.
		if [ -f "$_d/$PROG" ] && [ -x "$_d/$PROG" ]; then _first=$_d/$PROG; break; fi
	done
	set +f
	IFS=$_oldifs
	if [ -n "$_first" ] && ! [ "$_first" -ef "$BIN/$PROG" ]; then
		case $_first in /*) ;; *) _first=$PWD/${_first#./} ;; esac
		warn "another program called $PROG comes first on your PATH: $_first"
		warn "typing \"$PROG\" runs that one, not the one just installed at $BIN/$PROG."
		warn "This script did not change or remove it. To run the installed one, put $BIN before $(dirname -- "$_first") on your PATH, run $BIN/$PROG by its full name, or rename or remove the other program yourself if you do not need it. (A shell function or alias called $PROG cannot be seen from here.)"
	fi
fi

# ---- 9. setup

if [ "$NO_SETUP" = 1 ]; then
	say "Skipped setup (--no-setup). Run: $BIN/$PROG hats setup"
else
	# --yes asks setup not to ask; it passes no start page, because the user gave none.
	SETUP_ARGS=""
	[ "$YES" = 1 ] && SETUP_ARGS="--yes"
	# shellcheck disable=SC2086
	"$BIN/$PROG" hats setup $SETUP_ARGS || {
		err "setup did not finish cleanly: it reported a problem or stopped. The program is installed. Read what setup printed above and run the command it names; \"$BIN/$PROG\" hats doctor explains each check. Do not run setup again unless it says to."
		exit 1
	}
fi
exit 0
