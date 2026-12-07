#!/usr/bin/env sh
set -eu

LABEL="com.illwill.cardbot"
SUDO_ALLOWED=0
NO_SUDO=0
DRY_RUN=0
PURGE=0
YES=0
EXTRA_INSTALL_DIR=""

usage() {
  cat <<'EOF'
cardBot uninstaller

Usage:
  sh uninstall.sh [options]

Options:
  --install-dir <path>  Additional known directory to check for cardbot
  --sudo                Allow elevation for known/explicit binary paths (noninteractive sudo -n)
  --no-sudo             Never elevate (default)
  --purge               Also remove named settings and default logs (requires --yes)
  --yes                 Confirm the named purge scope
  --dry-run, -n         Show conditional actions and exact paths without executing them
  -h, --help            Show help

Examples:
  sh uninstall.sh --dry-run --purge
  sh uninstall.sh --no-sudo
  sh uninstall.sh --purge --yes
  sh uninstall.sh --install-dir "$HOME/.local/bin" --no-sudo

CARDBOT_STATE_DIR overrides only the install record; use the same value as
at installation. PID, lock and default logs remain under $HOME/.cardbot.
Custom logs, media, receipts and the daemon lock are not deleted.
Run as your login user. See https://github.com/wdphoto/cardBot
EOF
}

