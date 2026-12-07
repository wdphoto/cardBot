#!/usr/bin/env sh
set -eu

REPO="${REPO:-wdphoto/cardBot}"
VERSION="${VERSION:-latest}"
DEFAULT_INSTALL_DIR="/usr/local/bin"
EXPLICIT_INSTALL_DIR=0
[ -z "${INSTALL_DIR:-}" ] || EXPLICIT_INSTALL_DIR=1
INSTALL_DIR="${INSTALL_DIR:-$DEFAULT_INSTALL_DIR}"
SUDO_ALLOWED=0
NO_SUDO=0
DRY_RUN=0

usage() {
  cat <<'EOF'
cardBot installer

Usage:
  sh install.sh [options]

Options:
  --version <version>     Install a specific version (example: v0.0.11). Default: latest
  --install-dir <path>    Install directory. Default: /usr/local/bin, then ~/.local/bin if unavailable
  --repo <owner/repo>     GitHub repo. Default: wdphoto/cardBot
  --sudo                 Allow elevation if necessary (noninteractive uses sudo -n)
  --no-sudo              Never elevate (default)
  --dry-run              Show download, verification, install and record paths; no changes
  -h, --help             Show help

Examples:
  sh install.sh --dry-run
  sh install.sh --install-dir "$HOME/.local/bin" --no-sudo
  sh install.sh --sudo

CARDBOT_STATE_DIR overrides only the install-record directory (absolute path).
Run as your user, not with sudo sh. See https://github.com/wdphoto/cardBot
EOF
}

say() { printf '%s\n' "$*"; }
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
normalize_version() {
  case "$1" in latest|v*) printf '%s' "$1";; *) printf 'v%s' "$1";; esac
}

while [ "$#" -gt 0 ]; do
  case "$1" in
    --version|--install-dir|--repo)
      [ "$#" -ge 2 ] && [ -n "$2" ] || die "$1 requires a value"
      case "$1" in
        --version) VERSION="$2";;
        --install-dir) INSTALL_DIR="$2"; EXPLICIT_INSTALL_DIR=1;;
        --repo) REPO="$2";;
      esac
      shift 2;;
    --sudo) SUDO_ALLOWED=1; shift;;
    --no-sudo) NO_SUDO=1; shift;;
    --dry-run|-n) DRY_RUN=1; shift;;
    -h|--help) usage; exit 0;;
    *) die "unknown option: $1 (use --help)";;
  esac
