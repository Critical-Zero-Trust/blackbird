#!/bin/sh
# update.sh: update a blackbird program that ./install.sh installed, from the latest release on GitHub.
#
# ./install.sh installs this script next to the program as blackbird-update.sh, and "blackbird hats update" runs it.
# The program itself contacts nothing: this script is the only part of blackbird that contacts GitHub.
#
# What it does, in this order, and stops at the first check that fails. Nothing is changed before step 9.
#   1. not root, macOS
#   2. route      the program next to this script was installed by ./install.sh: the marker blackbird.install-route next
#                 to it says so and holds the SHA-256 of the program it installed, which must still match. A Homebrew
#                 install is told to use brew upgrade; a program without the marker (a hand build, or an install made
#                 by version 0.1.0, which wrote no marker) or one that no longer matches it is told how to update by hand.
#   3. version    of the installed program ("blackbird version")
#   4. release    the latest release on the GitHub Releases page of the public repository, read through GitHub's API.
#                 Refused unless GitHub marks the release immutable, its tag is vN.N.N, and it lists the archive
#                 blAckbIrd_hats-<tag>.tar.gz with a SHA-256 digest.
#   5. compare    the same version: says so and changes nothing. The installed program is newer (built from source
#                 ahead of the last release): says so and changes nothing.
#   6. prove      "blackbird hats prove" must pass before the update, so that a failure after it can be told apart
#   7. download   the archive, into a temporary folder
#   8. checksum   its SHA-256 must equal GitHub's digest for that file
#   9. install    the release's own ./install.sh --bin <this folder> --no-path --no-setup: it builds, replaces the
#                 program, keeps the old one as blackbird.previous, and writes this script and the marker again
#  10. prove      "blackbird hats prove" with the new program. If it fails, or the new program does not report the
#                 release's version, the previous program, this script and the marker are put back. They are also put
#                 back if the release's install.sh fails after it has replaced the program.
#
# Tools: curl, shasum, plutil (reads GitHub's answer) and tar, which come with macOS. No GitHub account and no gh.
# Your configuration, the install record and the hats' folders are not touched: install.sh runs with --no-setup, and
# prove only reads.
#
# BLACKBIRD_UPDATE_API, for tests only: the repository's address in GitHub's API. Default:
#   https://api.github.com/repos/Critical-Zero-Trust/blackbird
# It must be an https address on api.github.com (a repository there), or an http address on this Mac (127.0.0.1 or
# localhost, with an optional port) for a stand-in release page; an address with a user name (an @) or with spaces is
# refused. Every check above is made whatever it is set to. curl is run with -q, so the .curlrc in your home folder is not read.

set -eu
umask 022

PROG=blackbird
PUBLIC_API=https://api.github.com/repos/Critical-Zero-Trust/blackbird
ARCHIVE_PREFIX=blAckbIrd_hats-

TMPD=
RESTORE=0

say() { printf '%s\n' "$*"; }
err() { printf 'blackbird-update: %s\n' "$*" >&2; }
die() { err "$*"; exit 1; }
nochange() { err "$*"; err "Nothing was changed."; exit 1; }

usage() {
	cat <<USAGE
Usage: blackbird hats update
       blackbird-update.sh [--help]

Updates the blackbird program in this folder, installed by ./install.sh, to the latest release on GitHub. It refuses a
release that GitHub does not mark immutable and an archive whose SHA-256 does not match GitHub's digest for it. It runs
the release's own ./install.sh, keeps the old program as blackbird.previous, and runs "blackbird hats prove"; if prove
fails, the previous program is put back. A Homebrew install updates with "brew upgrade blackbird" instead.
USAGE
}

