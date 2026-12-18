#!/usr/bin/env bash
# Exercises install.sh against a stand-in agent: the upgrade path on every
# platform, and on macOS the move out of /usr/local/bin.
#
# The real agent needs a server to enrol against and a health report to be
# considered installed, which CI has no way to provide. What is under test here
# is the installer's own transaction — where it puts the binary, what it does
# with the previous service definition, and whether it refuses a directory it
# should not install into — so the agent is replaced by a script that answers
# the same flags.
#
# The first install asks for the ad-hoc remote-desktop bundle. The choice only
# means something on macOS; elsewhere the same command line must be accepted and
# ignored, so a mixed fleet can share one.
#
# Installs into the real system paths, so run it only on a throwaway machine
# (a CI runner). Needs root.
set -euo pipefail

[ "$(id -u)" = "0" ] || { echo "error: run as root"; exit 1; }

REPO_ROOT="$(cd "$(dirname "$0")/.." && pwd)"
OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
ARCH="$(uname -m)"
case "$ARCH" in x86_64|amd64) ARCH=amd64;; aarch64|arm64) ARCH=arm64;; esac
BIN="rmm-agent-${OS}-${ARCH}"
WORK="$(mktemp -d)"
SERVED="${WORK}/dl"
PORT=8731
STATE_DIR=/etc/rmm-agent

if [ "$OS" = "darwin" ]; then
  NEW_DEST=/usr/local/libexec/openrmm/rmm-agent
  LEGACY_DEST=/usr/local/bin/rmm-agent
  SERVICE_PATH=/Library/LaunchDaemons/rmm-agent.plist
else
  NEW_DEST=/usr/local/bin/rmm-agent
  LEGACY_DEST=""
  SERVICE_PATH=/etc/systemd/system/rmm-agent.service
fi

cleanup() {
  [ -z "${SERVER_PID:-}" ] || kill "$SERVER_PID" 2>/dev/null || true
  rm -rf "$WORK"
}
trap cleanup EXIT

# write_stub_agent <path> <version>: a stand-in that answers every flag install.sh
# uses, and whose "service" is the definition file the installer looks for.
write_stub_agent() {
  cat > "$1" <<STUB
#!/usr/bin/env bash
set -eu
version="$2"
action=""
health=""
previous=""
while [ \$# -gt 0 ]; do
  case "\$1" in
    -print-version) echo "\$version"; exit 0;;
    # The real agent checks its Ed25519 signature in-process; the stand-in
    # only records that install.sh asked, with a signature file to check.
    -verify-own-signature)
      grep -q '^rmm-ed25519-sha256-v1 ' "\$2" || exit 1
      : > "${WORK}/verified-own"; exit 0;;
    -check-upgrade-from) previous="\$2"; shift 2;;
    # Recorded, so the uninstall test can tell the agent was never run.
    -action) action="\$2"; printf '%s\n' "\$2" >> "${WORK}/agent-actions"; shift 2;;
    -health-file) health="\$2"; shift 2;;
    *) shift;;
  esac
done
if [ -n "\$previous" ]; then exit 0; fi   # never a downgrade, for this test
case "\$action" in
  install) printf 'stub service for %s\n' "\$version" > "$SERVICE_PATH";;
  uninstall) rm -f "$SERVICE_PATH";;
  start)
    [ -z "\$health" ] || printf '{"version":"%s","agent_id":"stub"}' "\$version" > "\$health"
    [ -n "\$health" ] || printf '{"version":"%s","agent_id":"stub"}' "\$version" > "${STATE_DIR}/health.json"
    ;;
  stop) ;;
esac
exit 0
STUB
  chmod 0755 "$1"
}

# What a release publishes for this machine: on a Mac the agent comes in two
# variants, signed and ad hoc, chosen like the remote-desktop bundle, and the
# installer must find whichever one the Mac takes.
SERVED_BINS=("$BIN")
[ "$OS" != "darwin" ] || SERVED_BINS+=("${BIN}.adhoc")
# publish_agent <version>: the stand-in under every name, and the manifest.
publish_agent() {
  for name in "${SERVED_BINS[@]}"; do write_stub_agent "${SERVED}/${name}" "$1"; done
  write_manifest
}
write_manifest() {
  (cd "$SERVED" && (sha256sum "${SERVED_BINS[@]}" 2>/dev/null || shasum -a 256 "${SERVED_BINS[@]}") > SHA256SUMS)
}

