# Drive

Every user has a drive at `/drive` in the web client: files and folders of
their own, files others shared with them, links that share files with
anyone, a trash, and search by name.

## Uploading

Files of up to 5 GB upload in 8 MB parts. If the connection drops or the
tab is closed, choosing the same file in the same folder again carries on
from the first missing part (the browser remembers the upload). Uploads
left unfinished for 7 days are deleted.

When a workspace has a storage limit, an upload is refused before it
starts if the file would not fit; the message says the workspace is out of
storage. Mail, files, files in the trash and the declared size of uploads
in progress all count. Self-hosted workspaces have no limit unless one is
set.

Attachments in mail can be saved to the drive with **Save to drive** next
to each attachment; the copy goes to the top of the drive.

## Sharing with people and groups

**Share → People** shares a file or folder with someone in the workspace,
or with a [group](groups.md), as a *viewer* or an *editor*. Sharing a
folder shares everything in it, including files added later.

- Viewers can open and download.
- Editors can also upload, rename, move and delete inside it, and share
  it with more people and groups, change their roles or take them off.
- Only the owner can make links to it.

What an editor adds still belongs to the folder's owner and uses the
owner's storage, and what an editor deletes goes to the owner's trash.
Editors cannot move items out into their own or anyone else's drive.

Sharing is limited to 200 people and groups per item. What others share
with you is listed under **Shared with me** (at most 500 items), newest
first. Taking someone off removes their access right away. Through the API
you can also give up an item shared with you directly (not one you reach
through a group). Shares with people and groups are in the audit log as
`drive.share` and `drive.unshare`.

## Sharing by link

**Share** makes a link that opens a file, or a folder and everything in it,
without signing in. A link can have a password and an expiry date; after it
expires, or once it is turned off, it answers 404 (not found). The link is
shown once, when it is made: only a hash of it is stored. Ten wrong
passwords from one address lock that link for 15 minutes for that address.

Files open as downloads. Only PNG, JPEG, GIF and WebP images, PDF, plain
text, MP4 and MP3 can be shown in the browser, and nothing a file contains runs on your server's
origin.

Admins can turn links off for the whole workspace under **Admin →
Security policies** ([security policies](security-policies.md)). New links are then
refused, and existing links answer 404 until links are allowed again.

## Trash

Deleting moves an item, with everything in it, to the trash. Items there
can be restored for 30 days and are then deleted for good, with their
stored content. An item whose folder is gone comes back at the top of the
drive. Links to an item in the trash stop working until it is restored.

## For operators

- Files are stored in the same blob storage as mail, as one object per part
  under `drive/<workspace>/<upload>/`. Downloads read the parts in order and
  support range requests, so videos can be played and long downloads
  resumed.
- A reverse proxy must accept request bodies of at least 8 MB on
  `/api/v1/drive/uploads/` (`client_max_body_size 9m;` in nginx).
- An hourly job purges old trash and abandoned uploads.
- The REST endpoints are listed in `/api/v1/openapi.json` under `/drive/`
  and `/shares/`.
