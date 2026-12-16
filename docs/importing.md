# Importing

Settings → **Import** copies existing mail into a Mailsail mailbox, and from
a Google Takeout archive also calendars, contacts and Drive files. What is
already there is skipped, so running an import again is safe. Members can
import into mailboxes they can write; admins into any mailbox.

## From Google with Google Takeout

1. Go to [takeout.google.com](https://takeout.google.com), choose
   **Deselect all**, then tick what to bring over: **Mail**, **Calendar**,
   **Contacts** and **Drive**, and export as **.zip** (not `.tgz`).
2. In Mailsail, open Settings → Import, choose the mailbox, pick
   **Google Takeout or files**, and choose the downloaded `.zip` files as
   they are. A large export comes as several zips; pick them all at once.

The files are uploaded in 8 MiB parts. If the upload is interrupted, choose
the same files again and it carries on. Once uploaded, the import runs on the
server; you can close the page. The import list shows how many messages,
events, contacts and Drive files were imported, skipped and failed.

What goes where:

| In the archive | Goes to | Skipped when already there |
| --- | --- | --- |
| `Mail/*.mbox` | The mailbox, by Gmail labels (below) | Same Message-ID, or same content without one |
| `Calendar/*.ics` | One calendar per file, named as in the file | Same event UID |
| `Contacts/**/*.vcf` | The default address book of the mailbox's owner | Same UID; without a UID, same email address |
| `Drive/…` | A **Google Drive** folder in the owner's Drive, folder tree kept | A file of that name in that folder |
| `.eml` files anywhere | The mailbox, like a plain mbox | As for mail |

Calendars, contacts and Drive files go to the mailbox's owner (for a shared
mailbox without one, to whoever started the import). Google Docs, Sheets and
Slides are imported as the `.docx`, `.xlsx` and `.pptx` files Takeout
exported them as. Drive files are only copied while the workspace has
storage left; the rest are counted as failed, and importing the same archive
again after making room adds them. Everything else in the archive is left
out.

Gmail labels are mapped like this: each message goes into one folder — Inbox,
Sent, Drafts, Spam (Junk) or Trash if it has one of those labels, otherwise
its first own label (`Work/Clients` becomes a folder Clients inside Work), or
Archive. Every other label becomes a tag (keyword), and Starred, Important
and Unread become the matching flags. Chats are skipped.

## From files

The same choice takes files exported from other apps, one or many at once:

- `.mbox` (an unzipped Takeout `.mbox` keeps its labels as above; any other
  mbox has no folders, so mail the mailbox sent goes to Sent and the rest to
  the Inbox, marked read),
- `.eml` messages, filed like a plain mbox,
- `.ics` calendars and `.vcf` contacts, as in the table above,
- a `.zip` of any of these.

Releases up to 0.0.22 cut a message in two at any line of text starting with
"From " that the exporting app had not quoted, leaving extra messages without
a sender or subject. Import the same `.mbox` or `.zip` again to repair that:
each cut message is replaced by the whole one, in the folder and with the
flags it has now, and the pieces are deleted for good. Only messages whose
content is exactly such a piece are touched.

## From any provider over IMAP

Choose **Another server (IMAP)** and enter the server, user name and
password. Mailsail checks the login first, then copies every folder once:
Inbox, Sent, Drafts, Junk, Trash and Archive are matched to their Mailsail
folders, other folders are recreated, and read, starred, answered and draft
state and dates are kept. New mail is not synced afterwards; run the import
again to pick up anything that arrived since.

| Provider | Server | Notes |
| --- | --- | --- |
| Gmail | `imap.gmail.com` | Turn on 2-Step Verification and create an [app password](https://myaccount.google.com/apppasswords). Labels become folders and tags as above. Takeout is faster for large mailboxes. |
| iCloud | `imap.mail.me.com` | Use an app-specific password. |
| Fastmail | `imap.fastmail.com` | Use an app password. |

The password is stored encrypted only while the import runs and is erased
when it ends. Mailsail refuses to connect to private network addresses.

## Limits

- Messages over 50 MiB are skipped and counted as failed.
- An upload is at most 200 GB and 1,000 files; a zip at most a million
  entries. `.ics` and `.vcf` files are at most 20 MB, Drive files 5 GB.
- An entry that expands more than 200 times when unzipped (over 1 MB) is
  refused as a zip bomb and counted as failed.
- One import at a time per mailbox.
- Uploads not finished within 7 days are canceled and their parts deleted.
