Changes on dev that are not released yet. Add a line with each change,
starting with the platforms it concerns when it is not the server's:
"- [mac, ios] Faster search." At a server release the untagged lines become
docs/releases/vX.Y.Z.md and VERSION names X.Y.Z; `scripts/release.py new
mac|ios|android X.Y.Z` moves an app's lines into its notes. See
docs/releases/README.md.

**Changes**

- [ios] A reply quotes the message replied to under an "On …, … wrote:" line, goes to its Reply-To address when it has one, and there is a Reply all button.
- [ios, mac] Replies join the conversation in the recipient's mail app: they carry In-Reply-To and References.
- [ios, mac] Mail older than the 30 days kept offline shows its body when opened, and can be quoted in a reply.
- [ios] Settings → Storage shows how much mail is stored on the device and can clear it; recent mail then downloads again, and messages waiting to be sent are kept.
- [mac] Reply All and Forward: in the message's toolbar, under the message, in the list's context menu and in Message menu (⇧⌘R, ⇧⌘F). Replies go to the Reply-To address when there is one.
- [mac] Settings shows how much mail is stored on the Mac and can clear it; recent mail then downloads again, and messages waiting to be sent are kept.
- Free/busy: the event dialog shows when guests and rooms are busy on the event's day, and Find a time moves the event to the next time that suits everyone. Only times are shown, never what the events are.
- Meeting rooms: admins add rooms under Admin → Rooms. Inviting a room's address books it; it accepts when free and declines when taken, and nothing is emailed to it.
