#!/bin/bash
# Sign a macOS agent binary with the stable identifier io.openrmm.agent.
#
# Go's linker gives an arm64 binary an ad-hoc signature under the identifier
# "a.out" (every `go build` binary carries the same one) and leaves an amd64
# binary unsigned. macOS applies a privacy grant made by an MDM profile (Full
# Disk Access, for one) only to signed code, and the profile has to name that
# code by a requirement it still meets after the agent updates itself. A signed
# binary with its own identifier gives it one: `identifier "io.openrmm.agent"`,
# plus the certificate's anchor when RMM_MACOS_CODESIGN_IDENTITY signs it.
#
# Usage: sign-macos-agent.sh <binary>...
# RMM_MACOS_CODESIGN_IDENTITY selects a keychain identity; without it the
# signature is ad hoc, which still carries the identifier.
#
# Sign before the release signatures and checksums are made: codesign rewrites
# the file.
set -euo pipefail

identity="${RMM_MACOS_CODESIGN_IDENTITY:--}"
for binary in "$@"; do
  codesign --sign "$identity" --force --identifier io.openrmm.agent "$binary"
  codesign --verify --strict -R='identifier "io.openrmm.agent"' "$binary"
  echo "signed $binary as io.openrmm.agent"
done
