# Retention and legal holds

Both are under **Admin → Retention & holds**. Only admins can see or change them,
and every change is in the audit log.

## Retention

A retention rule deletes mail once it is older than a number of days
(1 to 36,500), counted from when it was received.

- A rule with no mailbox is the workspace's **default**. It applies to
  every mailbox that has no rule of its own.
- A rule for one mailbox replaces the default for that mailbox.
- With no rule at all, mail is kept until people delete it.

Retention runs every hour for active workspaces, in batches, and deletes mail the same way a
person deleting it for good would: from every folder, with its stored
content. Each run that deletes something is recorded as
`retention.applied`, with the number of messages and no content.

Retention never deletes mail in a mailbox that is under a legal hold.

## Legal holds

A legal hold keeps mail from being lost while it is on, for example
during a lawsuit or an investigation. A hold covers one mailbox, or the
whole workspace when no mailbox is chosen.

While a hold is on:

- Retention skips the mailboxes it covers.
- People can still delete mail as usual, so nothing changes for them.
  The database keeps a copy of each deleted message: its details and its
  stored content. This happens in the database itself (a trigger on
  deletion), so every way of deleting mail is covered: the web client,
  mail apps over IMAP or JMAP, rules, the trash, and retention.
- Deleting the mailbox itself, or its owner, is covered too: the held
  copies stay after the mailbox is gone, and the hold keeps them until it
  is released.

**Export** downloads the mail a hold covers as one `.mbox` file
(mboxrd). It includes both what is in the mailboxes now and what was
deleted while the hold was on, oldest first. Each export is recorded as
`legal_hold.export`.

**Release** ends a hold. The copies of deleted mail that no other hold
still needs are then deleted for good, and the hold stays listed as
released. A released hold cannot be exported or turned back on; make a
new one instead.

Deleting a whole workspace deletes its holds and held mail too.

## Limits

- Holds cover mail. Drive files, calendars and contacts are not held.
- Copies of deleted mail stay in storage until the hold is released, so a
  long hold on a busy mailbox keeps growing.