say() { printf '%s\n' "$*"; }
warn() { printf 'Warning: %s\n' "$*" >&2; }
die() { printf 'Error: %s\n' "$*" >&2; exit 1; }
need_cmd() { command -v "$1" >/dev/null 2>&1 || die "missing required command: $1"; }
valid_path() {
  case "$1" in /*) ;; *) return 1;; esac
  case "$1" in *'
'*|*"$(printf '\r')"*) return 1;; esac
}
# Match Go's filepath.Join/cleaning for absolute state overrides. This is
# lexical, does not follow symlinks, and does not create missing directories.
clean_path() {
  printf '%s\n' "$1" | awk -F/ '{
    n=0; for(i=1;i<=NF;i++) {
      if($i=="" || $i==".") continue
      if($i=="..") { if(n>0)n--; continue }
      part[++n]=$i
    }
    if(n==0) print "/"; else { for(i=1;i<=n;i++)printf "/%s",part[i];printf "\n" }
  }'
}
read_record() {
  line=""; extra=""
  IFS= read -r line || [ -n "$line" ] || return 1
  if IFS= read -r extra || [ -n "$extra" ]; then return 1; fi
  printf '%s' "$line"
}

while [ "$#" -gt 0 ]; do
  case "$1" in
    --install-dir) [ "$#" -ge 2 ] && [ -n "$2" ] || die '--install-dir requires a value'; EXTRA_INSTALL_DIR="$2"; shift 2;;
    --sudo) SUDO_ALLOWED=1; shift;;
    --no-sudo) NO_SUDO=1; shift;;
    --purge) PURGE=1; shift;;
    --yes|-y) YES=1; shift;;
    --dry-run|-n) DRY_RUN=1; shift;;
    -h|--help) usage; exit 0;;
    *) die "unknown option: $1 (use --help)";;
  esac
done
[ "$SUDO_ALLOWED" -eq 0 ] || [ "$NO_SUDO" -eq 0 ] || die '--sudo and --no-sudo cannot be combined'
[ "$YES" -eq 0 ] || [ "$PURGE" -eq 1 ] || die '--yes requires --purge'
[ "$PURGE" -eq 0 ] || [ "$YES" -eq 1 ] || [ "$DRY_RUN" -eq 1 ] || die 'purge deletes settings and logs; inspect --purge --dry-run, then use --purge --yes'
[ -z "${SUDO_UID:-}" ] || die 'run the uninstaller as your login user, not sudo sh; use --sudo if needed'
valid_path "${HOME:-}" || die 'HOME must be an absolute single-line directory'
need_cmd awk
HOME="$(clean_path "$HOME")"
STATE_DIR="${CARDBOT_STATE_DIR:-$HOME/.cardbot}"
valid_path "$STATE_DIR" || die 'CARDBOT_STATE_DIR must be an absolute single-line directory'
STATE_DIR="$(clean_path "$STATE_DIR")"
INSTALL_RECORD="$STATE_DIR/install-path"
RUNTIME_DIR="$HOME/.cardbot"
PID_FILE="$RUNTIME_DIR/cardbot.pid"
MAC_CONFIG="$HOME/Library/Application Support/cardbot/config.json"
LINUX_CONFIG="$HOME/.config/cardbot/config.json"
need_cmd uname
need_cmd id
OS_RAW="$(uname -s)"
UID_NUM="$(id -u)"
case "$OS_RAW" in
  Darwin) CONFIG_PATH="$MAC_CONFIG";;
  Linux)
    config_dir="${XDG_CONFIG_HOME:-$HOME/.config}"
    valid_path "$config_dir" || die 'XDG_CONFIG_HOME must be an absolute single-line directory'
    CONFIG_PATH="$(clean_path "$config_dir/cardbot/config.json")";;
  *) die "unsupported OS: $OS_RAW";;
esac
PLIST="$HOME/Library/LaunchAgents/$LABEL.plist"
EXTRA_BIN=""
if [ -n "$EXTRA_INSTALL_DIR" ]; then
  case "$EXTRA_INSTALL_DIR" in /*) ;; *) EXTRA_INSTALL_DIR="$(pwd -P)/$EXTRA_INSTALL_DIR";; esac
  valid_path "$EXTRA_INSTALL_DIR" || die 'install directory must be a single-line path'
  if [ -d "$EXTRA_INSTALL_DIR" ]; then
    EXTRA_INSTALL_DIR="$(CDPATH='' cd -P "$EXTRA_INSTALL_DIR" && pwd -P)" || die 'could not resolve explicit install directory'
  fi
  EXTRA_BIN="$EXTRA_INSTALL_DIR/cardbot"
fi

RECORDED_BIN=""
record_present=0
record_before=""
if [ -e "$INSTALL_RECORD" ] || [ -L "$INSTALL_RECORD" ]; then
  [ -f "$INSTALL_RECORD" ] && [ ! -L "$INSTALL_RECORD" ] && [ -r "$INSTALL_RECORD" ] || die "unsafe or unreadable install record: $INSTALL_RECORD"
  record_present=1
  record_before="$(cat "$INSTALL_RECORD")" || die "cannot read $INSTALL_RECORD"
  if ! RECORDED_BIN="$(read_record <"$INSTALL_RECORD")"; then RECORDED_BIN=""; fi
  if ! valid_path "$RECORDED_BIN" || [ "${RECORDED_BIN##*/}" != cardbot ]; then
    warn "ambiguous install record at $INSTALL_RECORD; not using it as a path."
    [ -n "$EXTRA_BIN" ] || die 'Re-run with --install-dir /absolute/path/to/the/known/install/directory.'
    RECORDED_BIN=""
  fi
fi
CB_BIN="$(command -v cardbot 2>/dev/null || true)"
if ! valid_path "$CB_BIN"; then CB_BIN=""; fi
LEGACY_LOCAL="/usr/local/bin/cardbot"
LEGACY_BREW="/opt/homebrew/bin/cardbot"
USER_BIN="$HOME/.local/bin/cardbot"

say '==> cardBot uninstaller'
say "Install record: $INSTALL_RECORD"
if [ "$INSTALL_RECORD" != "$RUNTIME_DIR/install-path" ]; then say "Legacy record retained: $RUNTIME_DIR/install-path"; fi
say "Daemon PID: $PID_FILE (lock retained at $PID_FILE.lock)"