done
[ "$SUDO_ALLOWED" -eq 0 ] || [ "$NO_SUDO" -eq 0 ] || die '--sudo and --no-sudo cannot be combined'
[ -z "${SUDO_UID:-}" ] || die 'run the installer as your login user, not sudo sh; use --sudo if needed'
valid_path "${HOME:-}" || die 'HOME must be an absolute single-line directory'
need_cmd awk
HOME="$(clean_path "$HOME")"
STATE_DIR="${CARDBOT_STATE_DIR:-$HOME/.cardbot}"
valid_path "$STATE_DIR" || die 'CARDBOT_STATE_DIR must be an absolute single-line directory'
STATE_DIR="$(clean_path "$STATE_DIR")"
INSTALL_RECORD="$STATE_DIR/install-path"
case "$INSTALL_DIR" in /*) ;; *) INSTALL_DIR="$(pwd -P)/$INSTALL_DIR";; esac
valid_path "$INSTALL_DIR" || die 'install directory must be a single-line path'

need_cmd uname
OS_RAW="$(uname -s)"
ARCH_RAW="$(uname -m)"
case "$OS_RAW" in Darwin) OS=darwin;; Linux) OS=linux;; *) die "unsupported OS: $OS_RAW";; esac
case "$ARCH_RAW" in arm64|aarch64) ARCH=arm64;; x86_64|amd64) ARCH=amd64;; *) die "unsupported architecture: $ARCH_RAW";; esac
VERSION="$(normalize_version "$VERSION")"
ASSET="cardbot-${OS}-${ARCH}"
BASE_URL="https://github.com/${REPO}/releases"
if [ "$VERSION" = latest ]; then
  BIN_URL="$BASE_URL/latest/download/$ASSET"; SUM_URL="$BASE_URL/latest/download/checksums.txt"
else
  BIN_URL="$BASE_URL/download/$VERSION/$ASSET"; SUM_URL="$BASE_URL/download/$VERSION/checksums.txt"
fi

say '==> cardBot installer'
say "Repo: $REPO"
say "Version: $VERSION"
say "Asset: $ASSET"
say "Install dir: $INSTALL_DIR"
if [ "$DRY_RUN" -eq 1 ]; then
  say "[dry-run] Would download: $BIN_URL"
  say "[dry-run] Would verify with: $SUM_URL"
  say "[dry-run] Would stage and atomically install to: $INSTALL_DIR/cardbot"
  if [ "$EXPLICIT_INSTALL_DIR" -eq 0 ] && [ "$SUDO_ALLOWED" -eq 0 ]; then
    say "[dry-run] If default directory is unavailable, use: $HOME/.local/bin/cardbot"
  fi
  say "[dry-run] Would record install at: $INSTALL_RECORD"
  say "[dry-run] Elevation allowed: $SUDO_ALLOWED"
  exit 0
fi

# Do not overwrite a directory, symlink or ambiguous old record.
check_record() {
  if [ -e "$INSTALL_RECORD" ] || [ -L "$INSTALL_RECORD" ]; then
    [ -f "$INSTALL_RECORD" ] && [ ! -L "$INSTALL_RECORD" ] || return 1
    old_record="$(read_record <"$INSTALL_RECORD")" || return 1
    valid_path "$old_record" && [ "${old_record##*/}" = cardbot ] || return 1
  fi
}
check_record || die "unsafe or ambiguous install record at $INSTALL_RECORD; inspect it before retrying"
record_present=0
record_before=""
if [ -e "$INSTALL_RECORD" ]; then
  record_present=1
  record_before="$(read_record <"$INSTALL_RECORD")" || die "cannot read $INSTALL_RECORD"
fi
record_unchanged() {
  check_record || return 1
  if [ "$record_present" -eq 0 ]; then [ ! -e "$INSTALL_RECORD" ] && [ ! -L "$INSTALL_RECORD" ]
  else [ -f "$INSTALL_RECORD" ] && [ "$(read_record <"$INSTALL_RECORD")" = "$record_before" ]; fi
}
for tool in curl mktemp install awk grep mv; do need_cmd "$tool"; done
if command -v shasum >/dev/null 2>&1; then CHECKSUM_CMD=shasum
elif command -v sha256sum >/dev/null 2>&1; then CHECKSUM_CMD=sha256sum
else die 'missing checksum tool (need shasum or sha256sum)'; fi

# Only an explicitly enabled elevation path can invoke sudo. Noninteractive
# shells (including curl|sh) never prompt for a password.
privileged=0
as_installer() {
  if [ "$privileged" -eq 0 ]; then "$@"; return; fi
  if [ -t 0 ] && [ -t 2 ]; then sudo "$@"; else sudo -n "$@"; fi
}
# Find the nearest existing ancestor to distinguish missing parents from an
# unavailable install directory without attempting an elevated operation.
can_create_dir() {
  ancestor="$1"
  while [ ! -e "$ancestor" ] && [ ! -L "$ancestor" ]; do ancestor="$(dirname "$ancestor")"; done
  [ -d "$ancestor" ] && [ -w "$ancestor" ] && [ -x "$ancestor" ]
}
if ! can_create_dir "$INSTALL_DIR"; then
  if [ "$SUDO_ALLOWED" -eq 1 ]; then need_cmd sudo; privileged=1
  elif [ "$EXPLICIT_INSTALL_DIR" -eq 0 ]; then
    INSTALL_DIR="$HOME/.local/bin"
    say "==> Default directory unavailable; falling back to: $INSTALL_DIR"
  else die "cannot write $INSTALL_DIR; select a writable directory or use --sudo"; fi
fi

