Changes on dev that are not released yet. Add a line with each change; at
release time this becomes docs/releases/vX.Y.Z.md and VERSION names X.Y.Z.

**Changes**


- Labels: a mailbox's conversations can carry any number of coloured
  labels without leaving their folder. Make, rename, recolour and delete
  them from the web sidebar; label a conversation from the reader or the
  right-click menu; each label has its own view and unread count, and
  rules can add one. A reply joins its conversation's labels. Labels are
  JMAP keywords named after the label, so IMAP and JMAP clients see them,
  and labels from a Gmail Takeout or IMAP import show up by themselves.
  Renaming or deleting a label changes the mailbox's messages and rules
  with it. API: `/mail/mailboxes/{id}/labels`. Migration `00030` adds the
  `mail_labels` table and an index on message keywords.