preview_candidate() { [ -z "$1" ] || say "[dry-run] remove $1 if verified as cardbot and authorized"; }
preview_purge() {
  say "[dry-run] remove $CONFIG_PATH"
  [ "$MAC_CONFIG" = "$CONFIG_PATH" ] || say "[dry-run] remove $MAC_CONFIG"
  [ "$LINUX_CONFIG" = "$CONFIG_PATH" ] || say "[dry-run] remove $LINUX_CONFIG"
  say "[dry-run] remove $RUNTIME_DIR/cardbot.log"
  say "[dry-run] remove $RUNTIME_DIR/cardbot.log.old"
}
if [ "$DRY_RUN" -eq 1 ]; then
  if [ "$OS_RAW" = Darwin ]; then say "[dry-run] unload $LABEL and confirm absence; remove $PLIST if safe"; fi
  say '[dry-run] verify watcher/process absence (stop only a confirmed recorded watcher) before deletion'
  for candidate in "$RECORDED_BIN" "$CB_BIN" "$LEGACY_LOCAL" "$USER_BIN" "$LEGACY_BREW" "$EXTRA_BIN"; do preview_candidate "$candidate"; done
  [ "$PURGE" -eq 0 ] || preview_purge
  say "[dry-run] remove $INSTALL_RECORD only after required cleanup succeeds"
  say "[dry-run] Elevation allowed: $SUDO_ALLOWED"
  exit 0
fi

for tool in grep ps pgrep stat; do need_cmd "$tool"; done
# A successful probe is compatibility evidence, not elevation authorization.
is_cardbot_binary() {
  [ -n "$1" ] && [ -f "$1" ] && [ ! -L "$1" ] && [ -x "$1" ] || return 1
  version_output="$("$1" --version </dev/null 2>/dev/null)" || return 1
  printf '%s\n' "$version_output" | grep -q '^cardbot '
}
owner() {
  if [ "$OS_RAW" = Darwin ]; then stat -f '%u' "$1"; else stat -c '%u' "$1"; fi
}
can_elevate_binary() {
  [ "$SUDO_ALLOWED" -eq 1 ] || return 1
  case "$1" in "$LEGACY_LOCAL"|"$LEGACY_BREW") return 0;; esac
  [ -n "$EXTRA_BIN" ] && [ "$1" = "$EXTRA_BIN" ]
}
elevate() {
  command -v sudo >/dev/null 2>&1 || return 1
  if [ -t 0 ] && [ -t 2 ]; then sudo "$@"; else sudo -n "$@"; fi
}
remove_owned_file() {
  file="$1"
  if [ ! -e "$file" ] && [ ! -L "$file" ]; then return 0; fi
  if [ -d "$file" ] && [ ! -L "$file" ]; then warn "not removing directory at file path $file"; return 1; fi
  if rm -f "$file" && [ ! -e "$file" ] && [ ! -L "$file" ]; then say "Removed: $file"; return 0; fi
  warn "could not remove $file"
  return 1
}
remove_cardbot_candidate() {
  file="$1"; required="$2"
  [ -n "$file" ] || return 0
  if [ ! -e "$file" ] && [ ! -L "$file" ]; then return 0; fi
  if ! is_cardbot_binary "$file"; then
    warn "not removing unverified cardbot candidate: $file"
    [ "$required" -eq 0 ]; return
  fi
  if file_uid="$(owner "$file")"; then
    if [ "$file_uid" = "$UID_NUM" ] && rm -f "$file" && [ ! -e "$file" ] && [ ! -L "$file" ]; then say "Removed: $file"; return 0; fi
    if can_elevate_binary "$file" && elevate rm -f "$file" && [ ! -e "$file" ] && [ ! -L "$file" ]; then say "Removed (sudo): $file"; return 0; fi
  else
    warn "cannot determine owner of $file"
  fi
  if [ "$required" -eq 0 ] && { [ -n "$RECORDED_BIN" ] || [ -n "$EXTRA_BIN" ]; }; then
    warn "optional verified candidate retained: $file (select it with --install-dir and --sudo if needed)"
    optional_retained=1
    return 0
  fi
  warn "could not remove verified binary $file (explicit --install-dir and --sudo may be required)"
  return 1
}

