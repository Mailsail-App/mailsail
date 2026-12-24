Changes on dev that are not released yet. Add a line with each change,
starting with the platforms it concerns when it is not the server's:
"- [mac, ios] Faster search." At a server release the untagged lines become
docs/releases/vX.Y.Z.md and VERSION names X.Y.Z; `scripts/release.py new
mac|ios|android X.Y.Z` moves an app's lines into its notes. See
docs/releases/README.md.

**Changes**
- [ios] [mac] [android] New-mail notifications show the sender's picture or brand logo; on iPhone and Android, their initial when there is none. Needs a server with this release.
- Push previews tell the apps where the sender's picture is.
- The preview line of new mail leaves out link targets and picture placeholders such as `<https://…>` and `[cid:…]`.
- [ios] [mac] [android] In the account switcher, accounts with unread mail have a ring around their picture, and the count is plain grey.
- [ios] [mac] [android] Mailboxes scroll back to their very first message: mail older than 30 days is downloaded as you reach the end of the list.
- [ios] [mac] [android] New-mail notifications have buttons to reply, archive and mark as read without opening the app.
- [ios] [mac] [android] "Always from this sender" shows a sender's remote images from then on, except in Junk. Settings › Remote images lists the senders.
- [ios] [android] Share files, photos, links and text from other apps into a new message.
- [ios] [mac] [android] Search filters for sender, attachments, unread, starred and date, and the last searches to run again. The search field takes the web app's operators, such as `from:ana has:attachment after:2026-01-31`.
- [ios] [mac] [android] Trash and Junk can be emptied at once.
- [ios] [mac] [android] Sending a message that speaks of an attachment but has none asks first.
- [ios] [mac] [android] Conversations can be printed, or saved as a PDF.
- [ios] [android] Take a photo or scan a document while writing a message; a scan is attached as one PDF.
- [ios] [mac] [android] Mute a conversation: its new replies arrive without a notification, on every device. Needs a server with this release.
- Messages with the `$muted` keyword mute their conversation: no push is sent for later replies.
- [ios] [mac] [android] Notifications per account: turn them off, or set quiet hours and quiet weekends, for one account on one device. Quiet times need a server with this release.
- [ios] [mac] [android] A message's details say whether it really came from the sender's domain, and a warning shows above mail the domain disowns. Needs a server with this release.
- `Email/get` has an `authentication` property, and push registrations take `quiet` times.
- [ios] Writing from a shared mailbox, the From line shows the mailbox's own address, which the message goes out from.
- [ios] The From search filter asks for a name even when the search field is still empty.
- [ios, mac] Mail from an earlier year shows its year in the list.
- [ios] Picking the mailbox you are in again scrolls back to its top.
- [ios] A muted conversation says so above its messages.
- [ios, mac] Emptying Trash or Junk, and blocking a sender, ask in an alert with a Cancel button; the address no longer breaks at a hyphen.
- [ios] Clearing a search puts the keyboard away, so it no longer covers the Undo bar.
- [ios] Tidier reader: no gap under a message, its folder and labels on one row in one size, grey buttons on the message card.
- [ios, mac] The formatting bar fades at its edge while it has more tools to scroll to.
- [ios, mac] In the calendar's agenda, the month at the top follows the scroll; an event's repeat line looks like the rows around it.