echo "== preparing a published build of the stand-in agent =="
mkdir -p "$SERVED"
publish_agent "9.9.9"
python3 -m http.server "$PORT" --bind 127.0.0.1 --directory "$WORK" >/dev/null 2>&1 &
SERVER_PID=$!
for _ in $(seq 1 30); do
  curl -fsS "http://127.0.0.1:${PORT}/dl/SHA256SUMS" >/dev/null 2>&1 && break
  sleep 0.2
done

echo "== an endpoint installed at the previous location =="
if [ -n "$LEGACY_DEST" ]; then
  mkdir -p "$(dirname "$LEGACY_DEST")" "$STATE_DIR"
  write_stub_agent "$LEGACY_DEST" "9.9.8"
  # The LaunchDaemon names the binary it runs: that is what makes the file at
  # the previous location an install to migrate rather than a stray file.
  printf '<string>%s</string>\n' "$LEGACY_DEST" > "$SERVICE_PATH"
else
  mkdir -p "$(dirname "$NEW_DEST")" "$STATE_DIR"
  write_stub_agent "$NEW_DEST" "9.9.8"
  printf 'stub service for 9.9.8\n' > "$SERVICE_PATH"
fi
# Enrolment state the install must carry across, so the endpoint comes back as
# the same device rather than a new one.
printf '{"agent_id":"stub-device","agent_token":"stub-token"}' > "${STATE_DIR}/state.json"
chmod 0600 "${STATE_DIR}/state.json"

echo "== running the installer =="
bash "${REPO_ROOT}/deploy/public/install.sh" \
  --server "http://127.0.0.1:${PORT}" --token stub-token --lab-mode --macos-bundle adhoc |
  tee "${WORK}/first.log"

echo "== checking the result =="
fail=0
# check <description> <command...>: the command decides, so no $? is carried
# between statements where a later one could overwrite it.
check() {
  description="$1"; shift
  if "$@"; then echo "  ok: $description"; else echo "  FAIL: $description"; fail=1; fi
}
# Here-strings rather than pipes into "grep -q", the form shellcheck asks for
# under pipefail (SC2337).
published_version_installed() { grep -qx '9.9.9' <<<"$("$NEW_DEST" -print-version)"; }
enrolment_survived() { grep -q 'stub-device' "${STATE_DIR}/state.json"; }
install_dir_owner() {
  if [ "$OS" = darwin ]; then stat -f%u "$(dirname "$NEW_DEST")"; else stat -c%u "$(dirname "$NEW_DEST")"; fi
}
install_dir_is_root() { [ "$(install_dir_owner)" = "0" ]; }

check "agent installed at $NEW_DEST" test -x "$NEW_DEST"
check "the published version is the one installed" published_version_installed
check "enrolment state survived the install" enrolment_survived
check "service definition written" test -f "$SERVICE_PATH"
if [ -n "$LEGACY_DEST" ]; then
  check "the binary at the previous location is gone" test ! -e "$LEGACY_DEST"
fi
check "the install directory belongs to root" install_dir_is_root
if [ "$OS" = "darwin" ]; then
  check "the remote-desktop bundle choice was recorded" grep -qx adhoc "${STATE_DIR}/remote-bundle"
  check "the agent came in the variant chosen" grep -qF "Downloading and verifying ${BIN}.adhoc..." "${WORK}/first.log"
else
  check "no remote-desktop bundle choice outside macOS" test ! -e "${STATE_DIR}/remote-bundle"
  check "the one agent build was the one fetched" grep -qF "Downloading and verifying ${BIN}..." "${WORK}/first.log"
fi
# Refused before anything is touched, so a typo cannot quietly install the
# variant the operator was trying to avoid.
bundle_typo_refused() {
  ! bash "${REPO_ROOT}/deploy/public/install.sh" \
      --server "http://127.0.0.1:${PORT}" --token stub-token --lab-mode --macos-bundle adhock \
      >"${WORK}/typo.log" 2>&1 &&
    grep -q "must be 'signed' or 'adhoc'" "${WORK}/typo.log"
}
check "an unknown bundle variant is refused" bundle_typo_refused

