#!/usr/bin/env bash
# Signs the companion binaries in $1 with a Developer ID and notarizes them.
# Needs: MACOS_CERT_P12 (base64), MACOS_CERT_PASSWORD, MACOS_SIGN_IDENTITY and an App Store
# Connect API key (MACOS_NOTARY_KEY base64 .p8, MACOS_NOTARY_KEY_ID, MACOS_NOTARY_ISSUER).
set -euo pipefail
dir="$1"
keychain="$RUNNER_TEMP/rmc.keychain-db"
pass="$(openssl rand -hex 16)"
echo "$MACOS_CERT_P12" | base64 --decode > "$RUNNER_TEMP/cert.p12"
security create-keychain -p "$pass" "$keychain"
security set-keychain-settings -lut 3600 "$keychain"
security unlock-keychain -p "$pass" "$keychain"
security import "$RUNNER_TEMP/cert.p12" -k "$keychain" -P "$MACOS_CERT_PASSWORD" -T /usr/bin/codesign
security set-key-partition-list -S apple-tool:,apple: -s -k "$pass" "$keychain" >/dev/null
security list-keychains -d user -s "$keychain" login.keychain-db
rm "$RUNNER_TEMP/cert.p12"

for bin in "$dir"/rmc-companion*; do
  [ -f "$bin" ] && [ -x "$bin" ] || continue
  codesign --force --options runtime --timestamp --sign "$MACOS_SIGN_IDENTITY" "$bin"
done

echo "$MACOS_NOTARY_KEY" | base64 --decode > "$RUNNER_TEMP/notary.p8"
ditto -c -k --keepParent "$dir" "$RUNNER_TEMP/notarize.zip"
xcrun notarytool submit "$RUNNER_TEMP/notarize.zip" --wait \
  --key "$RUNNER_TEMP/notary.p8" --key-id "$MACOS_NOTARY_KEY_ID" --issuer "$MACOS_NOTARY_ISSUER"
rm "$RUNNER_TEMP/notary.p8" "$RUNNER_TEMP/notarize.zip"
security delete-keychain "$keychain"
