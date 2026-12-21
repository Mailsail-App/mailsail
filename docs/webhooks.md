# Webhooks

Workspace owners and admins can have Mailsail tell their own systems when
something happens: a message arrives, a member is added, a domain is
verified. Set them up under **Admin → Webhooks**, or with the API
(`/api/v1/admin/webhooks`, see `/api/v1/openapi.json`).

An endpoint is an `https://` address on the public internet and a list of
events. Each event becomes one `POST` with a JSON body, signed with the
endpoint's own secret.

## Events

| Event              | When                                                             |
| ------------------ | ---------------------------------------------------------------- |
| `message.received` | A message was filed in a mailbox (once per mailbox it went to). |
| `message.sent`     | The relay accepted a message for sending.                        |
| `message.bounced`  | A recipient did not get a sent message (once per recipient).    |
| `mailbox.created`  | A mailbox was created.                                           |
| `mailbox.deleted`  | A mailbox was deleted.                                           |
| `user.created`     | A member was added.                                              |
| `user.deleted`     | A member was deleted, or deleted their own account.             |
| `domain.verified`  | A domain passed its DNS checks for the first time.               |
| `webhook.test`     | Only when an admin presses **Send test**.                        |

An endpoint can be limited to some mailboxes: it then hears the message
events of those mailboxes only. `mailbox.created` and `mailbox.deleted`
count as events of the mailbox they name, so such an endpoint never hears
of a new mailbox and hears of a deletion only for its own mailboxes. The
other events are not about a mailbox and always come.

## The request

```http
POST /your/path HTTP/1.1
Content-Type: application/json
User-Agent: Mailsail-Webhooks/0.1.0
Mailsail-Event: message.received
Mailsail-Event-Id: 01938a5e-2f4c-7d1e-9a43-6c1b2e7f0a11
Mailsail-Delivery-Id: 01938a5e-2f51-7a0c-8e6d-0b9f3c2d4e55
Mailsail-Timestamp: 1765526400
Mailsail-Signature: v1=5d0c4e…

{"id":"01938a5e-2f4c-7d1e-9a43-6c1b2e7f0a11","type":"message.received","created_at":"2026-12-12T08:00:00Z","workspace_id":"…","data":{…}}
```

- `id` (and `Mailsail-Event-Id`) is the event's id. It stays the same when
  a request is retried or redelivered, so use it to ignore repeats:
  delivery is at least once.
- `Mailsail-Delivery-Id` changes with each redelivery.
- Answer with any `2xx` status within 10 seconds. Anything else, a timeout
  or a refused connection counts as a failure. Redirects are not followed:
  give the final address.

### Data

Payloads carry ids and metadata, never message content.

`message.received`:

```json
{
  "mailbox_id": "…", "message_id": "…", "message_id_header": "abc@sender.example",
  "from": "ada@sender.example", "to": ["team@example.com"], "subject": "Quarterly numbers",
  "size": 18234, "has_attachments": false, "folder": "inbox", "junk": false,
  "received_at": "2026-12-12T08:00:00Z"
}
```

`folder` is `inbox` or `junk`, or empty when a mailbox rule filed the
message into one of the user's own folders. With **Include the message
body** turned on (off by default, and only for this event), `data` also
has `text` and `html`, each cut at 256 KB. Turn it on only for a system you
trust with a copy of the mail.

`message.sent`:

```json
{
  "mailbox_id": "…", "message_id": "…", "outbound_id": "…", "message_id_header": "…",
  "from": "team@example.com", "recipients": ["partner@example.org"], "sent_at": "…"
}
```

`message_id` is the copy in Sent (null if it was deleted); `outbound_id`
names the sending job, as in `GET /api/v1/mail/messages/{id}/delivery`.

`message.bounced`:

```json
{
  "mailbox_id": "…", "message_id": "…", "outbound_id": "…", "message_id_header": "…",
  "recipient": "partner@example.org", "bounce_type": "hard", "detail": "550 5.1.1 no such user",
  "occurred_at": "…"
}
```

