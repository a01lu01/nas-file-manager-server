#!/bin/bash
# Run from desktop-worker after the Tauri .app build. Never edit the live installation.
set -euo pipefail
umask 077
case "${NFM_CHANNEL:-}" in
  release)
    : "${NFM_APPLE_TEAM_ID:?missing Apple team}" "${NFM_MAC_IDENTITY:?missing Developer ID Application identity}"
    [[ "$NFM_APPLE_TEAM_ID" =~ ^[A-Z0-9]{10}$ && "$NFM_MAC_IDENTITY" == "Developer ID Application: "* ]]
    [[ "$NFM_MAC_IDENTITY" == *"($NFM_APPLE_TEAM_ID)" ]]
    if [[ -z "${NFM_NOTARY_PROFILE:-}" ]]; then
      : "${NFM_NOTARY_P8_BASE64:?missing notary credentials}" "${NFM_NOTARY_KEY_ID:?}" "${NFM_NOTARY_ISSUER:?}"
    fi
    ;;
  internal-preview|internal) ;;
  *) echo 'Unknown channel' >&2; exit 2 ;;
esac

bundle=src-tauri/target/release/bundle
app_name="NFM Media Worker.app"
[[ -d "$bundle/macos/$app_name" ]]
scratch=$(mktemp -d "${RUNNER_TEMP:-${TMPDIR:-/tmp}}/nfm-sign.XXXXXXXX")
staging="$scratch/image"
keychain=""
cleanup() {
  if [[ -n "$keychain" ]]; then security delete-keychain "$keychain" >/dev/null 2>&1 || true; fi
  rm -rf -- "$scratch"
}
trap cleanup EXIT
mkdir "$staging"
app="$staging/$app_name"
ditto "$bundle/macos/$app_name" "$app"
mac="$app/Contents/MacOS"
manifest="$app/Contents/Resources/resources/sidecar-checksums.json"
[[ -f "$manifest" ]] || manifest="$app/Contents/Resources/sidecar-checksums.json"
[[ -f "$manifest" ]]
identifier=$(/usr/libexec/PlistBuddy -c "Print :CFBundleIdentifier" "$app/Contents/Info.plist")
[[ "$identifier" == com.nfm.media.worker ]]
signer=(--force --sign - --timestamp=none)
if [[ "$NFM_CHANNEL" == release ]]; then
  signer=(--force --sign "$NFM_MAC_IDENTITY" --timestamp --options runtime)
  dmg_signer=(--force --sign "$NFM_MAC_IDENTITY" --timestamp)
  if [[ -n "${NFM_CERTIFICATE_BASE64:-}" ]]; then
    : "${NFM_CERTIFICATE_PASSWORD:?missing certificate password}"
    keychain="$scratch/worker.keychain-db"
    pass=$(openssl rand -hex 24)
    security create-keychain -p "$pass" "$keychain"
    security unlock-keychain -p "$pass" "$keychain"
    printf '%s' "$NFM_CERTIFICATE_BASE64" | base64 -D > "$scratch/cert.p12"
    security import "$scratch/cert.p12" -k "$keychain" -P "$NFM_CERTIFICATE_PASSWORD" -T /usr/bin/codesign >/dev/null
    security set-key-partition-list -S apple-tool:,apple:,codesign: -s -k "$pass" "$keychain" >/dev/null
    unset NFM_CERTIFICATE_PASSWORD NFM_CERTIFICATE_BASE64 pass
    signer+=(--keychain "$keychain")
    dmg_signer+=(--keychain "$keychain")
  fi
  if [[ -n "${NFM_NOTARY_PROFILE:-}" ]]; then
    notary=(--keychain-profile "$NFM_NOTARY_PROFILE")
  else
    printf '%s' "$NFM_NOTARY_P8_BASE64" | base64 -D > "$scratch/AuthKey.p8"
    unset NFM_NOTARY_P8_BASE64
    notary=(--key "$scratch/AuthKey.p8" --key-id "$NFM_NOTARY_KEY_ID" --issuer "$NFM_NOTARY_ISSUER")
  fi
fi

# Tauri may have re-signed helpers while bundling. Restore the three verified
# inputs in the staging copy, sign inside out, then refresh the bundled hashes.
for name in nfm-media-worker ffmpeg ffprobe; do
  target="$mac/$name"
  [[ -f "$target" && ! -L "$target" && -s "src-tauri/binaries/$name-aarch64-apple-darwin" ]]
  cp "src-tauri/binaries/$name-aarch64-apple-darwin" "$target"
  chmod 755 "$target"
  if [[ "$NFM_CHANNEL" == release ]]; then
    codesign "${signer[@]}" "$target"
  elif ! codesign --verify --strict "$target" 2>/dev/null; then
    codesign "${signer[@]}" "$target"
  fi
  codesign --verify --strict "$target"
done
refresh_checksums() {
  node - "$manifest" "$mac" "$1" <<'NODE'
const fs=require('node:fs'), crypto=require('node:crypto'), path=require('node:path'), assert=require('node:assert/strict');
const [file,mac,op]=process.argv.slice(2);
const data=JSON.parse(fs.readFileSync(file));
assert.deepEqual(Object.keys(data.binaries).sort(),['ffmpeg','ffprobe','nfm-media-worker']);
for (const name of Object.keys(data.binaries)) {
  const actual=crypto.createHash('sha256').update(fs.readFileSync(path.join(mac,name))).digest('hex');
  if(op==='verify') assert.equal(data.binaries[name],actual);
  else data.binaries[name]=actual;
}
if(op==='write') fs.writeFileSync(file,JSON.stringify(data,null,2)+'\n');
NODE
}
refresh_checksums write
codesign "${signer[@]}" "$app"
codesign --verify --deep --strict "$app"
refresh_checksums verify
if [[ "$NFM_CHANNEL" == release ]]; then
  for target in "$app" "$mac/nfm-media-worker" "$mac/ffmpeg" "$mac/ffprobe"; do
    codesign --verify --strict -R="anchor apple generic and certificate leaf[subject.OU] = \"$NFM_APPLE_TEAM_ID\"" "$target"
    codesign -dv --verbose=4 "$target" 2>&1 | grep -E '^CodeDirectory .*flags=.*runtime'
  done
fi
ln -s /Applications "$staging/Applications"
mkdir -p "$bundle/dmg"
version=$(node -p 'require("./src-tauri/tauri.conf.json").version')
dmg="$bundle/dmg/NFM Media Worker_${version}_aarch64.dmg"
hdiutil create -srcfolder "$staging" -volname "NFM Media Worker" -fs HFS+ -format UDZO "$dmg"
if [[ "$NFM_CHANNEL" == release ]]; then
  codesign "${dmg_signer[@]}" "$dmg"
  xcrun notarytool submit "$dmg" "${notary[@]}" --wait --output-format json > "$scratch/result.json"
  node -e 'if (require(process.argv[1]).status !== "Accepted") process.exit(1)' "$scratch/result.json"
  xcrun stapler staple "$dmg"
  xcrun stapler validate "$dmg"
  codesign --verify --strict "$dmg"
  spctl -a -t open --context context:primary-signature "$dmg"
else
  echo "Internal test DMG. Ad hoc application signature, no notarization."
fi
hdiutil verify "$dmg"