TMP_DIR="$(mktemp -d 2>/dev/null || mktemp -d -t cardbot-install)"
stage=""
record_tmp=""
cleanup() {
  [ -z "$stage" ] || as_installer rm -f "$stage" || printf 'Warning: retained staging file %s\n' "$stage" >&2
  [ -z "$record_tmp" ] || rm -f "$record_tmp" || printf 'Warning: retained record temporary %s\n' "$record_tmp" >&2
  rm -rf "$TMP_DIR"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
BIN_PATH="$TMP_DIR/$ASSET"
SUM_PATH="$TMP_DIR/checksums.txt"
say '==> Downloading binary'
curl -fsSL -o "$BIN_PATH" "$BIN_URL" || die 'binary download failed'
say '==> Downloading checksums'
curl -fsSL -o "$SUM_PATH" "$SUM_URL" || die 'checksum download failed'
EXPECTED_SUM="$(awk -v f="$ASSET" '{name=$2; gsub(/^\*/, "", name); if (name==f) {print $1; exit}}' "$SUM_PATH")"
[ -n "$EXPECTED_SUM" ] || die "could not find checksum for $ASSET"
if [ "$CHECKSUM_CMD" = shasum ]; then sum_line="$(shasum -a 256 "$BIN_PATH")" || die 'checksum calculation failed'
else sum_line="$(sha256sum "$BIN_PATH")" || die 'checksum calculation failed'; fi
ACTUAL_SUM="${sum_line%% *}"
[ "$ACTUAL_SUM" = "$EXPECTED_SUM" ] || die "checksum mismatch for $ASSET"
say '==> Checksum verified'

as_installer mkdir -p "$INSTALL_DIR" || die "could not create install directory $INSTALL_DIR"
target_dir="$(CDPATH='' cd -P "$INSTALL_DIR" && pwd -P)" || die "could not resolve install directory $INSTALL_DIR"
valid_path "$target_dir" || die 'resolved install path cannot be recorded'
target_bin="$target_dir/cardbot"
check_target() {
  if [ -e "$target_bin" ] || [ -L "$target_bin" ]; then
    [ -f "$target_bin" ] && [ ! -L "$target_bin" ] && [ -x "$target_bin" ] || return 1
    old_version="$("$target_bin" --version </dev/null 2>/dev/null)" || return 1
    printf '%s\n' "$old_version" | grep -q '^cardbot ' || return 1
  fi
}
check_target || die "refusing to replace an unverified or nonregular file at $target_bin"
stage="$(as_installer mktemp "$target_dir/.cardbot-install.XXXXXX")" || die "could not stage binary in $target_dir"
as_installer install -m 755 "$BIN_PATH" "$stage" || die "could not prepare binary; previous destination retained at $target_bin"
new_version="$("$stage" --version </dev/null)" || die 'downloaded binary did not report its version'
printf '%s\n' "$new_version" | grep -q '^cardbot ' || die 'downloaded binary did not identify as cardbot'
check_target || die "destination changed before replacement: $target_bin"
as_installer mv -f "$stage" "$target_bin" || die "could not publish binary at $target_bin"
stage=""

# Publication and the user-owned record are separate steps. Never claim
# complete installation when the binary is present but its record failed.
if ! (umask 077; mkdir -p "$STATE_DIR") || ! record_unchanged; then
  die "binary installed at $target_bin, but could not prepare install record $INSTALL_RECORD; retain this path for uninstall"
fi
record_tmp="$(mktemp "$INSTALL_RECORD.tmp.XXXXXX")" || die "binary installed at $target_bin, but could not stage install record $INSTALL_RECORD"
if ! printf '%s\n' "$target_bin" >"$record_tmp" || ! record_unchanged || ! mv -f "$record_tmp" "$INSTALL_RECORD"; then
  die "binary installed at $target_bin, but could not save install record $INSTALL_RECORD; retain this path for uninstall"
fi
record_tmp=""
say "==> Installed: $target_bin"
say "$new_version"
say "Install record: $INSTALL_RECORD"
case ":$PATH:" in *":$target_dir:"*) ;; *) say "Note: $target_dir is not in PATH";; esac
