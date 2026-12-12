#!/bin/sh
# Makes the Play upload key once: apps/android/upload.jks (alias "upload")
# and keystore.properties naming it, both kept out of git. Keep a backup of
# both somewhere other than this machine. Play App Signing keeps the key
# users' installs are signed with; this one only proves an upload is yours
# (a lost upload key can be reset in Play Console, with a wait).
set -eu
cd "$(dirname "$0")/.."
if [ -e upload.jks ] || [ -e keystore.properties ]; then
  echo "upload.jks or keystore.properties already exists; not overwriting" >&2
  exit 1
fi
PASS=$(openssl rand -base64 24 | tr -d '/+=')
umask 077
keytool -genkeypair -v -keystore upload.jks -alias upload -keyalg RSA -keysize 4096 -validity 10000 \
  -storepass "$PASS" -keypass "$PASS" -dname "CN=Mailsail" >/dev/null
cat > keystore.properties <<EOF
storeFile=upload.jks
storePassword=$PASS
keyAlias=upload
keyPassword=$PASS
EOF
echo "wrote upload.jks and keystore.properties"
keytool -list -v -keystore upload.jks -storepass "$PASS" | grep -E "SHA1|SHA256" | head -2
