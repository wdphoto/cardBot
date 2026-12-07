#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P)"
work="$(mktemp -d)"
trap '/bin/rm -rf "$work"' EXIT
work="$(cd "$work" && pwd -P)"
export HOME="$work/home" TMPDIR="$work/tmp" FIXTURE="$work"
export CARDBOT_STATE_DIR="$HOME/.cardbot" PATH="$work/bin:/usr/bin:/bin"
export REPO=wdphoto/cardBot VERSION=latest XDG_CONFIG_HOME="$HOME/custom-config"
unset INSTALL_DIR SUDO_UID
mkdir -p "$HOME" "$TMPDIR" "$work/bin" "$work/origin" "$work/elsewhere/my bin"

# Fixed legacy candidates MUST stay inside the fixture, even on real removal.
# shellcheck disable=SC2016 # Expand FIXTURE in the copy, not this sed invocation.
sed -e 's|"/usr/local/bin/cardbot"|"$FIXTURE/legacy/usr/local/bin/cardbot"|g' \
    -e 's|"/opt/homebrew/bin/cardbot"|"$FIXTURE/legacy/opt/homebrew/bin/cardbot"|g' \
    "$ROOT/scripts/uninstall.sh" >"$work/uninstall.sh"

cat >"$work/bin/uname" <<'SH'
#!/bin/sh
case "$1" in -s) echo "${FAKE_OS:-Linux}";; -m) echo x86_64;; *) exit 1;; esac
SH
cat >"$work/binary" <<'SH'
#!/bin/sh
case "$1" in --version) echo 'cardbot fixture';; uninstall-daemon) [ "${FAIL_PREFS:-0}" = 0 ];; *) exit 1;; esac
SH
cat >"$work/bin/cardbot" <<'SH'
#!/bin/sh
printf 'probe\n' >>"$FIXTURE/path-probes"
echo 'unrelated program'
SH
cat >"$work/bin/mktemp" <<'SH'
#!/bin/sh
printf '%s\n' "$*" >>"$FIXTURE/mktemp-calls"
if [ "$#" = 1 ] && [ "$1" = -d ]; then exec /usr/bin/mktemp -d "$FIXTURE/tmp/install.XXXXXX"; fi
case "$*" in "$FIXTURE/"*) exec /usr/bin/mktemp "$@";; *) exit 99;; esac
SH
cat >"$work/bin/curl" <<'SH'
#!/bin/sh
set -eu
[ "$1" = -fsSL ] && [ "$2" = -o ]
case "$3" in "$FIXTURE"/tmp/*) ;; *) exit 1;; esac
case "$4" in */cardbot-linux-amd64) cp "$FIXTURE/binary" "$3";; */checksums.txt) cp "$FIXTURE/checksums" "$3";; *) exit 1;; esac
SH
cat >"$work/bin/sudo" <<'SH'
#!/bin/sh
# Never run an actual privileged command; report the attempted invocation.
printf '%s\n' "$*" >>"$FIXTURE/sudo-calls"
exit 1
SH
cat >"$work/bin/pgrep" <<'SH'
#!/bin/sh
printf '%s\n' "$*" >>"$FIXTURE/pgrep-calls"
[ "${FAIL_PGREP:-0}" = 0 ] || exit 2
[ -f "$FIXTURE/processes" ] || exit 1
cat "$FIXTURE/processes"
SH
cat >"$work/bin/ps" <<'SH'
#!/bin/sh
[ "$1" = -p ] && [ "$2" = 12345 ] && [ "$3" = -o ] || exit 99
case "$4" in uid=) id -u;; comm=) echo /fixture/cardbot;; args=) printf '%s\n' "${FAKE_ARGS:-/fixture/cardbot --daemon}";; *) exit 99;; esac
SH
cat >"$work/bin/kill" <<'SH'
#!/bin/sh
[ "$*" = '-TERM 12345' ] || exit 99
printf '%s\n' "$*" >>"$FIXTURE/kill-calls"
[ "${FAIL_KILL:-0}" = 0 ] || exit 1
rm -f "$FIXTURE/processes"
SH
cat >"$work/bin/launchctl" <<'SH'
#!/bin/sh
printf '%s\n' "$*" >>"$FIXTURE/launch-calls"
case "$1" in
 bootout) [ "${FAIL_UNLOAD:-0}" = 0 ];;
 print) if [ "${FAIL_UNLOAD:-0}" = 0 ]; then echo 'Could not find service "com.illwill.cardbot" in domain for user gui'; exit 1; else echo 'running'; fi;;
 *) exit 99;;
