#!/bin/sh
# Builds the Mac app for download outside the App Store: archived with
# Developer ID, notarized and stapled, in a signed and notarized disk image.
#
#   apps/macos/scripts/release.sh [version]     # default: MARKETING_VERSION in project.yml
#
# The Mac app has its own version, released as the tag mac-v<version> with
# its notes in docs/releases/mac/<version>.json (scripts/release.py).
# Writes apps/macos/build/release/Mailsail-<version>.dmg, its .sha256, and
# Mailsail-<version>.dmg.json: what mailsail.app/appcast.xml tells Sparkle
# about the update, with the image's EdDSA signature and the release notes
# in each language.
#
# Environment:
#   MAILSAIL_TEAM_ID         the Apple team to sign with (required)
#   MAILSAIL_NOTARY_PROFILE  a notarytool keychain profile, made once with
#                            `xcrun notarytool store-credentials`
#   or, as in CI, an App Store Connect API key, used both to notarize and to
#   let Xcode create the Developer ID provisioning profiles:
#   MAILSAIL_ASC_KEY_PATH, MAILSAIL_ASC_KEY_ID, MAILSAIL_ASC_ISSUER
#   MAILSAIL_KEYCHAIN        a keychain to sign from (CI), else the default
#   MAILSAIL_PROFILES        a folder of Developer ID provisioning profiles
#                            (CI), app and extension: installed, so the build
#                            is signed without asking Apple for anything
#   MAILSAIL_SPARKLE_KEY_FILE  Sparkle's private key (CI); else the key
#                            stored by Sparkle's generate_keys --account mailsail
#   MAILSAIL_SKIP_NOTARIZE=1 stop after signing, to check a build locally
#   MAILSAIL_BUILD, MAILSAIL_APPCAST_URL  another build number or update feed (tests)
#   MAILSAIL_UPLOAD=1        attach the image to the GitHub release mac-v<version>
set -eu