echo "== an agent enrolled with another console is refused, untouched =="
# The token is only used when there is no enrolment, so an install for another
# console would bring the agent up with this one's credentials and fail without
# a reason. The installer records which server an enrolment belongs to and stops
# before changing anything.
check "the enrolment's server was recorded" grep -qx "ws://127.0.0.1:${PORT}/ws/agent" "${STATE_DIR}/server"
other_console_refused() {
  state_before="$(cat "${STATE_DIR}/state.json")"
  actions_before="$(wc -l < "${WORK}/agent-actions")"
  ! bash "${REPO_ROOT}/deploy/public/install.sh" \
      --server "http://localhost:${PORT}" --token other-token --lab-mode >"${WORK}/other.log" 2>&1 &&
    grep -q "enrolled with another server" "${WORK}/other.log" &&
    grep -q "ws://127.0.0.1:${PORT}/ws/agent" "${WORK}/other.log" &&
    grep -q "http://localhost:${PORT}/dl/uninstall.sh" "${WORK}/other.log" &&
    [ "$(cat "${STATE_DIR}/state.json")" = "$state_before" ] &&
    [ "$(wc -l < "${WORK}/agent-actions")" = "$actions_before" ]
}
check "an install for another console is refused before anything changes" other_console_refused
# An agent installed before the server was recorded: its service definition
# names the server, in the form systemd or launchd keeps it.
older_install_read() {
  mv "${STATE_DIR}/server" "${WORK}/server.saved"
  cp -p "$SERVICE_PATH" "${WORK}/service.saved"
  if [ "$OS" = "darwin" ]; then
    printf '<array>\n  <string>%s</string>\n  <string>-server</string>\n  <string>wss://old.example.com/ws/agent</string>\n</array>\n' "$NEW_DEST" > "$SERVICE_PATH"
  else
    printf 'ExecStart=%s "-server" "wss://old.example.com/ws/agent" "-state" "%s/state.json"\n' "$NEW_DEST" "$STATE_DIR" > "$SERVICE_PATH"
  fi
  refused=1
  if bash "${REPO_ROOT}/deploy/public/install.sh" \
      --server "http://127.0.0.1:${PORT}" --token stub-token --lab-mode >"${WORK}/older.log" 2>&1; then
    refused=0
  fi
  mv "${WORK}/server.saved" "${STATE_DIR}/server"
  cp -p "${WORK}/service.saved" "$SERVICE_PATH"
  [ "$refused" = 1 ] && grep -q "wss://old.example.com/ws/agent" "${WORK}/older.log"
}
check "an older install's service definition names its server" older_install_read

echo "== a failed install must hand the endpoint back =="
# The failure that matters in practice: the replacement is in place and the
# previous service definition has already been removed when something goes
# wrong. What the endpoint must not be left with is no agent and no service.
publish_agent "9.9.10"
# A start that fails is the realistic form of "never became healthy" without
# waiting out the installer's health timeout.
for name in "${SERVED_BINS[@]}"; do
  sed -i.bak 's/^  start)$/  start) exit 1;;\nstart_unused)/' "${SERVED}/${name}"
done
write_manifest
if bash "${REPO_ROOT}/deploy/public/install.sh" \
    --server "http://127.0.0.1:${PORT}" --token stub-token --lab-mode >"${WORK}/failed.log" 2>&1; then
  echo "  FAIL: an install whose agent cannot start reported success"
  fail=1
else
  check "the previous agent is still installed" test -x "$NEW_DEST"
  check "it is the version that was working" published_version_installed
  check "the service definition is back" test -f "$SERVICE_PATH"
  check "the enrolment state is intact" enrolment_survived
fi