esac
SH
cat >"$work/bin/stat" <<'SH'
#!/bin/sh
# Tests emulate either platform; never stat a host installation candidate.
for last do :; done
case "$last" in "$FIXTURE/"*) ;; *) exit 99;; esac
if [ "$last" = "${FOREIGN_FILE:-}" ]; then echo 999999; else id -u; fi
SH
cat >"$work/bin/rm" <<'SH'
#!/bin/sh
for path do
  case "$path" in -*) ;; "$FIXTURE/"*) [ "$path" != "${BLOCK_REMOVE:-}" ] || exit 1;; *) exit 99;; esac
done
exec /bin/rm "$@"
SH
cat >"$work/bin/mv" <<'SH'
#!/bin/sh
for last do :; done
case "$last" in "$FIXTURE/"*) ;; *) exit 99;; esac
[ "$last" != "${BLOCK_MOVE:-}" ] || exit 1
exec /bin/mv "$@"
SH
chmod +x "$work/bin/"* "$work/binary"
if command -v shasum >/dev/null; then sum="$(shasum -a 256 "$work/binary")"; else sum="$(sha256sum "$work/binary")"; fi
printf '%s  cardbot-linux-amd64\n' "${sum%% *}" >"$work/checksums"
record="$CARDBOT_STATE_DIR/install-path"
expect_failure() { if "$@" >"$work/failure.log" 2>&1; then printf 'unexpected success: %s\n' "$*" >&2; exit 1; fi; }

# Preview is entirely observational, not even a temp download or executable probe.
sh "$ROOT/scripts/install.sh" --dry-run --install-dir "$work/preview-only" --no-sudo >"$work/preview"
[[ ! -e "$work/mktemp-calls" && ! -e "$work/preview-only" && ! -e "$record" ]]
cp "$work/binary" "$work/elsewhere/my bin/cardbot"
(cd "$work/origin" && sh "$ROOT/scripts/install.sh" --install-dir 'my bin' --no-sudo)
[[ "$(<"$record")" == "$work/origin/my bin/cardbot" && ! -e "$work/sudo-calls" ]]
(cd "$work/elsewhere" && sh "$work/uninstall.sh" --dry-run --no-sudo) >"$work/preview"
grep -Fq "[dry-run] remove $work/origin/my bin/cardbot" "$work/preview"
[[ ! -e "$work/path-probes" && ! -e "$work/pgrep-calls" && -f "$record" ]]
(cd "$work/elsewhere" && sh "$work/uninstall.sh" --no-sudo)
[[ ! -e "$work/origin/my bin/cardbot" && ! -e "$record" && -f "$work/elsewhere/my bin/cardbot" ]]

# A relative legacy record is not path authority. Explicit recovery is scoped.
cp "$work/binary" "$work/origin/my bin/cardbot"
printf 'my bin/cardbot\n' >"$record"
expect_failure sh "$work/uninstall.sh" --no-sudo
grep -q 'Re-run with --install-dir' "$work/failure.log"
[[ -f "$record" && -f "$work/origin/my bin/cardbot" && -f "$work/elsewhere/my bin/cardbot" ]]
sh "$work/uninstall.sh" --no-sudo --install-dir "$work/origin/my bin"
[[ ! -e "$work/origin/my bin/cardbot" && -f "$work/elsewhere/my bin/cardbot" ]]

