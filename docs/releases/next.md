Changes on dev that are not released yet. Add a line with each change; at
release time this becomes docs/releases/vX.Y.Z.md and VERSION names X.Y.Z.

**Changes**

- Hosted sign-up: "Open your mail" on the last page signs the new owner in
  (a one-time link, valid for an hour) instead of opening the sign-in page.
- Signing in again with an account already on the browser no longer lists
  it twice in the account chooser.
- Import takes Google Takeout `.zip` archives as downloaded, several at once:
  besides mail, each calendar becomes a calendar of its own, contacts go to
  the address book, and the Drive folder is copied (folder tree kept, Google
  documents as the exported `.docx`/`.xlsx`) into a "Google Drive" folder,
  within the storage quota. `.eml` files (one, many, or a zip of them), and
  `.ics`/`.vcf` files, can be imported too. Re-imports skip what is already
  there (Message-ID or content, event UID, contact UID or email, file name),
  and the import list shows counts for each kind.