# Complete service/process gates before deleting any payload, settings or
# recovery records. No best-effort bootout masking, broad pkill or lock unlink.
unload_agent() {
  [ "$OS_RAW" = Darwin ] || return 0
  need_cmd launchctl
  job="gui/$UID_NUM/$LABEL"
  # Prefer the installed application's settings-aware operation when the
  # candidate can be identified. Its errors (including preference save) matter.
  agent_bin=""
  if [ "$PURGE" -eq 0 ]; then
    for candidate in "$CB_BIN" "$RECORDED_BIN" "$EXTRA_BIN" "$LEGACY_LOCAL" "$USER_BIN" "$LEGACY_BREW"; do
      if is_cardbot_binary "$candidate"; then agent_bin="$candidate"; break; fi
    done
  fi
  # Verify absence before asking even an older installed binary to touch the
  # plist. Old clients may not have the current failure-reporting contract.
  if [ -e "$PLIST" ] || [ -L "$PLIST" ]; then
    [ -f "$PLIST" ] && [ ! -L "$PLIST" ] || { warn "unsafe LaunchAgent path $PLIST"; return 1; }
  fi
  launchctl bootout "$job" || warn "bootout failed for $job; checking actual service state"
  if probe="$(launchctl print "$job" 2>&1)"; then warn "service still loaded: $job"; return 1; fi
  case "$probe" in *"Could not find service \"$LABEL\" in domain"*) ;; *) warn "could not confirm service absence: $probe"; return 1;; esac
  if [ "$PURGE" -eq 1 ]; then
    # Purge is explicit permission to remove even malformed preferences.
    # Do not make their successful parsing/saving a precondition to removal.
    say 'Login job absent; saved preferences unchanged until confirmed purge.'
  elif [ -n "$agent_bin" ]; then
    "$agent_bin" uninstall-daemon </dev/null || { warn 'job absent but daemon preference cleanup failed; inspect daemon status before retrying'; return 1; }
  else
    warn 'no usable cardbot binary to update saved login preferences; config retained'
  fi
  remove_owned_file "$PLIST" || return 1
  return 0
}

# pgrep is a read-only observation of this user's processes. If there is any
# other active cardbot (including a foreground session), leave it and fail.
read_processes() {
  processes=""
  if processes="$(pgrep -u "$UID_NUM" -x cardbot)"; then return 0; else status=$?; fi
  if [ "$status" -eq 1 ]; then processes=""; return 0; fi
  warn 'could not inspect cardbot processes'; return 1
}
# Only the unambiguous watcher shapes are signalled. ps flattens argv;
# ambiguous commands/paths must be stopped by the operator, not guessed.
recorded_watcher() {
  watcher_uid="$(ps -p "$1" -o uid= | awk '{$1=$1;print}')" || return 1
  [ "$watcher_uid" = "$UID_NUM" ] || return 1
  comm="$(ps -p "$1" -o comm=)" || return 1
  [ "${comm##*/}" = cardbot ] || return 1
  line="$(ps -p "$1" -o args=)" || return 1
  set -f
  # shellcheck disable=SC2086 # ps returns a flattened command line; reject ambiguous shapes below.
  set -- $line
  set +f
  [ "$#" -ge 2 ] && [ "${1##*/}" = cardbot ] || return 1
  shift
  case "$1" in
    --daemon|--daemon=true) [ "$#" -eq 1 ];;
    daemon) [ "$#" -eq 2 ] && [ "$2" = run ];;
    *) return 1;;
  esac
}
stop_recorded_daemon() {
  read_processes || return 1
  pid=""
  if [ -f "$PID_FILE" ] && [ ! -L "$PID_FILE" ]; then pid="$(cat "$PID_FILE")" || return 1; fi
  if [ -z "$processes" ]; then
    # A renamed watcher or reused recorded PID is not proof of absence.
    # Never signal it or guess ownership; request manual inspection instead.
    case "$pid" in ''|0*|*[!0-9]*) return 0;; esac
    if observed="$(ps -p "$pid" -o comm=)"; then
      warn "recorded PID $pid is still active ($observed); inspect it before retrying"
      return 1
    else
      status=$?
      [ "$status" -eq 1 ] || { warn "could not inspect recorded PID $pid"; return 1; }
    fi
    return 0
  fi
  case "$pid" in ''|0*|*[!0-9]*) warn "active cardbot process(es); no trustworthy recorded PID at $PID_FILE"; return 1;; esac
  # Refuse multiple/other processes before sending a signal. No PID alone
  # can establish ownership; check by user/name and watcher role as well.
  if [ "$processes" != "$pid" ] || ! recorded_watcher "$pid"; then
    warn 'active cardbot session or ambiguous watcher; stop it normally and retry'
    return 1
  fi
  # External kill (rather than shell builtin) is injectable for fixture QA.
  if ! env kill -TERM "$pid"; then warn "could not stop watcher PID $pid"; return 1; fi
  n=0
  while [ "$n" -lt 5 ]; do
    read_processes || return 1
    [ -n "$processes" ] || return 0
    sleep 1
    n=$((n+1))
  done
  warn "watcher PID $pid or another cardbot still active; retained installation"
  return 1
}

