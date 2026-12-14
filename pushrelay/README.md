# Push relay

The relay holds the Apple (APNs) and Google (FCM) credentials of the
official Mailsail apps, so that every Mailsail server, self-hosted ones
included, can notify those apps without any Apple or Google keys of its
own. It is a separate, stateless service: `pushrelay/cmd/pushrelay`.

Self-hosters do not need to run it: servers use the official relay at
`https://push.mailsail.app` by default (`push.relays` in the server's
configuration). Run your own only for apps you build and sign yourself.

## What each party sees

1. The app gets a device token from Apple or Google and registers it here
   (`POST /v1/register`). The relay answers with a **handle**: the token,
   sealed with the relay's own key (AES-256-GCM). Nobody else can read it.
2. The app makes an X25519 key pair on the device and gives its server the
   handle and the public key (`PUT /api/mobile/v1/push`).
3. When mail arrives, the server seals a short preview (sender, subject,
   first line) to the device's public key with HPKE (RFC 9180) and posts
   only the ciphertext and the handle here (`POST /v1/push`).
4. The relay opens the handle and passes the ciphertext to Apple or Google,
   which deliver it to the device; the app decrypts it there (on iOS in a
   Notification Service Extension).

So the relay, Apple and Google never see a preview, and servers never see
a device token.

## API

| Request | Body | Answers |
| --- | --- | --- |
| `POST /v1/register` | `{"app": "ios" \| "macos" \| "android", "token": "…", "environment": "production" \| "sandbox"}` | `200 {"handle": "v1.…", "platform": "apns" \| "fcm"}`; 400 for a bad app or token; 429 after 30 registrations per IP per minute |
| `POST /v1/push` | `{"handle": "v1.…", "payload": "<base64>", "collapse_id": "…", "ttl": 86400}` | 202 sent; 410 the handle or device is gone (forget it); 400 bad payload (over 3,000 characters or not base64); 429 over 60 pushes per device per minute; 502 Apple or Google refused, try later |
| `GET /healthz`, `GET /metrics` | | Health and Prometheus metrics (`mailsail_pushrelay_pushes_total`) |

APNs pushes are `alert` pushes with `mutable-content: 1`, the stand-in text
"New mail", and the ciphertext in `m`. FCM pushes are high-priority data
messages with the ciphertext in `m`.

## Running it

Each Mailsail release publishes the image `ghcr.io/mailsail-app/pushrelay`
(same version tags as the server). To build it yourself:

```sh
docker build -f pushrelay/Dockerfile -t mailsail-pushrelay .
docker run -p 8090:8090 \
  -e PUSHRELAY_HANDLE_KEY="$(openssl rand -base64 32)" \
  -e PUSHRELAY_APNS_TEAM_ID=ABCDE12345 -e PUSHRELAY_APNS_KEY_ID=KEY1234567 \
  -e PUSHRELAY_APNS_KEY_FILE=/keys/AuthKey.p8 \
  -e PUSHRELAY_FCM_SERVICE_ACCOUNT_FILE=/keys/firebase.json \
  -v /path/to/keys:/keys:ro mailsail-pushrelay
```

| Variable | Meaning |
| --- | --- |
| `PUSHRELAY_ADDR` | Listen address, default `:8090`. Put TLS in front of it. |
| `PUSHRELAY_HANDLE_KEY` | 32 random bytes, base64. Keep it: a new key invalidates every handle, and apps register again on their next start. |
| `PUSHRELAY_APNS_TEAM_ID`, `PUSHRELAY_APNS_KEY_ID`, `PUSHRELAY_APNS_KEY_FILE` | An APNs authentication key (`.p8`) from the Apple Developer account that signs the apps. Instead of the file, `PUSHRELAY_APNS_KEY` may hold its contents, or base64 of them (`base64 -i AuthKey.p8`), for platforms that only set variables. |
| `PUSHRELAY_APNS_TOPICS` | `app=bundle.id` pairs, default `ios=app.mailsail.ios,macos=app.mailsail.mac`. |
| `PUSHRELAY_FCM_SERVICE_ACCOUNT_FILE` | A Firebase service account key (JSON) with the Firebase Cloud Messaging role. Or `PUSHRELAY_FCM_SERVICE_ACCOUNT`: the JSON itself, or base64 of it. |
| `PUSHRELAY_BEHIND_PROXY` | `true` to take the client IP from the last `X-Forwarded-For` entry. |

Configure APNs, FCM or both. The relay keeps no state, so it scales by
running more copies (the rate limits are per copy).
