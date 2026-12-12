Changes on dev that are not released yet. Add a line with each change; at
release time this becomes docs/releases/vX.Y.Z.md and VERSION names X.Y.Z.

**Changes**

- Hosted sign-up: "Open your mail" on the last page signs the new owner in
  (a one-time link, valid for an hour) instead of opening the sign-in page.
- Signing in again with an account already on the browser no longer lists
  it twice in the account chooser.
- Outgoing webhooks: admins subscribe https endpoints to message, mailbox,
  member and domain events (Admin → Webhooks), with HMAC-SHA256 signatures,
  secret rotation, test events, about a day of retries, automatic turning
  off with an email to admins, and a delivery log with redelivery. See
  docs/webhooks.md.