cleanup() {
	_rc=$?
	trap '' INT TERM HUP
	trap - EXIT
	if [ -n "$TMPD" ] && [ -d "$TMPD" ]; then
		rm -rf -- "${TMPD:?}"
	fi
	exit "$_rc"
}
trap cleanup EXIT
trap 'trap "" INT TERM HUP; exit 130' INT
trap 'trap "" INT TERM HUP; exit 143' TERM
trap 'trap "" INT TERM HUP; exit 129' HUP

while [ $# -gt 0 ]; do
	case $1 in
		-h | --help) usage; exit 0 ;;
		*) err "unknown option: $1"; usage >&2; exit 2 ;;
	esac
done

# ver_cmp A B: dotted numbers with an optional -suffix; prints -1, 0 or 1. A version with a suffix (0.2.0-rc.1) comes
# before the same version without one.
ver_cmp() {
	_va=$1 _vb=$2
	_a=${1%%-*} _b=${2%%-*}
	_a1=0 _a2=0 _a3=0 _b1=0 _b2=0 _b3=0
	IFS=. read -r _a1 _a2 _a3 <<EOF1 || true
$_a
EOF1
	IFS=. read -r _b1 _b2 _b3 <<EOF2 || true
$_b
EOF2
	_a1=${_a1:-0} _a2=${_a2:-0} _a3=${_a3:-0} _b1=${_b1:-0} _b2=${_b2:-0} _b3=${_b3:-0}
	if [ "$_a1" -ne "$_b1" ]; then [ "$_a1" -gt "$_b1" ] && echo 1 || echo -1; return; fi
	if [ "$_a2" -ne "$_b2" ]; then [ "$_a2" -gt "$_b2" ] && echo 1 || echo -1; return; fi
	if [ "$_a3" -ne "$_b3" ]; then [ "$_a3" -gt "$_b3" ] && echo 1 || echo -1; return; fi
	case "$_va:$_vb" in *-*:*-*) echo 0 ;; *-*:*) echo -1 ;; *:*-*) echo 1 ;; *) echo 0 ;; esac
}

# one_line VALUE: true when VALUE holds no line break, so that a pattern check applies to the whole value.
one_line() {
	case $1 in *'
'*) return 1 ;; esac
	return 0
}

sha_of() {
	shasum -a 256 < "$1" 2>/dev/null | sed -n 's/^\([0-9a-f]\{64\}\).*$/\1/p'
}

# json KEY: the raw value at KEY in the release answer, or nothing (and status 1) if it is missing or null.
json() {
	plutil -extract "$1" raw -o - "$TMPD/release.json" 2>/dev/null
}

# ---- 1. not root, macOS

[ "$(id -u)" -ne 0 ] || die "do not run this as root or with sudo; it updates the program in your own account"
[ "$(uname -s)" = Darwin ] || die "this script is for macOS only"

# ---- 2. route

BIN=$(cd -- "$(dirname -- "$0")" && pwd -P) || die "cannot find the folder this script is in"
EXE=$BIN/$PROG
MARKER=$BIN/$PROG.install-route
SELF=$BIN/$PROG-update.sh

