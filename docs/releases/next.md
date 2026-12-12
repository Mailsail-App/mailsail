Changes on dev that are not released yet. Add a line with each change; at
release time this becomes docs/releases/vX.Y.Z.md and VERSION names X.Y.Z.

**Changes**

- Hosted sign-up: "Open your mail" on the last page signs the new owner in
  (a one-time link, valid for an hour) instead of opening the sign-in page.
- Signing in again with an account already on the browser no longer lists
  it twice in the account chooser.
- Booking pages: share a link such as `/book/harriet/intro` and people
  outside the workspace pick a free time from your weekly hours and calendar,
  without signing in. Each meeting type has its own length, calendar, time
  zone, buffers, notice, booking window, daily limit and questions
  (Settings → Booking page). A booking puts the event on your calendar,
  invites the visitor with a link to cancel or reschedule, and emails you a
  notice. Rate limits, a timing check and a hidden field keep bots out; see
  docs/calendars.md.
