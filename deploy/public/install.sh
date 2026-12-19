#!/usr/bin/env bash
# OpenRMM agent installer (Linux/macOS).
set -euo pipefail
# Only the system's own tools. This runs as root, and `sudo` on macOS keeps
# the caller's PATH, where Homebrew's directories usually come first: they
# belong to an ordinary account, which could otherwise put an openssl or curl
# there for root to run, and to answer the signature checks below.
PATH=/usr/sbin:/usr/bin:/sbin:/bin
export PATH

SERVER=""; TOKEN=""; UPDATE_PUBLIC_KEY=""; MANIFEST_PUBLIC_KEY=""; LAB_MODE=0; REQUIRE_TLS=0; RESET_IDENTITY=0; MACOS_BUNDLE=""
while [ $# -gt 0 ]; do
  case "$1" in
    --server) [ $# -ge 2 ] || { echo "error: --server needs a value"; exit 2; }; SERVER="$2"; shift 2;;
    --token) [ $# -ge 2 ] || { echo "error: --token needs a value"; exit 2; }; TOKEN="$2"; shift 2;;
    --site) [ $# -ge 2 ] || { echo "error: --site needs a value"; exit 2; }; shift 2;;
    --update-public-key) [ $# -ge 2 ] || { echo "error: --update-public-key needs a value"; exit 2; }; UPDATE_PUBLIC_KEY="${UPDATE_PUBLIC_KEY:+$UPDATE_PUBLIC_KEY,}$2"; shift 2;;
    # The manifest's ECDSA P-256 key(s): what lets a stock macOS (LibreSSL) or
    # OpenSSL 1.1 check the download, since only OpenSSL 3 checks Ed25519.
    --manifest-public-key) [ $# -ge 2 ] || { echo "error: --manifest-public-key needs a value"; exit 2; }; MANIFEST_PUBLIC_KEY="${MANIFEST_PUBLIC_KEY:+$MANIFEST_PUBLIC_KEY,}$2"; shift 2;;
    --require-tls) REQUIRE_TLS=1; shift;;
    --lab-mode) LAB_MODE=1; shift;;
    --reset-identity) RESET_IDENTITY=1; shift;;
    # macOS only, ignored elsewhere so one command line serves a mixed fleet.
    --macos-bundle) [ $# -ge 2 ] || { echo "error: --macos-bundle needs a value"; exit 2; }; MACOS_BUNDLE="$2"; shift 2;;
    *) echo "error: unknown argument: $1"; exit 2;;
  esac
done
[ -n "$SERVER" ] || { echo "error: --server is required"; exit 1; }
[ -n "$TOKEN" ] || { echo "error: --token is required"; exit 1; }
SERVER="${SERVER%/}"
case "$MACOS_BUNDLE" in
  ""|signed|adhoc) ;;
  *) echo "error: --macos-bundle must be 'signed' or 'adhoc'"; exit 2;;
esac

if [ "$REQUIRE_TLS" = "1" ]; then
  case "$SERVER" in https://*) ;; *) echo "error: --require-tls needs an https:// server URL"; exit 1;; esac
fi

if [ "$LAB_MODE" = "0" ]; then
  case "$SERVER" in https://*) ;; *) echo "error: production install requires an https:// server; use --lab-mode only in an isolated lab"; exit 1;; esac
  [ -n "$UPDATE_PUBLIC_KEY" ] || { echo "error: production install requires --update-public-key"; exit 1; }
fi
command -v curl >/dev/null || { echo "error: curl is required"; exit 1; }
command -v openssl >/dev/null || { echo "error: OpenSSL is required for checksum/signature verification"; exit 1; }
# Checked before anything is written. Without it the install failed halfway
# through with a bare "mkdir: /etc/rmm-agent: Permission denied"; install.ps1
# has always refused up front, and this is the same contract.
[ "$(id -u)" = "0" ] || { echo "error: run as root (e.g. sudo bash $0 ...)"; exit 1; }

# --update-public-key may be given several times (or comma/space separated). During
# a key rotation an operator pins the new key alongside the old one; a signature is
# accepted if it verifies under any pinned key, so the fleet converges without a
# reinstall. Split the list into an array of trusted keys.
PUBLIC_KEYS=()
if [ -n "$UPDATE_PUBLIC_KEY" ]; then
  _oldifs="$IFS"; IFS=', ;'
  set -f
  # shellcheck disable=SC2086
  for _k in $UPDATE_PUBLIC_KEY; do [ -n "$_k" ] && PUBLIC_KEYS+=("$_k"); done
  set +f
  IFS="$_oldifs"
fi
# Counted as they are taken, for the same bash 3.2 reason as below.
MANIFEST_KEYS=(); MANIFEST_KEY_COUNT=0
if [ -n "$MANIFEST_PUBLIC_KEY" ]; then
  _oldifs="$IFS"; IFS=', ;'
  set -f
  # shellcheck disable=SC2086
  for _k in $MANIFEST_PUBLIC_KEY; do
    [ -n "$_k" ] || continue
    MANIFEST_KEYS+=("$_k"); MANIFEST_KEY_COUNT=$((MANIFEST_KEY_COUNT + 1))
  done
  set +f
  IFS="$_oldifs"
fi

