#!/usr/bin/env bash
# Cross-check: a signature wacli makes with a secret read through
# --webhook-secret-file must be accepted by the relay's real verifier
# (whatsapp_relay.inbound.signature_ok), reading the same file with the
# relay's read_private. Uses a fake secret only.
#
# Usage: scripts/check-webhook-secret-relay.sh /path/to/fernando-cli
set -euo pipefail

relay_repo=${1:?usage: $0 PATH_TO_FERNANDO_CLI_CHECKOUT}
wacli_repo=$(cd "$(dirname "$0")/.." && pwd)
relay_pkg="$relay_repo/packages/whatsapp-relay"
[ -d "$relay_pkg" ] || { echo "no relay package at $relay_pkg" >&2; exit 2; }

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
secret_file="$work/secret"
printf 'fake-secret-123\n' >"$secret_file"
chmod 600 "$secret_file"

# The Go test signs a fixed body with the secret read from $secret_file.
sig=$(cd "$wacli_repo" && WACLI_CROSSCHECK_SECRET_FILE="$secret_file" \
	go test ./internal/app -run '^TestWebhookSignatureFromSecretFile$' -v -count=1 |
	sed -n 's/.*SIGNATURE //p')
[ -n "$sig" ] || { echo "wacli test did not print a signature" >&2; exit 1; }

cd "$relay_pkg"
SIG="$sig" SECRET_FILE="$secret_file" uv run python -c '
import os, sys
from pathlib import Path
from whatsapp_relay.config import read_private
from whatsapp_relay.inbound import signature_ok

secret = read_private(Path(os.environ["SECRET_FILE"]))
sig = os.environ["SIG"]
body = b"{\"ChatJID\":\"123@s.whatsapp.net\",\"Text\":\"hello\"}"
ok = signature_ok(secret, body, sig)
bad = signature_ok(secret, body + b" ", sig)
print(f"relay secret={secret!r} wacli signature={sig}")
print(f"relay accepts wacli signature: {ok}; rejects tampered body: {not bad}")
sys.exit(0 if ok and not bad else 1)
'
