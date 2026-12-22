Changes on dev that are not released yet. Add a line with each change,
starting with the platforms it concerns when it is not the server's:
"- [mac, ios] Faster search." At a server release the untagged lines become
docs/releases/vX.Y.Z.md and VERSION names X.Y.Z; `scripts/release.py new
mac|ios|android X.Y.Z` moves an app's lines into its notes. See
docs/releases/README.md.

**Changes**

- [ios] A reply quotes the message replied to under an "On …, … wrote:" line, goes to its Reply-To address when it has one, and there is a Reply all button.
- [ios] Replies carry References as well as In-Reply-To, so they join the conversation in the recipient's mail app too.
- [ios] Mail older than the 30 days kept offline shows its body when opened, and can be quoted in a reply.
- [ios] Settings → Storage shows how much mail is stored on the device and can clear it; recent mail then downloads again, and messages waiting to be sent are kept.
- [ios] The message screen is restyled: the subject on a tinted background with a blue folder chip, the message on a rounded card, Reply and ⋯ beside the sender, Archive with Trash, Mark as unread and Labels at the top, and Reply / Reply all / Forward as floating buttons (Liquid Glass on iOS 26).
- [ios] Replies from the apps join the conversation of the message they answer.
- [ios, android] The account switcher shows how much unread mail each other signed-in account has in its inbox, so there is no need to switch to see.
- [ios, android] Swiping a message left archives it by default (it used to move it to Trash), and swiping right marks it read or unread. Settings › Swipe actions sets what each direction does: archive, trash, read or unread, star, or nothing.
- [ios, mac, android] Messages can carry attachments: the paperclip in compose adds photos, videos or any file, up to 18 MB in all; on the Mac files can also be dropped on the window (⇧⌘A opens the picker). A forward takes the original message's attachments along. Files wait in the outbox with their message when offline.
- [ios] Replies and forwards keep the original's formatting and images: it shows below your text as it came, and is sent as HTML with a plain-text copy. ⋯ beside it turns it into editable text or removes it.
- [ios] Photos picked in compose show in the text where the cursor is; tap one to send it as an attachment instead or remove it. Attachments are listed at the end of the message.
- [ios] Drafts: a message being written is kept on the device a moment after you stop typing and when compose closes, offline too, and saved to Drafts on the server, so it can be finished on the web. Drafts show "Draft" in red; tapping one goes on writing.
- [ios] Archive, trash and send can be undone from the bar that appears at the bottom; sent mail is held for 10 seconds.
- [ios] Compose has Bcc, Schedule Send and Discard Draft.
- [ios] Conversations: a list shows one row per conversation with who wrote in it, how many messages it has and the files that came with it. Opening one shows all of it, replies in Sent included, with read messages folded.
- [ios] Attachments of received mail open in the app, and can be saved or shared from there.
- [ios] Search asks the server, so it finds all mail and its text, not only what the list had loaded. Offline it searches the mail on the device.
- [ios] Tap a sender's picture to select messages, then archive, delete, snooze or mark them together.
- [ios] Snooze, "Mark as junk" and Unsubscribe are in a message's ⋯ menu, and meeting invitations can be answered in the message.
- [ios] Compose completes recipients from your contacts and mail, and adds your signature. Settings › Signature changes it, on the web too.
- Mobile API: device keys may also complete recipients (`/contacts/suggest`), list and leave subscriptions (`/mailboxes/{id}/subscriptions`) and answer invitations (`/messages/{id}/invitation`).
- [mac] The Mac app has the same: conversations in the list with file chips, drafts, undo, server search, attachments that open in place, Snooze, Unsubscribe, meeting answers, recipients that complete, Bcc, Schedule Send and signatures. ⌘-click picks several messages. Replies and forwards keep the original's formatting.
- [android] Messages show with their formatting and images; remote images load only when asked for. Replies and forwards keep the original, and "Reply all" is there.
- [android] The app has what the iPhone app has: conversations in the list with file chips, drafts that save themselves and sync, undo, server search, attachments that open or save, Snooze, "Mark as junk", Unsubscribe, meeting answers, recipients that complete, Bcc, Schedule Send and signatures. Hold a conversation to select several.
- [ios] [mac] [android] Tapping a notification opens the message at once and downloads only that message, instead of waiting for the whole mailbox to sync. When it cannot be loaded, the app says so and offers to try again.
- [ios] [android] Messages can be moved to any folder, from the message's menu or for several at once from the selection bar, with Undo.
- [mac] Labels can be added, removed and created, from the message toolbar and the list's menu.
- [mac] [android] Images can be put in the text of a message, as on iPhone: with the image button or by pasting on the Mac, and with the photo picker on Android. An image can be turned into an attachment or removed.
- [android] All inboxes: with several accounts, every inbox in one list, with search, swipes and selection.
- [android] Settings shows how much mail is stored on the device and can clear it. Drafts and messages waiting to be sent are kept.
- The web client writes formatted mail, with a bar laid out like Gmail's: font, size, bold, italic, underline, strikethrough, text and background color, alignment, numbered and bulleted lists, indentation, quotes, links, and clearing it all. Drafts keep the formatting.
- The web client puts images in the text of a message: from the image button, pasted or dropped.
- Replies and forwards from the web client keep the original's formatting and images, folded under "…". It can be shown, edited as text or left out, and a forward says who wrote the message, when and to whom.
- Signatures can be formatted in the web client's Settings.
- [ios] Messages can be formatted while they are written, with a bar above the keyboard: font, size, bold, italic, underline, strikethrough, colors, alignment, lists, indentation, quotes and links. Drafts written on the web keep their formatting and images here, and the other way round.
- [mac] The same formatting bar in the compose window, with the usual shortcuts (⌘B, ⌘I, ⌘U, ⌘K for a link).
- [ios] [mac] A signature formatted on the web goes into new messages with its formatting.
- [android] Messages can be formatted while they are written, with the same bar above the keyboard as on the iPhone. Drafts written on the web keep their formatting, images and quoted message, and formatted signatures go into new messages.
- [ios] [mac] [android] Templates: "Insert a template" in compose puts a saved message in the text, and Settings › Templates adds, changes and deletes them. They are the same ones as on the web, the workspace's included.
- [ios] [mac] [android] "Block sender" in a message's menu files the sender's mail in Junk from then on, with this message, and can be undone. Settings › Blocked senders lists who is blocked, and blocks addresses or whole domains.
- [ios] [mac] [android] Settings › Auto-reply answers mail while you are away, from a first to an optional last day.
- Mobile API: device keys may also keep templates (`/templates`) and blocked senders (`/mailboxes/{id}/blocked`).
- Auto-replies are sent through the end of the last day, in your time zone. The web client used to stop them as that day began in UTC. An auto-reply saved earlier keeps its old end, so check the last day in Settings and save again.
- [ios] [mac] [android] Calendar, in the menu (on the Mac a window of its own, ⇧⌘K): your calendars and those shared with you as a month, a week, a day or an agenda, also offline. Add, change and delete events, one occurrence or the whole series, invite people, see who is free, find a time and book a room.
- [ios] [mac] [android] Event reminders: a notification before the events in your own calendars, at the time set in each event, also offline. Tapping it opens the event. Can be turned off in Settings.
- Mobile API: device keys may also read calendars, change events (`/calendars/{id}/events`), look up free/busy times and list meeting rooms.