# Ed25519 verification needs OpenSSL 3; SHA-256 does not. Requiring it up front
# refused to run on a stock macOS, which ships LibreSSL as /usr/bin/openssl —
# even in lab mode, where no key is pinned and no signature is ever checked. A
# production install always pins a key, so this still cannot be skipped there.
# Tested through the variable rather than ${#PUBLIC_KEYS[@]}: macOS ships bash
# 3.2, where an empty array expansion under `set -u` is an unbound variable.
#
# Without OpenSSL 3 — a stock macOS ships LibreSSL, Ubuntu 20.04 and RHEL 8
# OpenSSL 1.1 — the download is checked through the manifest's second
# signature, ECDSA P-256, which those do check: the console's install command
# carries its key (--manifest-public-key). The agent still pins the Ed25519 key
# and checks every update with it in-process, which needs no OpenSSL at all.
# With PATH limited to the system's directories, that is every Mac: Homebrew's
# OpenSSL 3 lives in a directory an ordinary account owns.
# OpenSSL 3 or later, read from the version line. A case rather than a pipe
# into "grep -q", the form shellcheck asks for under pipefail (SC2337).
openssl_is_3_or_later() {
  case "$(openssl version)" in
    "OpenSSL "[3-9].* | "OpenSSL "[1-9][0-9].*) return 0 ;;
  esac
  return 1
}
VERIFY_WITH=""
if [ -n "$UPDATE_PUBLIC_KEY" ]; then
  if openssl_is_3_or_later; then
    VERIFY_WITH=ed25519
  elif [ "$MANIFEST_KEY_COUNT" -gt 0 ]; then
    VERIFY_WITH=p256
  else
    echo "error: the system's OpenSSL cannot check the Ed25519 update signature"
    echo "       (found: $(openssl version)), and no --manifest-public-key was given."
    echo "       Copy the install command again from a current console: it carries the"
    echo "       manifest key, which this OpenSSL can check. Omit --update-public-key only in a lab."
    exit 1
  fi
fi

# write_pubkey_der <base64-key> <out-file>: wrap a raw Ed25519 key in DER SPKI.
write_pubkey_der() {
  printf '\060\052\060\005\006\003\053\145\160\003\041\000' > "$2"
  printf '%s' "$1" | openssl base64 -d -A >> "$2" 2>/dev/null || return 1
  [ "$(wc -c < "$2" | tr -d ' ')" = "44" ]
}

# write_manifest_pem <base64-spki> <out-file>: an ECDSA public key as PEM, the
# form every OpenSSL and LibreSSL reads.
write_manifest_pem() {
  case "$1" in ""|*[!A-Za-z0-9+/=]*) return 1;; esac
  { echo "-----BEGIN PUBLIC KEY-----"; printf '%s\n' "$1" | fold -w 64; echo "-----END PUBLIC KEY-----"; } > "$2"
}

# verify_manifest_p256 <manifest> <signature-der>: succeed if any pinned manifest
# key verifies the ECDSA P-256 signature over the manifest.
verify_manifest_p256() {
  local _pem="${TMP_DIR}/manifest-key.pem" _key
  for _key in "${MANIFEST_KEYS[@]}"; do
    write_manifest_pem "$_key" "$_pem" || { echo "error: manifest public key is not valid base64"; exit 1; }
    if openssl dgst -sha256 -verify "$_pem" -signature "$2" "$1" >/dev/null 2>&1; then
      return 0
    fi
  done
  return 1
}

# verify_under_any_key <digest-file> <signature-file>: succeed if any pinned key verifies.
verify_under_any_key() {
  local _der="${TMP_DIR}/verify.der" _key
  for _key in "${PUBLIC_KEYS[@]}"; do
    write_pubkey_der "$_key" "$_der" || { echo "error: update public key is not a valid 32-byte base64 key"; exit 1; }
    if openssl pkeyutl -verify -pubin -inkey "$_der" -keyform DER -rawin -in "$1" -sigfile "$2" >/dev/null 2>&1; then
      return 0
    fi
  done
  return 1
}

OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
case "$OS" in linux|darwin) ;; *) echo "error: unsupported OS: $OS"; exit 1;; esac
ARCH="$(uname -m)"
case "$ARCH" in x86_64|amd64) ARCH=amd64;; aarch64|arm64) ARCH=arm64;; *) echo "error: unsupported architecture: $ARCH"; exit 1;; esac
BIN="rmm-agent-${OS}-${ARCH}"
WS="$(printf '%s' "$SERVER" | sed -e 's#^https#wss#' -e 's#^http#ws#')"
# A service running as root must not execute a binary from a directory somebody
# else can write to. On macOS /usr/local is routinely handed to the logged-in
# admin by Homebrew, which would let a process without root replace the agent
# launchd runs as root — so the agent lives in a directory this installer owns.
# Linux keeps /usr/local/bin, which is root-owned there; the guard below checks
# it rather than assuming it.
LEGACY_DEST=""
if [ "$OS" = "darwin" ]; then
  DEST_DIR="/usr/local/libexec/openrmm"
  LEGACY_DEST="/usr/local/bin/rmm-agent"
else
  DEST_DIR="/usr/local/bin"