# A failed atomic replacement leaves the previous executable and no temp.
mkdir -p "$work/replacement"
cp "$work/binary" "$work/replacement/cardbot"
export BLOCK_MOVE="$work/replacement/cardbot"
expect_failure sh "$ROOT/scripts/install.sh" --install-dir "$work/replacement" --no-sudo
unset BLOCK_MOVE
cmp "$work/replacement/cardbot" "$work/binary"
[[ ! -e "$record" && $(find "$work/replacement" -type f | wc -l) -eq 1 ]]
# Binary may be committed before record failure: report the path and fail.
export BLOCK_MOVE="$record"
expect_failure sh "$ROOT/scripts/install.sh" --install-dir "$work/replacement" --no-sudo
unset BLOCK_MOVE
grep -Fq "binary installed at $work/replacement/cardbot" "$work/failure.log"
[[ -x "$work/replacement/cardbot" && ! -e "$record" ]]
printf '%s/cardbot\n' "$work/replacement" >"$record"

# Retain record and settings for required binary-removal failures.
mkdir -p "$XDG_CONFIG_HOME/cardbot" "$HOME/.config/cardbot"
printf 'fixture settings' >"$XDG_CONFIG_HOME/cardbot/config.json"
printf 'legacy settings' >"$HOME/.config/cardbot/config.json"
export BLOCK_REMOVE="$work/replacement/cardbot"
expect_failure sh "$work/uninstall.sh" --no-sudo
grep -q 'binary cleanup incomplete' "$work/failure.log"
unset BLOCK_REMOVE
[[ -f "$record" && -f "$work/replacement/cardbot" ]]
expect_failure sh "$work/uninstall.sh" --purge --no-sudo
[[ -f "$record" && -f "$work/replacement/cardbot" && -f "$XDG_CONFIG_HOME/cardbot/config.json" ]]
# Verified but unremovable optional PATH candidate must not prevent cleanup
# of the selected recorded install. Keep a truthful warning and leave it.
mkdir -p "$work/optional-case"
cp "$work/binary" "$work/optional-case/cardbot"
cp "$record" "$work/original-record"
printf '%s/cardbot\n' "$work/optional-case" >"$record"
cp "$work/bin/cardbot" "$work/unrelated-path"
cp "$work/binary" "$work/bin/cardbot"
export FOREIGN_FILE="$work/bin/cardbot"
sh "$work/uninstall.sh" --no-sudo >"$work/optional-result" 2>&1
unset FOREIGN_FILE
[[ ! -e "$record" && ! -e "$work/optional-case/cardbot" && -f "$work/bin/cardbot" ]]
grep -q 'optional' "$work/optional-result"
cp "$work/unrelated-path" "$work/bin/cardbot"
cp "$work/original-record" "$record"

# A user-writable record must not grant sudo authority to an arbitrary path.
export FOREIGN_FILE="$work/replacement/cardbot"
expect_failure sh "$work/uninstall.sh" --sudo
unset FOREIGN_FILE
[[ ! -e "$work/sudo-calls" && -f "$record" ]]
# Noninteractive explicit elevation must never prompt. The fixture sudo
# always fails and must receive -n; default/--no-sudo never calls it.
printf 'blocked ancestor' >"$work/protected"
expect_failure sh "$ROOT/scripts/install.sh" --install-dir "$work/protected/bin" --no-sudo
[[ ! -e "$work/sudo-calls" ]]
expect_failure sh "$ROOT/scripts/install.sh" --install-dir "$work/protected/bin" --sudo < /dev/null
grep -Fq -- '-n mkdir -p' "$work/sudo-calls"
[[ -f "$work/protected" ]]

