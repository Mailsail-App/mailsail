Changes on dev that are not released yet. Add a line with each change,
starting with the platforms it concerns when it is not the server's:
"- [mac, ios] Faster search." At a server release the untagged lines become
docs/releases/vX.Y.Z.md and VERSION names X.Y.Z; `scripts/release.py new
mac|ios|android X.Y.Z` moves an app's lines into its notes. See
docs/releases/README.md.

**Changes**

- [ios] A reply quotes the message replied to under an "On …, … wrote:" line, goes to its Reply-To address when it has one, and there is a Reply all button.
- [ios, mac] Replies carry References as well as In-Reply-To, so they join the conversation in the recipient's mail app too.
- [ios, mac] Mail older than the 30 days kept offline shows its body when opened, and can be quoted in a reply.
- [ios] Settings → Storage shows how much mail is stored on the device and can clear it; recent mail then downloads again, and messages waiting to be sent are kept.
- [mac] Reply All and Forward: in the message's toolbar, under the message, in the list's context menu and in Message menu (⇧⌘R, ⇧⌘F). Replies go to the Reply-To address when there is one.
- [mac] Settings shows how much mail is stored on the Mac and can clear it; recent mail then downloads again, and messages waiting to be sent are kept.
- Free/busy: the event dialog shows when guests and rooms are busy on the event's day, and Find a time moves the event to the next time that suits everyone. Only times are shown, never what the events are.
- Meeting rooms: admins add rooms under Admin → Rooms. Inviting a room's address books it; it accepts when free and declines when taken, and nothing is emailed to it.
- [ios] The message screen is restyled: the subject on a tinted background with a blue folder chip, the message on a rounded card, Reply and ⋯ beside the sender, Archive with Trash, Mark as unread and Labels at the top, and Reply / Reply all / Forward as floating buttons (Liquid Glass on iOS 26).
- [mac] The reader shows the conversation on a rounded card over a tinted background, with filled Reply, Reply All and Forward buttons.
- The web client's reader is restyled to match the apps: the subject on a tinted background with a blue folder chip and a star, the actions in one rounded bar, the conversation on a rounded card, and Reply, Reply all and Forward as filled buttons that stay at the bottom while you scroll.
- [ios] Replies from the apps join the conversation of the message they answer.
- [ios, mac, android] The account switcher shows how much unread mail each other signed-in account has in its inbox, so there is no need to switch to see.
- [ios, android] Swiping a message left archives it by default (it used to move it to Trash), and swiping right marks it read or unread. Settings › Swipe actions sets what each direction does: archive, trash, read or unread, star, or nothing.