echo "== the installer must take back a directory somebody else owns =="
# Only meaningful where the installer owns its directory outright; on Linux it
# installs into /usr/local/bin, which is shared with everything else on the host.
#
# The installer does not refuse a squatted directory: running as root it claims
# it back (chown 0, chmod 755) and only refuses when that repair does not hold.
# What is asserted here is the end state, because that is the security property
# -- the agent must never execute from a directory another account controls.
if [ "$OS" = "darwin" ]; then
  # By name, not by id: macOS gives nobody the uid -2, which BSD chown reads as
  # 4294967294 and rejects as an illegal user name. The name works on both.
  chown nobody "$(dirname "$NEW_DEST")"
  chmod 777 "$(dirname "$NEW_DEST")"
  # The served build is still the one that cannot start, left by the case above,
  # so this install is expected to fail. The repair happens before any of that
  # and is not undone by the rollback, which is exactly what makes it testable
  # without republishing a healthy build.
  bash "${REPO_ROOT}/deploy/public/install.sh" \
    --server "http://127.0.0.1:${PORT}" --token stub-token --lab-mode >"${WORK}/refused.log" 2>&1 || true
  check "the install directory was taken back by root" install_dir_is_root
  check "and is no longer writable by anyone else" \
    test "$(stat -f%Lp "$(dirname "$NEW_DEST")")" = 755
  chown 0 "$(dirname "$NEW_DEST")"
fi

echo "== the installer must refuse a directory reached through somebody else's =="
# A planted symbolic link: the agent's directory now leads into a directory
# another account controls. Taking ownership of the link's target would not
# help — that account can still rename it away — so the install must stop.
if [ "$OS" = "darwin" ]; then
  owned="$(dirname "$NEW_DEST")"
  squat="${WORK}/home"
  mkdir -p "${squat}/openrmm"
  chown -R nobody "$squat"
  mv "$owned" "${owned}.real"
  ln -s "${squat}/openrmm" "$owned"
  if bash "${REPO_ROOT}/deploy/public/install.sh" \
      --server "http://127.0.0.1:${PORT}" --token stub-token --lab-mode >"${WORK}/symlink.log" 2>&1; then
    echo "  FAIL: the installer followed a link into another account's directory"
    fail=1
  else
    check "refused because of the directory above it" grep -q 'above' "${WORK}/symlink.log"
  fi
  check "nothing was installed there" test ! -e "${squat}/openrmm/rmm-agent"
  check "and it was not taken over by root" test "$(stat -f%u "${squat}/openrmm")" != 0
  rm -f "$owned"
  mv "${owned}.real" "$owned"
fi

echo "== signed installs: Ed25519 with OpenSSL 3, the P-256 manifest signature without =="
# Production pins keys, and the download is checked one of two ways: the
# Ed25519 signatures where the system's OpenSSL is 3, or the manifest's ECDSA
# P-256 signature where it is not — every Mac (LibreSSL), and Linux with
# OpenSSL 1.1, which is played here by swapping the system's openssl for a
# wrapper that answers as 1.1 would. On macOS the installer runs through
# /bin/bash, the bash 3.2 that `curl | sudo bash` runs there.
SIGNER=""
for c in openssl /opt/homebrew/opt/openssl@3/bin/openssl /usr/local/opt/openssl@3/bin/openssl; do
  # By its physical path: the cases below move both the system's openssl and
  # Homebrew's keg link out of the way.
  if grep -qE '^OpenSSL ([3-9]|[1-9][0-9])\.' <<<"$("$c" version 2>/dev/null)"; then
    c="$(command -v "$c")"
    SIGNER="$(cd "$(dirname "$c")" && pwd -P)/$(basename "$c")"
    break
  fi
done
[ -n "$SIGNER" ] || { echo "error: signing the test build needs OpenSSL 3"; exit 1; }
KEYS="${WORK}/keys"
mkdir -p "$KEYS"
"$SIGNER" genpkey -algorithm ed25519 -out "${KEYS}/ed25519.pem" 2>/dev/null
ED_PUB="$("$SIGNER" pkey -in "${KEYS}/ed25519.pem" -pubout -outform DER | tail -c 32 | "$SIGNER" base64 -A)"
p256_key() {
  "$SIGNER" ecparam -name prime256v1 -genkey -noout -out "${KEYS}/$1.pem"
  "$SIGNER" ec -in "${KEYS}/$1.pem" -pubout -outform DER 2>/dev/null | "$SIGNER" base64 -A
}
P256_PUB="$(p256_key p256)"
OTHER_P256_PUB="$(p256_key other)"
sign_ed25519() {
  "$SIGNER" dgst -sha256 -binary "$1" > "${KEYS}/digest"
  "$SIGNER" pkeyutl -sign -inkey "${KEYS}/ed25519.pem" -rawin -in "${KEYS}/digest" -out "${KEYS}/sig"
  printf 'rmm-ed25519-sha256-v1 %s\n' "$("$SIGNER" base64 -A < "${KEYS}/sig")" > "$1.sig"
}
# publish_signed <version>: a healthy build, signed as a release signs it.
publish_signed() {
  publish_agent "$1"
  for name in "${SERVED_BINS[@]}"; do sign_ed25519 "${SERVED}/${name}"; done
  sign_ed25519 "${SERVED}/SHA256SUMS"
  "$SIGNER" dgst -sha256 -sign "${KEYS}/p256.pem" -out "${KEYS}/p256.sig" "${SERVED}/SHA256SUMS"
  printf 'rmm-ecdsa-p256-sha256-v1 %s\n' "$("$SIGNER" base64 -A < "${KEYS}/p256.sig")" > "${SERVED}/SHA256SUMS.p256.sig"
}
publish_signed "9.9.11"