unload_agent || die 'login cleanup incomplete; binaries, settings and install record retained'
stop_recorded_daemon || die 'process cleanup incomplete; binaries, settings and install record retained (login job may already be removed)'

failed=0
optional_retained=0
remove_cardbot_candidate "$RECORDED_BIN" 1 || failed=1
remove_cardbot_candidate "$EXTRA_BIN" 1 || failed=1
for candidate in "$CB_BIN" "$LEGACY_LOCAL" "$USER_BIN" "$LEGACY_BREW"; do
  [ "$candidate" != "$RECORDED_BIN" ] && [ "$candidate" != "$EXTRA_BIN" ] || continue
  remove_cardbot_candidate "$candidate" 0 || failed=1
done
[ "$failed" -eq 0 ] || die "binary cleanup incomplete; retained install record $INSTALL_RECORD"

if [ "$PURGE" -eq 1 ]; then
  say '==> Purging named settings and default logs'
  remove_owned_file "$CONFIG_PATH" || failed=1
  [ "$MAC_CONFIG" = "$CONFIG_PATH" ] || remove_owned_file "$MAC_CONFIG" || failed=1
  [ "$LINUX_CONFIG" = "$CONFIG_PATH" ] || remove_owned_file "$LINUX_CONFIG" || failed=1
  remove_owned_file "$RUNTIME_DIR/cardbot.log" || failed=1
  remove_owned_file "$RUNTIME_DIR/cardbot.log.old" || failed=1
  [ "$failed" -eq 0 ] || die "purge incomplete; retained install record $INSTALL_RECORD"
fi
if [ -e "$INSTALL_RECORD" ] || [ -L "$INSTALL_RECORD" ]; then
  [ "$record_present" -eq 1 ] && [ -f "$INSTALL_RECORD" ] && [ ! -L "$INSTALL_RECORD" ] && [ "$(cat "$INSTALL_RECORD")" = "$record_before" ] ||
    die "install record changed during cleanup; retained $INSTALL_RECORD"
  remove_owned_file "$INSTALL_RECORD" || die 'install record cleanup incomplete'
fi
if [ "$optional_retained" -eq 1 ]; then say '==> Required uninstall cleanup complete; optional verified candidates retained (see warnings).'
else say '==> Uninstall complete'; fi
if [ "$PURGE" -eq 1 ]; then say 'Named config/default log files removed (or already absent).'
else say 'Settings and logs retained; use --purge --yes to remove named settings/default logs.'; fi
say 'Daemon PID/lock and custom logs are not removed by this script.'
