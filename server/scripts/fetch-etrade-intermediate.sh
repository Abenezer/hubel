#!/usr/bin/env bash
# Re-download the GlobalSign intermediate that etrade.gov.et does not send.
# Browsers fetch it through AIA; Go does not. Run this when the chain rotates
# and commit the refreshed PEM.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
CERT="$ROOT/deploy/certs/gsgccr3evtlsca2025.crt"

mkdir -p "$ROOT/deploy/certs"
curl -fsS http://secure.globalsign.com/cacert/gsgccr3evtlsca2025.crt -o "$CERT"

# GlobalSign serves the AIA file as DER; Go's x509 pool needs PEM.
if ! grep -q -- "-----BEGIN CERTIFICATE-----" "$CERT"; then
  openssl x509 -inform DER -in "$CERT" -outform PEM -out "$CERT.pem"
  mv "$CERT.pem" "$CERT"
fi

openssl x509 -in "$CERT" -noout -subject