# Linux: the system's openssl answers as OpenSSL 1.1 would, for one install.
SWAPPED_OPENSSL=""
play_openssl_1_1() {
  SWAPPED_OPENSSL="$(PATH=/usr/sbin:/usr/bin:/sbin:/bin command -v openssl)"
  mv "$SWAPPED_OPENSSL" "${SWAPPED_OPENSSL}.real-by-test"
  cat > "$SWAPPED_OPENSSL" <<WRAP
#!/usr/bin/env bash
case "\$1" in
  version) echo "OpenSSL 1.1.1w  11 Sep 2023"; exit 0;;
  pkeyutl) echo "pkeyutl: Unrecognized flag rawin" >&2; exit 1;;
esac
exec "${SWAPPED_OPENSSL}.real-by-test" "\$@"
WRAP
  chmod 0755 "$SWAPPED_OPENSSL"
}
restore_openssl() {
  [ -n "$SWAPPED_OPENSSL" ] || return 0
  mv -f "${SWAPPED_OPENSSL}.real-by-test" "$SWAPPED_OPENSSL"
  SWAPPED_OPENSSL=""
}
# Stand-ins an ordinary account could plant for root to run. Running one leaves
# a mark, and fails.
PLANTED="${WORK}/planted"
mkdir -p "$PLANTED"
for tool in openssl curl id uname tr dirname stat rm launchctl systemctl tccutil; do
  printf '#!/bin/sh\n: > "%s"\nexit 1\n' "${WORK}/planted-ran" > "${PLANTED}/${tool}"
  chmod 0755 "${PLANTED}/${tool}"
done
KEG=/opt/homebrew/opt/openssl@3
KEG_PLANTED=0
plant_keg() {
  [ "$OS" = darwin ] || return 0
  if [ -e "$KEG" ] || [ -L "$KEG" ]; then mv "$KEG" "${KEG}.real-by-test"; fi
  mkdir -p "${KEG}/bin"
  cp "${PLANTED}/openssl" "${KEG}/bin/openssl"
  KEG_PLANTED=1
}
unplant_keg() {
  [ "$KEG_PLANTED" = 1 ] || return 0
  rm -rf "$KEG"
  if [ -e "${KEG}.real-by-test" ] || [ -L "${KEG}.real-by-test" ]; then mv "${KEG}.real-by-test" "$KEG"; fi
  KEG_PLANTED=0
}
trap 'restore_openssl; unplant_keg; cleanup' EXIT

# signed_install <log> <openssl3|1.1> [install.sh arguments...]. The mode only
# matters on Linux; a Mac's system openssl is always LibreSSL. INSTALL_PATH is
# the PATH the installer is started with.
signed_install() {
  log="$1"; mode="$2"; shift 2
  rm -f "${WORK}/verified-own"
  shell=bash
  if [ "$OS" = darwin ]; then shell=/bin/bash; elif [ "$mode" = 1.1 ]; then play_openssl_1_1; fi
  env PATH="${INSTALL_PATH:-$PATH}" "$shell" "${REPO_ROOT}/deploy/public/install.sh" \
    --server "http://127.0.0.1:${PORT}" --token stub-token --lab-mode "$@" >"$log" 2>&1
  rc=$?
  restore_openssl
  return "$rc"
}
if [ "$OS" = darwin ]; then
  check "the system openssl is LibreSSL" sh -c '/usr/bin/openssl version | grep -q LibreSSL'
  NO_OPENSSL3=darwin
