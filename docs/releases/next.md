Changes on dev that are not released yet. Add a line with each change; at
release time this becomes docs/releases/vX.Y.Z.md and VERSION names X.Y.Z.

**Changes**

- Rules can forward a copy of a message to another address, through the workspace's relay, and can reject a message so it is never stored. Forwarding only happens for mail whose sender passed SPF, DKIM or DMARC and that isn't spam, skips loops, is capped per mailbox per day (`MAILSAIL_FORWARD_DAILY_LIMIT`, default 100) and is recorded in the audit log. **Settings → Rules** shows what rules recently forwarded or rejected, and why.
- Newsletters and promotions are recognised by their headers (List-Unsubscribe, List-Id, Precedence: bulk, bulk-mail service markers), labelled `$promotion` and filed in a new Promotions folder; it can be turned off per mailbox. The new **Settings → Subscriptions** lists senders that offer a way to unsubscribe, and unsubscribes in one click (RFC 8058 when the sender supports it and signed it with DKIM, otherwise by mail through the relay, otherwise by opening the sender's page), optionally archiving their mail and blocking them.