# macOS service-gate failure (fake launchctl) leaves plist and recovery files.
mkdir -p "$HOME/Library/LaunchAgents"
plist="$HOME/Library/LaunchAgents/com.illwill.cardbot.plist"
printf 'fixture plist' >"$plist"
export FAKE_OS=Darwin FAIL_UNLOAD=1
expect_failure sh "$work/uninstall.sh" --purge --yes --no-sudo
unset FAIL_UNLOAD FAKE_OS
[[ -f "$plist" && -f "$record" && -f "$work/replacement/cardbot" && -f "$XDG_CONFIG_HOME/cardbot/config.json" ]]
export FAKE_OS=Darwin FAIL_PREFS=1
expect_failure sh "$work/uninstall.sh" --no-sudo
unset FAIL_PREFS FAKE_OS
grep -q 'preference cleanup failed' "$work/failure.log"
[[ -f "$record" && -f "$work/replacement/cardbot" ]]

# Explicit record override never redirects the legacy watcher PID or lock.
export CARDBOT_STATE_DIR="$HOME/records"
mkdir -p "$CARDBOT_STATE_DIR"
new_record="$CARDBOT_STATE_DIR/install-path"
cp "$record" "$new_record"
printf '12345' >"$HOME/.cardbot/cardbot.pid"
printf 'lock identity' >"$HOME/.cardbot/cardbot.pid.lock"
printf '12345\n' >"$work/processes"
sh "$work/uninstall.sh" --dry-run --purge >"$work/preview"
grep -Fq "Daemon PID: $HOME/.cardbot/cardbot.pid" "$work/preview"
grep -Fq "[dry-run] remove $XDG_CONFIG_HOME/cardbot/config.json" "$work/preview"
export FAIL_KILL=1
expect_failure sh "$work/uninstall.sh" --purge --yes --no-sudo
unset FAIL_KILL
[[ -f "$new_record" && -f "$record" && -f "$work/replacement/cardbot" ]]
export FAKE_ARGS='/fixture/cardbot --dest /tmp/--daemon'
expect_failure sh "$work/uninstall.sh" --no-sudo
unset FAKE_ARGS
[[ $(wc -l <"$work/kill-calls") -eq 1 && -f "$record" ]]
printf 'custom log' >"$HOME/custom.log"
sh "$work/uninstall.sh" --purge --yes --no-sudo
[[ ! -e "$new_record" && -f "$record" && ! -e "$work/replacement/cardbot" && ! -e "$XDG_CONFIG_HOME/cardbot/config.json" && ! -e "$HOME/.config/cardbot/config.json" ]]
[[ -f "$HOME/custom.log" && -f "$HOME/.cardbot/cardbot.pid" && $(<"$HOME/.cardbot/cardbot.pid.lock") = 'lock identity' ]]
# Confirmed purge does not depend on parsing/saving malformed preferences.
export HOME="$work/purge-home" CARDBOT_STATE_DIR="$work/purge-home/.cardbot"
mkdir -p "$CARDBOT_STATE_DIR" "$HOME/bin" "$HOME/Library/Application Support/cardbot" "$HOME/Library/LaunchAgents"
cp "$work/binary" "$HOME/bin/cardbot"
printf '%s/bin/cardbot\n' "$HOME" >"$CARDBOT_STATE_DIR/install-path"
printf '{broken' >"$HOME/Library/Application Support/cardbot/config.json"
printf 'fixture plist' >"$HOME/Library/LaunchAgents/com.illwill.cardbot.plist"
export FAKE_OS=Darwin FAIL_PREFS=1
sh "$work/uninstall.sh" --purge --yes --no-sudo >"$work/purge-malformed-result" 2>&1
unset FAIL_PREFS FAKE_OS
[[ ! -e "$HOME/bin/cardbot" && ! -e "$CARDBOT_STATE_DIR/install-path" && ! -e "$HOME/Library/Application Support/cardbot/config.json" ]]
printf 'installer/uninstaller safety QA passed\n'