`bounce_type` is `hard` or `soft` (reported by the relay), or `failed`
(Mailsail gave up after 72 hours of temporary failures, or the relay
refused the message outright).

`mailbox.created` and `mailbox.deleted`: `mailbox_id`, `address`, `type`
(`personal` or `shared`), `domain_id`.

`user.created` and `user.deleted`: `user_id`, `email`, `role`.

`domain.verified`: `domain_id`, `name`, `verified_at`.

`webhook.test`: `endpoint_id`, `requested_by` (the admin's user id).

## Checking the signature

The secret is shown once, when the endpoint is created (or its secret is
rotated). It starts with `mswh_`. To check a request:

1. Read `Mailsail-Timestamp` (Unix seconds). Refuse the request if it is
   more than 5 minutes from your clock: that stops an old request from
   being replayed.
2. Compute HMAC-SHA256, keyed with the whole secret string, over the
   timestamp, a `.` and the raw request body, exactly as received (before
   any JSON parsing). Hex-encode it and put `v1=` in front.
3. `Mailsail-Signature` holds one or more such values, separated by `, `.
   Accept the request if yours equals one of them; compare in constant
   time.

Python:

```python
import hashlib, hmac, time

def verify(secret: str, headers, body: bytes) -> bool:
    ts = headers["Mailsail-Timestamp"]
    if abs(time.time() - int(ts)) > 300:
        return False
    mac = hmac.new(secret.encode(), ts.encode() + b"." + body, hashlib.sha256).hexdigest()
    want = "v1=" + mac
    return any(hmac.compare_digest(want, s.strip()) for s in headers["Mailsail-Signature"].split(","))
```

Node.js:

```js
import { createHmac, timingSafeEqual } from "node:crypto";

export function verify(secret, headers, rawBody) {
  const ts = headers["mailsail-timestamp"];
  if (Math.abs(Date.now() / 1000 - Number(ts)) > 300) return false;
  const want = Buffer.from("v1=" + createHmac("sha256", secret).update(`${ts}.`).update(rawBody).digest("hex"));
  return headers["mailsail-signature"].split(",").some((s) => {
    const got = Buffer.from(s.trim());
    return got.length === want.length && timingSafeEqual(got, want);
  });
}
```

Go: `webhook.Verify(secret, signatureHeader, timestampHeader, body, 5*time.Minute, time.Now())`
in `internal/webhook`.

### Rotating the secret

**Rotate secret** shows a new secret. For the next 24 hours requests are
signed with both the new and the old one (two `v1=` values), so you can
update the receiver without refusing anything in between.

## Retries and turning off

A failed request is retried after 30 seconds, 2 minutes, 10 minutes,
30 minutes, 1, 2, 4, 8 and 8 hours: ten attempts over about a day. Events
are sent independently, so they can arrive out of order; use `created_at`
when order matters.

When an event's last attempt fails and the endpoint has accepted nothing
since that event happened (it has been failing for about a day), Mailsail
turns the endpoint off, records `webhook.disabled` in the audit log and
emails the workspace's owners and admins (at their confirmed recovery
address, if they have one). Events that happen while an endpoint is off
are not kept for it. Fix the endpoint, use **Send test**, then **Turn on**;
**Redeliver** in the delivery log sends a past event again.

## Delivery log

**Recent deliveries** lists the last 50 requests to an endpoint: the event,
its data, the HTTP status and the first 1 KB of the answer (or the error),
the number of attempts and the next one. Deliveries are kept for 30 days.

## Limits and safety

- Up to 20 endpoints per workspace.
- Endpoints must use `https://`. Addresses on private, loopback,
  link-local and other non-public networks are refused, both when the
  endpoint is saved and each time a request connects (after DNS lookup), so
  a name that later resolves to an internal address is refused too. Proxy
  settings in the server's environment are not used.
- Secrets are stored encrypted with the server's master key.
