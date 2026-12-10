#!/bin/sh
# Fetches GRDB and switches it to SQLCipher, following GRDB's own
# instructions (the "GRDB+SQLCipher" comments in its Package.swift), into
# apps/.deps/GRDB.swift, where MailsailKit expects it. Run it once before
# building the Apple apps, and again after changing the version.
set -eu
VERSION=v7.12.1
cd "$(dirname "$0")/.."
DEST=.deps/GRDB.swift
if [ -f "$DEST/.mailsail-$VERSION" ]; then
  exit 0
fi
rm -rf "$DEST"
mkdir -p .deps
git -c advice.detachedHead=false clone --quiet --depth 1 --branch "$VERSION" https://github.com/groue/GRDB.swift.git "$DEST"
python3 -I scripts/patch-grdb.py "$DEST/Package.swift"
touch "$DEST/.mailsail-$VERSION"
echo "GRDB $VERSION with SQLCipher is in $DEST"
