# Importing mail

Settings → **Import mail** copies existing mail into a Mailsail mailbox. Mail
that is already there is skipped, so running an import again is safe. Members
can import into mailboxes they can write; admins into any mailbox.

## From Gmail with Google Takeout

1. Go to [takeout.google.com](https://takeout.google.com), choose
   **Deselect all**, then tick only **Mail**, and export.
2. Download and unzip the archive. The mail is in
   `Takeout/Mail/All mail Including Spam and Trash.mbox`.
3. In Mailsail, open Settings → Import mail, choose the mailbox, pick
   **Google Takeout file**, and choose the `.mbox` file.

The file is uploaded in 8 MiB parts. If the upload is interrupted, choose the
same file again and it carries on. Once uploaded, the import runs on the
server; you can close the page.

Gmail labels are mapped like this: each message goes into one folder — Inbox,
Sent, Drafts, Spam (Junk) or Trash if it has one of those labels, otherwise
its first own label (`Work/Clients` becomes a folder Clients inside Work), or
Archive. Every other label becomes a tag (keyword), and Starred, Important
and Unread become the matching flags. Chats are skipped.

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
- One import at a time per mailbox.
- Uploads not finished within 7 days are canceled and their parts deleted.