cd "$(dirname "$0")/../../.."
ROOT=$(pwd)
VERSION=${1:-$(sed -n 's/^ *MARKETING_VERSION: *"\(.*\)"/\1/p' apps/macos/project.yml | head -1)}
VERSION=${VERSION#mac-}
VERSION=${VERSION#v}
# Release notes in every language; the release waits for them.
python3 scripts/release.py check mac "$VERSION"
NOTES=$(python3 scripts/release.py notes mac "$VERSION" --format sparkle)
# A build number that only grows: the commit count.
BUILD=${MAILSAIL_BUILD:-$(git rev-list --count HEAD)}
: "${MAILSAIL_TEAM_ID:?set MAILSAIL_TEAM_ID to the Apple team that signs the app}"

OUT=$ROOT/apps/macos/build/release
APP=$OUT/export/Mailsail.app
DMG=$OUT/Mailsail-$VERSION.dmg
rm -rf "$OUT"
mkdir -p "$OUT"

step() { printf '\n==> %s\n' "$*"; }

# Xcode's and notarytool's ways to authenticate.
set --
NOTARY=""
if [ -n "${MAILSAIL_ASC_KEY_PATH:-}" ]; then
  set -- -authenticationKeyPath "$MAILSAIL_ASC_KEY_PATH" -authenticationKeyID "$MAILSAIL_ASC_KEY_ID" \
    -authenticationKeyIssuerID "$MAILSAIL_ASC_ISSUER"
  NOTARY="--key $MAILSAIL_ASC_KEY_PATH --key-id $MAILSAIL_ASC_KEY_ID --issuer $MAILSAIL_ASC_ISSUER"
elif [ -n "${MAILSAIL_NOTARY_PROFILE:-}" ]; then
  NOTARY="--keychain-profile $MAILSAIL_NOTARY_PROFILE"
fi
if [ -z "$NOTARY" ] && [ "${MAILSAIL_SKIP_NOTARIZE:-}" != 1 ]; then
  echo "Set MAILSAIL_NOTARY_PROFILE or the MAILSAIL_ASC_* key to notarize, or MAILSAIL_SKIP_NOTARIZE=1." >&2
  exit 1
fi
KEYCHAIN=""
[ -n "${MAILSAIL_KEYCHAIN:-}" ] && KEYCHAIN="--keychain $MAILSAIL_KEYCHAIN"

notarize() {
  # shellcheck disable=SC2086 # NOTARY holds several arguments.
  xcrun notarytool submit "$1" $NOTARY --wait --timeout 1h --output-format json > "$OUT/notary.json" || true
  id=$(plutil -extract id raw "$OUT/notary.json" 2>/dev/null || true)
  status=$(plutil -extract status raw "$OUT/notary.json" 2>/dev/null || true)
  if [ "$status" != Accepted ]; then
    echo "Notarization of $(basename "$1") ended as '${status:-unknown}'." >&2
    # shellcheck disable=SC2086
    [ -n "$id" ] && xcrun notarytool log "$id" $NOTARY >&2
    exit 1
  fi
}

step "Mailsail $VERSION ($BUILD) for team $MAILSAIL_TEAM_ID"
apps/scripts/grdb-sqlcipher.sh
(cd apps/macos && xcodegen --quiet)

if [ -n "${MAILSAIL_PROFILES:-}" ]; then
  # Archive without a certificate: automatic signing would make a new
  # development certificate on every CI machine, until the team has as many
  # as Apple allows. The export signs with Developer ID.
  set -- CODE_SIGNING_ALLOWED=NO AppIdentifierPrefix="$MAILSAIL_TEAM_ID."
else
  set -- -allowProvisioningUpdates "$@"
fi

step "Archive"
xcodebuild archive -quiet -project apps/macos/Mailsail.xcodeproj -scheme Mailsail -configuration Release \
  -destination 'generic/platform=macOS' -archivePath "$OUT/Mailsail.xcarchive" -derivedDataPath apps/macos/build/dd \
  "$@" \
  DEVELOPMENT_TEAM="$MAILSAIL_TEAM_ID" MARKETING_VERSION="$VERSION" CURRENT_PROJECT_VERSION="$BUILD" \
  ${MAILSAIL_APPCAST_URL:+MAILSAIL_APPCAST_URL="$MAILSAIL_APPCAST_URL"} \
  ${KEYCHAIN:+OTHER_CODE_SIGN_FLAGS="$KEYCHAIN"}

if [ -n "${MAILSAIL_PROFILES:-}" ]; then
  step "Entitlements and profiles for the export"
  # The export takes the entitlements from the archive's signature: an ad
  # hoc one, the extension first.
  adhoc() { # bundle, bundle id, entitlements file
    sed -e "s/\$(AppIdentifierPrefix)/$MAILSAIL_TEAM_ID./g" -e "s/\$(PRODUCT_BUNDLE_IDENTIFIER)/$2/g" "$3" > "$OUT/adhoc.entitlements"
    codesign --force --sign - --options runtime --entitlements "$OUT/adhoc.entitlements" "$1"
    rm "$OUT/adhoc.entitlements"
  }
  archived=$OUT/Mailsail.xcarchive/Products/Applications/Mailsail.app
  adhoc "$archived/Contents/PlugIns/NotificationService.appex" app.mailsail.mac.NotificationService \
    apps/macos/NotificationService/Store.entitlements
  adhoc "$archived" app.mailsail.mac apps/macos/Mailsail/Store.entitlements
  # Installed, Xcode picks the profiles up without asking Apple, which an
  # API key without profile access cannot.
  dest="$HOME/Library/Developer/Xcode/UserData/Provisioning Profiles"
  mkdir -p "$dest"
  for p in "$MAILSAIL_PROFILES"/*.provisionprofile; do
    security cms -D -i "$p" > "$OUT/profile.plist"
    cp "$p" "$dest/$(plutil -extract UUID raw "$OUT/profile.plist").provisionprofile"
  done
  rm -f "$OUT/profile.plist"
  set --
fi

step "Export with Developer ID"
cat > "$OUT/ExportOptions.plist" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>method</key><string>developer-id</string>
  <key>teamID</key><string>$MAILSAIL_TEAM_ID</string>
  <key>signingStyle</key><string>automatic</string>
  <key>destination</key><string>export</string>
</dict>
</plist>
EOF
xcodebuild -exportArchive -quiet -archivePath "$OUT/Mailsail.xcarchive" -exportPath "$OUT/export" \
  -exportOptionsPlist "$OUT/ExportOptions.plist" "$@"

step "Check the signature"
codesign --verify --deep --strict --verbose=2 "$APP"
codesign -dvv "$APP" 2>&1 | grep -E '^(Authority=Developer ID Application|TeamIdentifier|Runtime Version|Timestamp)'
ents=$(codesign -d --entitlements - --xml "$APP" 2>/dev/null)
echo "$ents" | grep -q 'aps-environment.*production' || {
  echo "The app is not signed for production push (aps-environment)." >&2
  exit 1
}

if [ "${MAILSAIL_SKIP_NOTARIZE:-}" != 1 ]; then
  # The app first, so it carries its own ticket once copied out of the image.
  step "Notarize the app"
  ditto -c -k --keepParent "$APP" "$OUT/Mailsail.zip"
  notarize "$OUT/Mailsail.zip"
  xcrun stapler staple "$APP"
  rm "$OUT/Mailsail.zip"
fi

step "Disk image"
STAGE=$OUT/dmg
mkdir -p "$STAGE"
ditto "$APP" "$STAGE/Mailsail.app"
ln -s /Applications "$STAGE/Applications"
hdiutil create -quiet -volname "Mailsail" -srcfolder "$STAGE" -fs HFS+ -format ULFO -ov "$DMG"
rm -rf "$STAGE"
# The team's Developer ID certificate, by hash: a keychain may hold several.
# shellcheck disable=SC2086
IDENTITY=$(security find-identity -v -p codesigning ${MAILSAIL_KEYCHAIN:-} |
  awk -v team="($MAILSAIL_TEAM_ID)\"" '/"Developer ID Application: / && index($0, team) { print $2; exit }')
[ -n "$IDENTITY" ] || { echo "No Developer ID Application certificate for team $MAILSAIL_TEAM_ID." >&2; exit 1; }
# shellcheck disable=SC2086
codesign --sign "$IDENTITY" --timestamp $KEYCHAIN "$DMG"

if [ "${MAILSAIL_SKIP_NOTARIZE:-}" != 1 ]; then
  step "Notarize the disk image"
  notarize "$DMG"
  xcrun stapler staple "$DMG"
  spctl --assess --type open --context context:primary-signature --verbose=2 "$DMG"
  spctl --assess --type execute --verbose=2 "$APP"
fi

step "Sign the update for Sparkle"
SIGN_UPDATE=$(find apps/macos/build/dd/SourcePackages/artifacts -path '*/Sparkle/bin/sign_update' -type f | head -1)
[ -n "$SIGN_UPDATE" ] || { echo "Sparkle's sign_update is missing." >&2; exit 1; }
if [ -n "${MAILSAIL_SPARKLE_KEY_FILE:-}" ]; then
  SIG=$("$SIGN_UPDATE" -p --ed-key-file "$MAILSAIL_SPARKLE_KEY_FILE" "$DMG")
else
  SIG=$("$SIGN_UPDATE" -p --account mailsail "$DMG")
fi
LENGTH=$(stat -f %z "$DMG")
MIN_OS=$(plutil -extract LSMinimumSystemVersion raw "$APP/Contents/Info.plist")
python3 -I -c 'import json, sys
v, build, min_os, length, sig, notes, out = sys.argv[1:]
doc = {"version": v, "build": build, "minimum_system_version": min_os, "length": int(length),
       "ed_signature": sig, "notes": json.loads(notes)}
open(out, "w").write(json.dumps(doc, ensure_ascii=False) + "\n")' \
  "$VERSION" "$BUILD" "$MIN_OS" "$LENGTH" "$SIG" "$NOTES" "$DMG.json"

(cd "$OUT" && shasum -a 256 "$(basename "$DMG")" > "$(basename "$DMG").sha256")
step "Done: $DMG"

if [ "${MAILSAIL_UPLOAD:-}" = 1 ]; then
  step "Attach to the GitHub release mac-v$VERSION"
  gh release upload "mac-v$VERSION" "$DMG" "$DMG.sha256" "$DMG.json" --clobber
fi
