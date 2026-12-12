Changes on dev that are not released yet. Add a line with each change; at
release time this becomes docs/releases/vX.Y.Z.md and VERSION names X.Y.Z.

**Changes**

- Hosted sign-up: "Open your mail" on the last page signs the new owner in
  (a one-time link, valid for an hour) instead of opening the sign-in page.
- Signing in again with an account already on the browser no longer lists
  it twice in the account chooser.
- Send later: schedule a message from the composer for tomorrow morning,
  Monday or any date and time in your time zone. It waits in the new
  Scheduled folder, where you can edit it or cancel it back to Drafts, and
  moves to Sent when it goes out. Over JMAP this is `HOLDUNTIL`, now up to
  a year ahead.
- Snooze: snooze a conversation until later today, tomorrow, the weekend,
  next week or a time you pick. It waits in the new Snoozed folder and
  comes back to the top of the Inbox, unread, when the time comes. Apps can
  use it over JMAP (`snoozedUntil` and the `$snoozed` keyword).
- Templates: save messages you send often under Settings → Templates and
  insert them from the composer. Admins can add workspace templates that
  everyone can use.