case $BIN in
	*/Cellar/*)
		nochange "this program was installed by Homebrew. Update it with: brew update, then brew upgrade blackbird" ;;
esac
[ -f "$EXE" ] && [ ! -L "$EXE" ] || nochange "there is no program at $EXE (or it is a symbolic link); this script updates the program installed next to it"

BY_HAND="To update by hand, download the new release and run its ./install.sh, or build it as you did before (the guide, section Update). After that, \"blackbird hats update\" works for later releases."
if [ ! -f "$MARKER" ] || [ -L "$MARKER" ]; then
	nochange "no install marker ($MARKER): this program was not installed by the ./install.sh of version 0.2 or later. $BY_HAND"
fi
M_FORMAT=$(sed -n 's/^format=//p' "$MARKER" | head -n 1)
M_ROUTE=$(sed -n 's/^route=//p' "$MARKER" | head -n 1)
M_SHA=$(sed -n 's/^sha256=//p' "$MARKER" | head -n 1)
[ "$M_FORMAT" = 1 ] || nochange "the install marker $MARKER has a format this script does not know (\"$M_FORMAT\"). $BY_HAND"
[ "$M_ROUTE" = install.sh ] || nochange "the install marker $MARKER names the route \"$M_ROUTE\", not install.sh; this script updates only an install made by ./install.sh. $BY_HAND"
HAVE_SHA=$(sha_of "$EXE")
[ -n "$HAVE_SHA" ] || nochange "cannot compute the SHA-256 of $EXE"
if [ "$HAVE_SHA" != "$M_SHA" ]; then
	nochange "the program $EXE is not the one ./install.sh installed (its SHA-256 differs from the one in $MARKER), so it was replaced since, for example by a program built by hand. $BY_HAND"
fi

# ---- 3. version

V_OUT=$("$EXE" version 2>/dev/null) || nochange "the installed program did not answer \"version\""
HAVE_V=$(printf '%s\n' "$V_OUT" | sed -n 's/^blackbird \([0-9][0-9]*\.[0-9][0-9]*\.[0-9][0-9]*\(-[0-9A-Za-z.]*\)\{0,1\}\)$/\1/p' | head -n 1)
[ -n "$HAVE_V" ] || nochange "cannot read a version from the installed program's answer: $V_OUT"

# ---- 4. release

API=${BLACKBIRD_UPDATE_API:-$PUBLIC_API}
API=${API%/}
BAD_API="BLACKBIRD_UPDATE_API must be an https address on api.github.com, or an http address on this Mac (127.0.0.1 or localhost), with no user name: $API"
one_line "$API" || nochange "$BAD_API"
case $API in *@* | *[[:space:]]* | *\\*) nochange "$BAD_API" ;; esac
if printf '%s' "$API" | grep -Eq '^https://api\.github\.com/repos/[A-Za-z0-9._-]+/[A-Za-z0-9._-]+$'; then
	PROTO='=https'
elif printf '%s' "$API" | grep -Eq '^http://(127\.0\.0\.1|localhost)(:[0-9]{1,5})?/[A-Za-z0-9._/-]*$'; then
	PROTO='=http'
else
	nochange "$BAD_API"
fi

TMPD=$(mktemp -d "${TMPDIR:-/tmp}/blackbird-update.XXXXXX") || die "cannot make a temporary folder"

say "Installed: blackbird $HAVE_V in $BIN"
say "Asking GitHub for the latest release: $API/releases/latest"
CODE=$(curl -q -sS -L --proto "$PROTO" --proto-redir "$PROTO" --connect-timeout 20 --max-time 120 \
	-H 'Accept: application/vnd.github+json' -H 'X-GitHub-Api-Version: 2022-11-28' \
	-o "$TMPD/release.json" -w '%{http_code}' "$API/releases/latest") ||
	nochange "could not read the latest release from $API (no network, or GitHub did not answer)"
case $CODE in
	200) ;;
	404) nochange "GitHub found no latest release: it answered 404 for $API/releases/latest" ;;
	403 | 429) nochange "GitHub refused the request (HTTP $CODE); unauthenticated requests are limited to 60 an hour. Try again later" ;;
	*) nochange "GitHub answered HTTP $CODE for $API/releases/latest" ;;
esac

TAG=$(json tag_name) || nochange "GitHub's answer holds no tag for the release"
one_line "$TAG" && printf '%s\n' "$TAG" | grep -Eq '^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$' ||
	nochange "the latest release has the tag \"$TAG\", which is not of the form vN.N.N"
NEW_V=${TAG#v}

# A JSON true, not the string "true": as a property list it is the element <true/>.
# raw prints "true" for a boolean true and for the string "true" (and a count for a list or a dictionary); the xml1
# form tells the boolean (<true/>) from the string. Both must agree.
IMM_RAW=$(plutil -extract immutable raw -o - "$TMPD/release.json" 2>/dev/null) || IMM_RAW=
IMM_XML=$(plutil -extract immutable xml1 -o - "$TMPD/release.json" 2>/dev/null) || IMM_XML=
if [ "$IMM_RAW" != true ] || ! printf '%s\n' "$IMM_XML" | grep -q '^<true/>$'; then
	nochange "the release $TAG is not marked immutable by GitHub, so it could have been changed after it was published; this script installs only an immutable release"
fi

FILE=$ARCHIVE_PREFIX$TAG.tar.gz
N=$(json assets) || N=0
case $N in '' | *[!0-9]*) N=0 ;; esac
IDX=
_i=0
while [ "$_i" -lt "$N" ]; do
	if [ "$(json "assets.$_i.name" || true)" = "$FILE" ]; then
		[ -z "$IDX" ] || nochange "the release $TAG lists $FILE twice"
		IDX=$_i
	fi
	_i=$((_i + 1))
done
[ -n "$IDX" ] || nochange "the release $TAG does not list the archive $FILE"
DIGEST=$(json "assets.$IDX.digest") || DIGEST=
one_line "$DIGEST" && printf '%s\n' "$DIGEST" | grep -Eq '^sha256:[0-9a-f]{64}$' ||
	nochange "GitHub gives no SHA-256 digest for $FILE in the release $TAG, so the download could not be checked"
WANT_SHA=${DIGEST#sha256:}
ASSET_URL=$(json "assets.$IDX.url") || ASSET_URL=
one_line "$ASSET_URL" || ASSET_URL=
case $ASSET_URL in
	"$API/releases/assets/"[0-9]*) ;;
	*) nochange "the address GitHub gives for $FILE is not an asset of $API: $ASSET_URL" ;;
esac
case ${ASSET_URL#"$API/releases/assets/"} in
	*[!0-9]*) nochange "the address GitHub gives for $FILE is not an asset of $API: $ASSET_URL" ;;
esac

# ---- 5. compare

case $(ver_cmp "$HAVE_V" "$NEW_V") in
	0) say "blackbird $HAVE_V is the latest release ($TAG). Nothing to do."; exit 0 ;;
	1) say "The installed blackbird $HAVE_V is newer than the latest release ($TAG), for example a build from source ahead of it. Nothing to do."; exit 0 ;;
esac
say "Latest release: $TAG (immutable). It will replace blackbird $HAVE_V."

# ---- 6. prove, before

if ! "$EXE" hats prove > "$TMPD/prove-before.txt" 2>&1; then
	cat -- "$TMPD/prove-before.txt" >&2
	nochange "\"blackbird hats prove\" fails before the update (above). Fix what it reports first, so that a failure after the update can be told apart"
fi

# ---- 7. download

say "Downloading $FILE ..."
CODE=$(curl -q -sS -L --proto "$PROTO" --proto-redir "$PROTO" --connect-timeout 20 --max-time 600 \
	-H 'Accept: application/octet-stream' -o "$TMPD/$FILE" -w '%{http_code}' "$ASSET_URL") ||
	nochange "the download of $FILE failed"
[ "$CODE" = 200 ] || nochange "the download of $FILE failed: HTTP $CODE"

# ---- 8. checksum

GOT_SHA=$(sha_of "$TMPD/$FILE")
if [ "$GOT_SHA" != "$WANT_SHA" ]; then
	nochange "the SHA-256 of the downloaded $FILE ($GOT_SHA) does not match GitHub's digest for it ($WANT_SHA); the file was not used"
fi
say "SHA-256 matches GitHub's digest: $WANT_SHA"

TOP=$ARCHIVE_PREFIX$TAG
tar -tzf "$TMPD/$FILE" > "$TMPD/list.txt" 2>/dev/null || nochange "$FILE is not a readable archive"
while IFS= read -r _e; do
	case $_e in
		"$TOP" | "$TOP/" | "$TOP/"*) ;;
		*) nochange "$FILE holds an entry outside its folder $TOP: $_e" ;;
	esac
	case /$_e/ in */../*) nochange "$FILE holds an entry with ..: $_e" ;; esac
done < "$TMPD/list.txt"
mkdir -- "$TMPD/x" || die "cannot make a folder in $TMPD"
tar -xzf "$TMPD/$FILE" -C "$TMPD/x" 2>/dev/null || nochange "$FILE could not be unpacked"
REL=$TMPD/x/$TOP
[ -f "$REL/install.sh" ] && [ ! -L "$REL/install.sh" ] || nochange "$FILE has no install.sh in $TOP"

# ---- 9. install

# Kept so that a failed install or prove can put them back. install.sh also keeps the old program as blackbird.previous,
# but the way back does not depend on the new release's installer doing that.
cp -p -- "$EXE" "$TMPD/program.old" || nochange "cannot keep a copy of $EXE"
[ "$(sha_of "$TMPD/program.old")" = "$HAVE_SHA" ] || nochange "the copy of $EXE does not match it"
cp -p -- "$MARKER" "$TMPD/marker.old" || nochange "cannot keep a copy of $MARKER"
HAD_SELF=0
if [ -f "$SELF" ]; then
	cp -p -- "$SELF" "$TMPD/self.old" || nochange "cannot keep a copy of $SELF"
	HAD_SELF=1
fi

# put_back FILE COPY: replace FILE by COPY in one move.
put_back() {
	cp -p -- "$2" "$BIN/.$PROG.new.$$.restore" && mv -f -- "$BIN/.$PROG.new.$$.restore" "$1"
}

restore() {
	_why=$1
	err "$_why"
	_ok=1
	if [ "$(sha_of "$EXE")" != "$HAVE_SHA" ]; then
		put_back "$EXE" "$TMPD/program.old" || _ok=0
	fi
	put_back "$MARKER" "$TMPD/marker.old" || _ok=0
	if [ "$HAD_SELF" = 1 ]; then put_back "$SELF" "$TMPD/self.old" || _ok=0; fi
	rm -f -- "$BIN/.$PROG.new.$$.restore"
	if [ "$_ok" = 1 ] && [ "$(sha_of "$EXE")" = "$HAVE_SHA" ]; then
		die "the previous program (blackbird $HAVE_V), its install marker and this script were put back"
	fi
	die "the previous program could not be put back in full; $BIN/$PROG.previous holds blackbird $HAVE_V if it is there: copy it over $EXE by hand"
}

say "Running the release's ./install.sh --bin $BIN --no-path --no-setup ..."
if ! (cd -- "$REL" && /bin/sh ./install.sh --bin "$BIN" --no-path --no-setup < /dev/null); then
	if [ "$(sha_of "$EXE")" = "$HAVE_SHA" ] && cmp -s -- "$MARKER" "$TMPD/marker.old" &&
		{ [ "$HAD_SELF" = 0 ] || cmp -s -- "$SELF" "$TMPD/self.old"; }; then
		die "the release's install.sh failed (above); blackbird $HAVE_V is still in place and unchanged"
	fi
	restore "the release's install.sh failed (above) after it had changed the install"
fi

# ---- 10. prove, after

GOT_V=$("$EXE" version 2>/dev/null | sed -n 's/^blackbird //p' | head -n 1) || GOT_V=
[ "$GOT_V" = "$NEW_V" ] || restore "the new program reports version \"$GOT_V\", not $NEW_V"
if ! "$EXE" hats prove > "$TMPD/prove-after.txt" 2>&1; then
	cat -- "$TMPD/prove-after.txt" >&2
	restore "\"blackbird hats prove\" failed with the new program (above)"
fi

say "Updated blackbird $HAVE_V to $NEW_V. \"blackbird hats prove\" passes."
say "The previous program is kept as $BIN/$PROG.previous."
exit 0