else
  NO_OPENSSL3=1.1
  ed25519_install() {
    signed_install "${WORK}/ed25519.log" openssl3 --update-public-key "$ED_PUB" --manifest-public-key "$P256_PUB" &&
      ! grep -q "P-256" "${WORK}/ed25519.log" && [ ! -e "${WORK}/verified-own" ]
  }
  check "with OpenSSL 3 the Ed25519 signatures are checked" ed25519_install
fi
p256_install() {
  signed_install "${WORK}/p256.log" "$NO_OPENSSL3" --update-public-key "$ED_PUB" --manifest-public-key "$P256_PUB" &&
    grep -q "Verified with the manifest's P-256 signature" "${WORK}/p256.log"
}
check "without it the manifest's P-256 signature is checked" p256_install
if [ "$OS" = darwin ]; then
  # No --macos-bundle this time: the Mac keeps the variant it was installed with.
  check "a reinstall that does not choose keeps the ad-hoc agent" grep -qF "Downloading and verifying ${BIN}.adhoc..." "${WORK}/p256.log"
fi
check "and the agent was asked to check its own Ed25519 signature" test -e "${WORK}/verified-own"
check "the agent's signature was kept beside it" grep -q '^rmm-ed25519-sha256-v1 ' "${NEW_DEST}.sig"
wrong_manifest_key_refused() {
  ! signed_install "${WORK}/wrongkey.log" "$NO_OPENSSL3" --update-public-key "$ED_PUB" --manifest-public-key "$OTHER_P256_PUB" &&
    grep -q "P-256 manifest signature verification failed" "${WORK}/wrongkey.log"
}
check "a manifest signed by another key is refused" wrong_manifest_key_refused
tampered_manifest_refused() {
  cp "${SERVED}/SHA256SUMS" "${KEYS}/SHA256SUMS.good"
  printf '%064d  rmm-agent-other\n' 0 >> "${SERVED}/SHA256SUMS"
  ! signed_install "${WORK}/tampered.log" "$NO_OPENSSL3" --update-public-key "$ED_PUB" --manifest-public-key "$P256_PUB" &&
    grep -q "P-256 manifest signature verification failed" "${WORK}/tampered.log"
  ok=$?
  cp "${KEYS}/SHA256SUMS.good" "${SERVED}/SHA256SUMS"
  return "$ok"
}
check "a changed manifest is refused" tampered_manifest_refused
missing_p256_refused() {
  mv "${SERVED}/SHA256SUMS.p256.sig" "${KEYS}/p256.sig.served"
  ! signed_install "${WORK}/missing.log" "$NO_OPENSSL3" --update-public-key "$ED_PUB" --manifest-public-key "$P256_PUB" &&
    grep -q "publishes no SHA256SUMS.p256.sig" "${WORK}/missing.log"
  ok=$?
  mv "${KEYS}/p256.sig.served" "${SERVED}/SHA256SUMS.p256.sig"
  return "$ok"
}
check "a server without the P-256 signature is refused" missing_p256_refused
no_manifest_key_refused() {
  ! signed_install "${WORK}/nokey.log" "$NO_OPENSSL3" --update-public-key "$ED_PUB" &&
    grep -q -- "--manifest-public-key" "${WORK}/nokey.log"
}
check "without OpenSSL 3 or a manifest key the install is refused" no_manifest_key_refused
# The installer runs as root and takes its tools from the system's directories
# only: never from the caller's PATH, nor from Homebrew's, which an ordinary
# account owns.
planted_tools_ignored() {
  rm -f "${WORK}/planted-ran"
  plant_keg
  INSTALL_PATH="${PLANTED}:$PATH" signed_install "${WORK}/planted.log" openssl3 \
    --update-public-key "$ED_PUB" --manifest-public-key "$P256_PUB"
  ok=$?
  unplant_keg
  [ "$ok" = 0 ] && [ ! -e "${WORK}/planted-ran" ]
}
check "an openssl or curl planted in PATH or Homebrew's keg is never run" planted_tools_ignored
signed_version_installed() { grep -qx '9.9.11' <<<"$("$NEW_DEST" -print-version)"; }
check "the agent from the signed install is still in place" signed_version_installed