fi
DEST="${DEST_DIR}/rmm-agent"
MIGRATE_FROM=""
STATE_DIR="/etc/rmm-agent"; STATE="${STATE_DIR}/state.json"; HEALTH="${STATE_DIR}/health.json"
# A Mac takes the agent in the same variant as its remote-desktop bundle: signed
# with the project's certificate, or ad hoc (see --macos-bundle, recorded at the
# end). The choice given now, else the one this Mac was installed with, else the
# signed one, under the name every earlier release published it as.
if [ "$OS" = "darwin" ]; then
  MACOS_VARIANT="$MACOS_BUNDLE"
  if [ -z "$MACOS_VARIANT" ] && [ -f "${STATE_DIR}/remote-bundle" ]; then
    MACOS_VARIANT="$(cat "${STATE_DIR}/remote-bundle" 2>/dev/null || true)"
    # Trimmed at both ends only, as the agent reads it.
    MACOS_VARIANT="${MACOS_VARIANT#"${MACOS_VARIANT%%[![:space:]]*}"}"
    MACOS_VARIANT="${MACOS_VARIANT%"${MACOS_VARIANT##*[![:space:]]}"}"
  fi
  if [ "$MACOS_VARIANT" = "adhoc" ]; then
    BIN="${BIN}.adhoc"
  fi
fi
# Which server the enrolment in state.json belongs to. The state itself does not
# say, and a computer moved to another console otherwise keeps the first one's
# credentials (see the check before the download).
SERVER_FILE="${STATE_DIR}/server"; SERVER_FILE_BACKUP="${SERVER_FILE}.install-old"; HAD_SERVER_FILE=0
ENROLLED_NOW=0; AGENT_STARTED=0; LOG_START=0
BACKUP="${DEST}.install-old"; SIGNATURE_PATH="${DEST}.sig"; SIGNATURE_BACKUP="${SIGNATURE_PATH}.install-old"
STATE_BACKUP="${STATE}.install-old"; OUTBOX_BACKUP="${STATE}.outbox.install-old"
TMP_DIR=""; TRANSACTION_STARTED=0; SWAPPED=0; COMMITTED=0; HAD_OLD=0; HAD_STATE=0; HAD_OUTBOX=0
SERVICE_EXISTED=0; SERVICE_KIND=""; SERVICE_PATH=""; SERVICE_BACKUP_DIR=""; SERVICE_WAS_ENABLED=0

# assert_root_owned refuses a directory that is not root's, or that root's group
# or anyone else can write to. Either would let a non-root account replace a
# binary that runs as root, which no signature check can catch: verification
# happens at download, and this is a swap afterwards.
assert_root_owned() {
  dir="$1"
  # BSD and GNU stat share no format flags, and GNU's -f means something else
  # entirely (filesystem info), so the platform picks the syntax.
  if [ "$OS" = "darwin" ]; then
    owner_fmt='-f%u'; perms_fmt='-f%Lp'
  else
    owner_fmt='-c%u'; perms_fmt='-c%a'
  fi
  owner="$(stat "$owner_fmt" "$dir")" || { echo "error: cannot read ownership of $dir"; exit 1; }
  perms="$(stat "$perms_fmt" "$dir")" || { echo "error: cannot read permissions of $dir"; exit 1; }
  if [ "$owner" != "0" ]; then
    echo "error: $dir is owned by uid $owner, not root."
    echo "       The agent runs as root and must not execute from a directory"
    echo "       another account controls. Fix it with:"
    echo "         sudo chown root \"$dir\" && sudo chmod 755 \"$dir\""
    exit 1
  fi
  if [ $(( 8#$perms & 8#022 )) -ne 0 ]; then
    echo "error: $dir is writable by group or others (mode $perms)."
    echo "       Fix it with: sudo chmod 755 \"$dir\""
    exit 1
  fi
}

# physical_dir prints where a directory really is, with every symbolic link on
# the way resolved. Ownership has to be judged there: a link only names the
# place, and checking the link itself would bless whatever it points at.
physical_dir() {
  (cd "$1" && pwd -P)
}

# assert_safe_ancestors refuses a directory whose parents are not all root's and
# closed to everyone else. Owning the directory is not enough: whoever can write
# to its parent can rename it away and put one of their own under the same name,
# and a symbolic link planted in its place is the same attack in one step. Judged
# on the physical path, so a link that leads into somebody's home is caught at
# the home rather than trusted at the link.
#
# A shared parent with the sticky bit is fine: there nobody may rename or remove
# an entry they do not own, which is exactly the swap this guards against.
# Refusing it would turn away hosts where / itself is group-writable and sticky.
assert_safe_ancestors() {
  target="$1"
  # With the sticky/setid digit: BSD splits it out as %Mp, GNU folds it into %a.
  if [ "$OS" = "darwin" ]; then
    owner_fmt='-f%u'; perms_fmt='-f%Mp%Lp'
  else
    owner_fmt='-c%u'; perms_fmt='-c%a'
  fi
  parent="$target"
  while [ "$parent" != "/" ]; do
    parent="$(dirname "$parent")"
    owner="$(stat "$owner_fmt" "$parent")" || { echo "error: cannot read ownership of $parent"; exit 1; }
    perms="$(stat "$perms_fmt" "$parent")" || { echo "error: cannot read permissions of $parent"; exit 1; }
    mode=$(( 8#$perms ))
    if [ "$owner" != "0" ] || { [ $(( mode & 8#022 )) -ne 0 ] && [ $(( mode & 8#1000 )) -eq 0 ]; }; then
      echo "error: $parent, above $target, is owned by uid $owner with mode $perms."
      echo "       An account that can write to it can swap $target for its own"
      echo "       directory, and the agent runs as root. It must belong to root"
      echo "       and be writable by nobody else before the agent can go there."
      exit 1
    fi
  done
}

# legacy_install_present: an agent at the location used before the move out of
# /usr/local/bin, AND the LaunchDaemon that runs it. Only then is that binary
# run (for its version, to stop and restart it), and running it gives nobody
# anything new, since launchd already runs it as root at every boot. Without
# the daemon it is just a file in a directory the account that owns Homebrew
# can usually write to: running it would hand that account root, so it is
# left alone. /Library/LaunchDaemons is root's, so the daemon cannot be planted.
legacy_install_present() {
  [ -n "$LEGACY_DEST" ] && [ -x "$LEGACY_DEST" ] || return 1
  if [ -f /Library/LaunchDaemons/rmm-agent.plist ] &&
     grep -qF "<string>${LEGACY_DEST}</string>" /Library/LaunchDaemons/rmm-agent.plist; then
    return 0
  fi
  echo "Ignoring $LEGACY_DEST: no OpenRMM service runs it, so it is not run or removed."
  return 1
}

detect_service_config() {
  for path in /etc/systemd/system/rmm-agent.service /lib/systemd/system/rmm-agent.service /usr/lib/systemd/system/rmm-agent.service; do
    if [ -f "$path" ]; then SERVICE_KIND=systemd; SERVICE_PATH="$path"; return 0; fi
  done
  if [ -f /Library/LaunchDaemons/rmm-agent.plist ]; then SERVICE_KIND=launchd; SERVICE_PATH=/Library/LaunchDaemons/rmm-agent.plist; return 0; fi
  if [ -f /etc/init/rmm-agent.conf ]; then SERVICE_KIND=upstart; SERVICE_PATH=/etc/init/rmm-agent.conf; return 0; fi
  if [ -f /etc/init.d/rmm-agent ]; then SERVICE_KIND=init; SERVICE_PATH=/etc/init.d/rmm-agent; return 0; fi
  return 1
}

snapshot_service_config() {
  SERVICE_BACKUP_DIR="${TMP_DIR}/service-config"
  mkdir -p "$SERVICE_BACKUP_DIR"
  cp -a "$SERVICE_PATH" "$SERVICE_BACKUP_DIR/"
  if [ "$SERVICE_KIND" = systemd ] && [ -d "${SERVICE_PATH}.d" ]; then
    cp -a "${SERVICE_PATH}.d" "$SERVICE_BACKUP_DIR/"
  fi
  if [ "$SERVICE_KIND" = systemd ] && systemctl is-enabled --quiet rmm-agent.service; then
    SERVICE_WAS_ENABLED=1
  fi
}

restore_service_config() {
  rm -f "$SERVICE_PATH"
  [ "$SERVICE_KIND" != systemd ] || rm -rf "${SERVICE_PATH}.d"
  cp -a "$SERVICE_BACKUP_DIR/$(basename "$SERVICE_PATH")" "$SERVICE_PATH"
  if [ "$SERVICE_KIND" = systemd ] && [ -d "$SERVICE_BACKUP_DIR/$(basename "$SERVICE_PATH").d" ]; then
    cp -a "$SERVICE_BACKUP_DIR/$(basename "$SERVICE_PATH").d" "${SERVICE_PATH}.d"
  fi
  if [ "$SERVICE_KIND" = systemd ]; then
    systemctl daemon-reload >/dev/null 2>&1 || true
    if [ "$SERVICE_WAS_ENABLED" = "1" ]; then
      systemctl enable rmm-agent.service >/dev/null 2>&1 || true
    else
      systemctl disable rmm-agent.service >/dev/null 2>&1 || true
    fi
  elif [ "$SERVICE_KIND" = launchd ]; then
    launchctl bootstrap system "$SERVICE_PATH" >/dev/null 2>&1 || launchctl load -w "$SERVICE_PATH" >/dev/null 2>&1 || true
  fi
}

rollback() {
  status=$?
  if [ "$COMMITTED" = "0" ] && [ "$TRANSACTION_STARTED" = "1" ]; then
    echo "Install did not become healthy; rolling back."
    if [ -x "$DEST" ]; then
      "$DEST" -action stop >/dev/null 2>&1 || true
      "$DEST" -action uninstall >/dev/null 2>&1 || true
    fi
    if [ -f "$BACKUP" ]; then
      rm -f "$DEST"
      mv -f "$BACKUP" "$DEST"
    elif [ "$HAD_OLD" = "0" ] && [ "$SWAPPED" = "1" ]; then
      rm -f "$DEST"
    fi
    rm -f "$SIGNATURE_PATH"
    [ ! -f "$SIGNATURE_BACKUP" ] || mv -f "$SIGNATURE_BACKUP" "$SIGNATURE_PATH"
    [ "$HAD_STATE" = "0" ] || { rm -f "$STATE"; mv -f "$STATE_BACKUP" "$STATE"; }
    if [ "$HAD_STATE" = "1" ]; then
      rm -f "$SERVER_FILE"
      [ "$HAD_SERVER_FILE" = "0" ] || mv -f "$SERVER_FILE_BACKUP" "$SERVER_FILE"
    fi
    [ "$HAD_OUTBOX" = "0" ] || { rm -f "${STATE}.outbox"; mv -f "$OUTBOX_BACKUP" "${STATE}.outbox"; }
    if [ "$SERVICE_EXISTED" = "1" ] && [ -x "$DEST" ]; then
      restore_service_config
      "$DEST" -action start >/dev/null 2>&1 || true
    elif [ -n "$MIGRATE_FROM" ] && [ -x "$MIGRATE_FROM" ]; then
      # The move never completed: the previous install is still on disk, so its
      # service definition goes back and it takes the endpoint over again.
      [ "$SERVICE_EXISTED" = "0" ] || restore_service_config
      "$MIGRATE_FROM" -action start >/dev/null 2>&1 || true
    fi
  fi
  [ -z "$TMP_DIR" ] || rm -rf "$TMP_DIR"
  if [ "$COMMITTED" = "1" ]; then
    return 0
  fi
  return "$status"
}
trap rollback EXIT

mkdir -p "$STATE_DIR"
# A clean macOS has no /usr/local/bin — it is Homebrew that usually creates it.
# Without this the transactional swap failed at the very last step, with mv
# reporting "No such file or directory" about a source file that plainly existed.
mkdir -p "$DEST_DIR"
# The parents first, and on the physical path: until they are known to be
# root's, nothing below is repaired — chown follows a symbolic link, so taking
# back a planted link would hand root's ownership to the attacker's directory
# and then install the agent into it.
DEST_DIR_REAL="$(physical_dir "$DEST_DIR")" || { echo "error: cannot resolve $DEST_DIR"; exit 1; }
STATE_DIR_REAL="$(physical_dir "$STATE_DIR")" || { echo "error: cannot resolve $STATE_DIR"; exit 1; }
assert_safe_ancestors "$DEST_DIR_REAL"
assert_safe_ancestors "$STATE_DIR_REAL"
# Created by root, but an existing directory keeps whatever ownership it had —
# including a directory somebody pre-created to sit in the agent's path.
chown 0 "$DEST_DIR_REAL" 2>/dev/null || true
chmod 755 "$DEST_DIR_REAL" 2>/dev/null || true
chown 0 "$STATE_DIR_REAL" 2>/dev/null || true
# Deny sandboxed workers and local users read/list access to the agent's
# credentials and outboxes. macOS keeps execute-only (711) so the console
# user's remote-desktop LaunchAgent can traverse to its own 0600 session file.
if [ "$OS" = "darwin" ]; then
  chmod 711 "$STATE_DIR_REAL" 2>/dev/null || true
else
  chmod 700 "$STATE_DIR_REAL" 2>/dev/null || true
fi
assert_root_owned "$DEST_DIR_REAL"
assert_root_owned "$STATE_DIR_REAL"
[ ! -e "$BACKUP" ] || { echo "error: unresolved installer backup exists at $BACKUP"; exit 1; }
[ ! -e "$SIGNATURE_BACKUP" ] || { echo "error: unresolved signature backup exists at $SIGNATURE_BACKUP"; exit 1; }
[ ! -e "$STATE_BACKUP" ] || { echo "error: unresolved state backup exists at $STATE_BACKUP"; exit 1; }
[ ! -e "$OUTBOX_BACKUP" ] || { echo "error: unresolved outbox backup exists at $OUTBOX_BACKUP"; exit 1; }
[ ! -e "${DEST}.update-pending" ] || { echo "error: a self-update transaction is still pending"; exit 1; }
TMP_DIR="$(mktemp -d "${STATE_DIR}/install.XXXXXX")"
CANDIDATE="${TMP_DIR}/${BIN}"
MANIFEST="${TMP_DIR}/SHA256SUMS"
SIG_TEXT="${TMP_DIR}/SHA256SUMS.sig"
ARTIFACT_SIG_TEXT="${TMP_DIR}/${BIN}.sig"

# The server an existing enrolment belongs to: what this installer recorded,
# or, for an agent installed before it recorded one, the -server argument in
# its service definition (systemd's ExecStart, the launchd plist's
# ProgramArguments, an init script's command line).
previous_server() {
  if [ -f "$SERVER_FILE" ]; then head -n 1 "$SERVER_FILE"; return 0; fi
  detect_service_config || return 0
  # awk reads to the end rather than exiting early: under pipefail, tr dying of
  # SIGPIPE would fail the assignment that calls this, and set -e with it.
  tr '<>"\047 \t' '\n' < "$SERVICE_PATH" |
    awk 'NF && $0 != "string" && $0 != "/string" { if (prev == "-server" && !found) { print; found = 1 } prev = $0 }'
}

# What the agent said while this installer waited, so a failed install names its
# reason: systemd keeps it in the journal, macOS in agent.log beside the binary.
show_agent_log() {
  lines=""
  if [ "$OS" = "darwin" ] && [ -f "${DEST_DIR}/agent.log" ]; then
    lines="$(tail -c +"$((LOG_START + 1))" "${DEST_DIR}/agent.log" | tail -n 20 || true)"
  elif command -v journalctl >/dev/null 2>&1; then
    # Best effort: a journal that cannot be read must not stop the explanation
    # that follows (set -e would).
    lines="$(journalctl -u rmm-agent --since "@${AGENT_STARTED}" --no-pager -o cat 2>/dev/null | tail -n 20 || true)"
  fi
  [ -n "$lines" ] || return 0
  echo "The agent's last messages:"
  printf '%s\n' "$lines" | sed 's/^/  | /'
}

# A computer enrolled with another console keeps that enrolment: the token on
# this command line is only used when there is none. The agent would come up
# with the other console's credentials, be refused, and the install would roll
# back without saying why. Stop before changing anything, and say what to do.
if [ "$RESET_IDENTITY" != "1" ] && [ -f "$STATE" ]; then
  previous="$(previous_server)"
  if [ -n "$previous" ] && [ "$previous" != "${WS}/ws/agent" ]; then
    echo "error: this computer already has an OpenRMM agent, enrolled with another server:"
    echo "  ${previous}"
    echo "Nothing was changed. Remove that agent first, then run this command again:"
    echo "  curl -fsSL ${SERVER}/dl/uninstall.sh | sudo bash"
    echo "Or add --reset-identity to this command to enrol the computer here as a new device."
    exit 1
  fi
fi

echo "Downloading and verifying ${BIN}..."
curl -fsSL "${SERVER}/dl/${BIN}" -o "$CANDIDATE"
curl -fsSL "${SERVER}/dl/SHA256SUMS" -o "$MANIFEST"
expected="$(awk -v name="$BIN" '$2 == name { print $1; count++ } END { if (count != 1) exit 1 }' "$MANIFEST")" || {
  echo "error: manifest does not contain exactly one entry for $BIN"; exit 1;
}
actual="$(openssl dgst -sha256 "$CANDIDATE" | awk '{print $NF}')"
[ "$actual" = "$expected" ] || { echo "error: SHA-256 mismatch for $BIN"; exit 1; }

if [ -n "$UPDATE_PUBLIC_KEY" ]; then
  # Validate every pinned key up front so a typo fails clearly, not as a mismatch.
  # The agent pins these whichever way the download is checked below.
  for _k in "${PUBLIC_KEYS[@]}"; do
    write_pubkey_der "$_k" "${TMP_DIR}/keycheck.der" || { echo "error: update public key is not a valid 32-byte base64 key"; exit 1; }
  done
fi
if [ "$VERIFY_WITH" = p256 ]; then
  # The manifest's ECDSA signature, then the agent's SHA-256 in it (checked
  # above): together they prove the download as the Ed25519 pair below does.
  curl -fsSL "${SERVER}/dl/SHA256SUMS.p256.sig" -o "${TMP_DIR}/SHA256SUMS.p256.sig" || {
    echo "error: this server publishes no SHA256SUMS.p256.sig; install OpenSSL 3 to check the Ed25519 signature instead"; exit 1;
  }
  read -r p256_version p256_base64 p256_extra < "${TMP_DIR}/SHA256SUMS.p256.sig" || true
  if [ "$p256_version" != "rmm-ecdsa-p256-sha256-v1" ] || [ -z "$p256_base64" ] || [ -n "${p256_extra:-}" ]; then
    echo "error: invalid SHA256SUMS.p256.sig format"; exit 1
  fi
  printf '%s' "$p256_base64" | openssl base64 -d -A > "${TMP_DIR}/manifest-p256.der" 2>/dev/null || {
    echo "error: the manifest's P-256 signature is not valid base64"; exit 1;
  }
  verify_manifest_p256 "$MANIFEST" "${TMP_DIR}/manifest-p256.der" || {
    echo "error: P-256 manifest signature verification failed (no pinned manifest key matched)"; exit 1;
  }
  # The agent's own Ed25519 signature, kept beside it as the path below keeps
  # it: every later update needs it. This OpenSSL cannot check it, but the
  # binary just proven authentic can, in-process, under the pinned key — so a
  # wrong --update-public-key fails here and not at the first update.
  curl -fsSL "${SERVER}/dl/${BIN}.sig" -o "$ARTIFACT_SIG_TEXT"
  chmod 0755 "$CANDIDATE"
  "$CANDIDATE" -verify-own-signature "$ARTIFACT_SIG_TEXT" -update-public-key "$UPDATE_PUBLIC_KEY" || {
    echo "error: Ed25519 artifact signature verification failed (no pinned key matched)"; exit 1;
  }
  echo "Verified with the manifest's P-256 signature (this OpenSSL cannot check Ed25519)."
elif [ "$VERIFY_WITH" = ed25519 ]; then
  curl -fsSL "${SERVER}/dl/SHA256SUMS.sig" -o "$SIG_TEXT"
  read -r sig_version sig_base64 extra < "$SIG_TEXT" || true
  if [ "$sig_version" != "rmm-ed25519-sha256-v1" ] || [ -z "$sig_base64" ] || [ -n "${extra:-}" ]; then
    echo "error: invalid SHA256SUMS signature format"; exit 1
  fi
  printf '%s' "$sig_base64" | openssl base64 -d -A > "${TMP_DIR}/signature.bin" 2>/dev/null || {
    echo "error: signature is not valid base64"; exit 1;
  }
  openssl dgst -sha256 -binary "$MANIFEST" > "${TMP_DIR}/manifest.digest"
  verify_under_any_key "${TMP_DIR}/manifest.digest" "${TMP_DIR}/signature.bin" || {
    echo "error: Ed25519 manifest signature verification failed (no pinned key matched)"; exit 1;
  }
  curl -fsSL "${SERVER}/dl/${BIN}.sig" -o "$ARTIFACT_SIG_TEXT"
  read -r artifact_sig_version artifact_sig_base64 artifact_extra < "$ARTIFACT_SIG_TEXT" || true
  if [ "$artifact_sig_version" != "rmm-ed25519-sha256-v1" ] || [ -z "$artifact_sig_base64" ] || [ -n "${artifact_extra:-}" ]; then
    echo "error: invalid artifact signature format"; exit 1
  fi
  printf '%s' "$artifact_sig_base64" | openssl base64 -d -A > "${TMP_DIR}/artifact-signature.bin" 2>/dev/null || {
    echo "error: artifact signature is not valid base64"; exit 1;
  }
  openssl dgst -sha256 -binary "$CANDIDATE" > "${TMP_DIR}/artifact.digest"
  verify_under_any_key "${TMP_DIR}/artifact.digest" "${TMP_DIR}/artifact-signature.bin" || {
    echo "error: Ed25519 artifact signature verification failed (no pinned key matched)"; exit 1;
  }
else
  echo "WARNING: lab mode without an update key verifies only the downloaded checksum manifest."
fi
chmod 0755 "$CANDIDATE"

if [ -x "$DEST" ]; then
  current_version="$($DEST -print-version)" || { echo "error: installed agent version could not be read"; exit 1; }
  "$CANDIDATE" -check-upgrade-from "$current_version" || { echo "error: refusing agent downgrade"; exit 1; }
  HAD_OLD=1
elif legacy_install_present; then
  # An endpoint installed before the agent moved out of /usr/local/bin. Its
  # service is stopped now and its definition is only removed once the new
  # install is healthy, so a failure here leaves the old one to be restarted.
  current_version="$("$LEGACY_DEST" -print-version)" || { echo "error: installed agent version could not be read"; exit 1; }
  "$CANDIDATE" -check-upgrade-from "$current_version" || { echo "error: refusing agent downgrade"; exit 1; }
  MIGRATE_FROM="$LEGACY_DEST"
  echo "Moving the agent from $LEGACY_DEST to $DEST..."
  if detect_service_config; then
    SERVICE_EXISTED=1
    "$MIGRATE_FROM" -action stop >/dev/null 2>&1 || true
    snapshot_service_config
  fi
fi

echo "Installing agent transactionally..."
TRANSACTION_STARTED=1
if [ "$HAD_OLD" = "1" ]; then
  if detect_service_config; then
    SERVICE_EXISTED=1
    "$DEST" -action stop >/dev/null 2>&1 || { echo "error: could not stop existing service"; exit 1; }
    snapshot_service_config
  elif "$DEST" -action stop >/dev/null 2>&1; then
    echo "error: existing service configuration is not in a supported location; refusing to alter it"
    exit 1
  fi
fi
if [ -f "$STATE" ]; then
  cp -p "$STATE" "$STATE_BACKUP"
  HAD_STATE=1
  if [ -f "$SERVER_FILE" ]; then
    cp -p "$SERVER_FILE" "$SERVER_FILE_BACKUP"
    HAD_SERVER_FILE=1
  fi
fi
if [ -f "${STATE}.outbox" ]; then
  cp -p "${STATE}.outbox" "$OUTBOX_BACKUP"
  HAD_OUTBOX=1
fi
if [ "$HAD_OLD" = "1" ]; then
  [ "$SERVICE_EXISTED" = "0" ] || "$DEST" -action uninstall >/dev/null 2>&1 || { echo "error: could not remove existing service definition"; exit 1; }
  mv "$DEST" "$BACKUP"
  [ ! -f "$SIGNATURE_PATH" ] || mv "$SIGNATURE_PATH" "$SIGNATURE_BACKUP"
  SWAPPED=1
fi
mv "$CANDIDATE" "$DEST"
[ ! -f "$ARTIFACT_SIG_TEXT" ] || cp "$ARTIFACT_SIG_TEXT" "$SIGNATURE_PATH"
SWAPPED=1

if [ "$RESET_IDENTITY" = "1" ]; then
  rm -f "$STATE" "${STATE}.outbox" "$SERVER_FILE"
fi

security_args=(-require-tls -update-verify strict -update-public-key "$UPDATE_PUBLIC_KEY")
if [ "$LAB_MODE" = "1" ]; then
  security_args=(-lab-mode -update-verify off)
  [ -z "$UPDATE_PUBLIC_KEY" ] || security_args=(-lab-mode -update-verify strict -update-public-key "$UPDATE_PUBLIC_KEY")
fi
if [ ! -f "$STATE" ]; then
  "$DEST" -server "${WS}/ws/agent" -state "$STATE" -enroll-token "$TOKEN" "${security_args[@]}" -enroll-only || {
    echo "error: the server did not enrol this computer; its reason is on the line above."
    echo "  An install token enrols a set number of computers and expires. If it is used up or"
    echo "  expired, generate a new one in the console (Add device) and run the new command."
    exit 1
  }
  mkdir -p "$STATE_DIR"
  printf '%s\n' "${WS}/ws/agent" > "$SERVER_FILE"
  ENROLLED_NOW=1
fi

rm -f "$HEALTH"
# The legacy service is removed only here, right before its replacement is
# written: until this point a failure can still hand the endpoint back to it.
if [ -n "$MIGRATE_FROM" ] && [ "$SERVICE_EXISTED" = "1" ]; then
  "$MIGRATE_FROM" -action uninstall >/dev/null 2>&1 || true
  # Judged by the end state, not the exit code. A definition that is already
  # gone makes uninstall report failure, and aborting on that would leave the
  # endpoint with no service at all over a step that had nothing left to do.
  [ ! -f "$SERVICE_PATH" ] ||
    { echo "error: could not remove the previous service definition"; exit 1; }
fi
install_args=(-server "${WS}/ws/agent" -state "$STATE" -health-file "$HEALTH" "${security_args[@]}")
"$DEST" "${install_args[@]}" -action install
AGENT_STARTED="$(date +%s)"
[ ! -f "${DEST_DIR}/agent.log" ] || LOG_START="$(wc -c < "${DEST_DIR}/agent.log" | tr -d ' ')"
"$DEST" -action start

echo "Waiting for an authenticated agent connection..."
healthy=0
for _ in $(seq 1 60); do
  if [ -f "$HEALTH" ] && awk -v version="$("$DEST" -print-version)" 'index($0, "\"version\":\"" version "\"") { found=1 } END { exit !found }' "$HEALTH"; then
    healthy=1
    break
  fi
  sleep 1
done
if [ "$healthy" != "1" ]; then
  echo "error: agent did not report a healthy authenticated connection"
  show_agent_log
  if [ "$ENROLLED_NOW" = "1" ]; then
    echo "This computer was enrolled before the connection failed, and the enrolment is kept:"
    echo "once the cause is fixed, run this same command again (the token is not used again)."
  else
    # The token was not used: an existing enrolment was kept. Same address or
    # not, the console may no longer know it (the device was deleted there, or
    # the console was rebuilt), which the agent reports as an invalid agent token.
    echo "This computer kept its existing enrolment, so the token was not used. If the console"
    echo "no longer knows this computer (it was deleted there, or the console was rebuilt), run"
    echo "this command again with --reset-identity to enrol it as a new device."
  fi
  exit 1
fi

COMMITTED=1
rm -f "$BACKUP" "$SIGNATURE_BACKUP" "$STATE_BACKUP" "$OUTBOX_BACKUP" "$SERVER_FILE_BACKUP"
printf '%s\n' "${WS}/ws/agent" > "$SERVER_FILE"
if [ -n "$MIGRATE_FROM" ]; then
  rm -f "$MIGRATE_FROM" "${MIGRATE_FROM}.sig" "${MIGRATE_FROM}.update-etag"
  echo "Removed the previous agent at $MIGRATE_FROM."
fi
# macOS: desktop sessions run from a per-user LaunchAgent, not from the daemon.
# TCC grants are per user, so the sidecar must run AS the console user for an
# operator's "Allow" to mean anything; and TCC judges by the RESPONSIBLE process,
# so no Apple-signed helper (sudo, su) may sit in between, or tccd refuses to
# prompt at all. launchd starting the job in the user's session is the only way
# to satisfy both. The daemon fills in the relay URL and ticket through
# remote-session.json and kickstarts this label.
if [ "$OS" = "darwin" ]; then
  REMOTE_AGENT_PLIST=/Library/LaunchAgents/io.openrmm.remote.plist
  # Reinstall over a build that used the previous bundle identifier: drop its
  # job. Its privacy rows cannot be reset from here — tccutil refuses an
  # identifier whose app no longer exists — so they are left; docs/08 has the
  # job that clears them.
  LEGACY_AGENT_PLIST=/Library/LaunchAgents/com.openrmm.remote.plist
  if [ -f "$LEGACY_AGENT_PLIST" ]; then
    LEGACY_UID="$(stat -f "%u" /dev/console 2>/dev/null || echo 0)"
    if [ "$LEGACY_UID" != "0" ]; then
      launchctl bootout "gui/$LEGACY_UID/com.openrmm.remote" >/dev/null 2>&1 || true
    fi
    rm -f "$LEGACY_AGENT_PLIST"
  fi
  cat > "$REMOTE_AGENT_PLIST" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>io.openrmm.remote</string>
  <key>ProgramArguments</key>
  <array>
    <string>/Library/Application Support/OpenRMM/RMMRemote.app/Contents/MacOS/rmm-remote</string>
    <string>-session</string>
    <string>${STATE_DIR}/remote-session.json</string>
  </array>
  <key>RunAtLoad</key><false/>
  <key>KeepAlive</key><false/>
  <key>ProcessType</key><string>Interactive</string>
</dict>
</plist>
PLIST
  chown root:wheel "$REMOTE_AGENT_PLIST"
  chmod 644 "$REMOTE_AGENT_PLIST"
  # Load it into the console user's session now; it is loaded automatically at
  # every later login. Failure is not fatal: nobody may be logged in yet.
  CONSOLE_UID="$(stat -f "%u" /dev/console 2>/dev/null || echo 0)"
  if [ "$CONSOLE_UID" != "0" ]; then
    launchctl bootout "gui/$CONSOLE_UID/io.openrmm.remote" >/dev/null 2>&1 || true
    launchctl bootstrap "gui/$CONSOLE_UID" "$REMOTE_AGENT_PLIST" >/dev/null 2>&1 ||
      echo "note: could not load the remote LaunchAgent now; it loads at the next login"
  fi
  echo "Remote desktop LaunchAgent installed at $REMOTE_AGENT_PLIST"
  # Which variant of the agent and of the remote-desktop bundle this Mac takes:
  # signed with the project's certificate, so privacy grants survive updates,
  # or ad-hoc, so nothing on this Mac depends on that certificate and every
  # update asks again. Written only when chosen: a reinstall that does not say
  # keeps the earlier choice, because switching variants is itself an identity
  # change that costs every grant. The agent treats a missing file as "signed".
  if [ -n "$MACOS_BUNDLE" ]; then
    printf '%s\n' "$MACOS_BUNDLE" > "${STATE_DIR}/remote-bundle"
    chown root:wheel "${STATE_DIR}/remote-bundle"
    chmod 644 "${STATE_DIR}/remote-bundle"
  fi
  echo "Agent and remote desktop variant: $(cat "${STATE_DIR}/remote-bundle" 2>/dev/null || echo signed)"
fi

echo "Agent installed, connected, and healthy."