echo "== uninstalling =="
# What an agent leaves beside itself once it has run for a while: its log, a
# rollback copy from a self-update, and what fetching the remote sidecar
# leaves (the sidecar itself and its log only on Linux; on macOS the sidecar
# is the bundle).
AGENT_DIR="$(dirname "$NEW_DEST")"
LEFTOVERS="agent.log agent.log.1 rmm-agent.old rmm-remote.etag rmm-remote.new"
[ "$OS" = "darwin" ] || LEFTOVERS="$LEFTOVERS rmm-remote rmm-remote.log"
for name in $LEFTOVERS; do printf 'x' > "${AGENT_DIR}/${name}"; done
mkdir -p "${AGENT_DIR}/rmm-remote.new.stage"
# Not ours: only removed when an agent sat beside it, so this must survive.
if [ "$OS" = "darwin" ]; then printf 'x' > /usr/local/bin/agent.log; fi
# With the planted tools first in PATH, as `sudo` hands it over on a Mac.
rm -f "${WORK}/agent-actions" "${WORK}/planted-ran"
env PATH="${PLANTED}:$PATH" bash "${REPO_ROOT}/deploy/public/uninstall.sh" >"${WORK}/uninstall.log" 2>&1 ||
  { echo "  FAIL: uninstall failed"; cat "${WORK}/uninstall.log"; fail=1; }
check "uninstall never ran the agent binary" test ! -e "${WORK}/agent-actions"
check "nor a tool planted in the caller's PATH" test ! -e "${WORK}/planted-ran"
leftovers_gone() {
  for name in $LEFTOVERS rmm-remote.new.stage; do
    [ ! -e "${AGENT_DIR}/${name}" ] || { echo "    still there: ${AGENT_DIR}/${name}"; return 1; }
  done
}
check "uninstall removed the agent's log, rollback copy and sidecar files" leftovers_gone
if [ "$OS" = "darwin" ]; then
  check "and with nothing left in it, the agent's directory" test ! -e "$AGENT_DIR"
  check "an agent.log in /usr/local/bin with no agent beside it was left alone" test -e /usr/local/bin/agent.log
  rm -f /usr/local/bin/agent.log
fi
check "uninstall removed the agent" test ! -e "$NEW_DEST"
check "uninstall removed the service definition" test ! -e "$SERVICE_PATH"
check "uninstall removed the enrolment state" test ! -e "$STATE_DIR"

echo "== a file at the previous location with no service is never run =="
# On a Mac /usr/local/bin usually belongs to the account that owns Homebrew. An
# rmm-agent planted there, with no LaunchDaemon running it, must not be run as
# root by an install or an uninstall.
if [ "$OS" = "darwin" ]; then
  mkdir -p "$(dirname "$LEGACY_DEST")"
  printf '#!/bin/sh\n: > "%s"\nexit 0\n' "${WORK}/legacy-ran" > "$LEGACY_DEST"
  chmod 0755 "$LEGACY_DEST"
  rm -f "${WORK}/legacy-ran"
  if bash "${REPO_ROOT}/deploy/public/install.sh" \
      --server "http://127.0.0.1:${PORT}" --token stub-token --lab-mode >"${WORK}/planted-legacy.log" 2>&1; then
    check "a fresh install did not run it" test ! -e "${WORK}/legacy-ran"
    check "and said it was ignored" grep -q "Ignoring $LEGACY_DEST" "${WORK}/planted-legacy.log"
    check "and installed at the new location" test -x "$NEW_DEST"
  else
    echo "  FAIL: a fresh install with a stray file at the previous location failed"
    cat "${WORK}/planted-legacy.log"
    fail=1
  fi
  bash "${REPO_ROOT}/deploy/public/uninstall.sh" >/dev/null 2>&1 || { echo "  FAIL: uninstall failed"; fail=1; }
  check "nor did the uninstall" test ! -e "${WORK}/legacy-ran"
  check "which removed it with the rest" test ! -e "$LEGACY_DEST"
  check "and left no agent behind" test ! -e "$NEW_DEST"
fi

[ "$fail" = "0" ] || { echo "installer migration test FAILED"; exit 1; }
echo "installer migration test passed"
