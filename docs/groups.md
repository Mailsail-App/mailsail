# Groups and delegation

## Groups

A group is a named set of people in the workspace. Admins make groups under
**Admin → Groups**. Each member is either a *member* or a *manager*: a
manager can add and remove people without being an admin, and anyone can
leave a group. A group holds up to 2,000 people.

Groups are used in two places:

- **Drive.** Share a file or folder with a group, and everyone in it gets
  access. People who join later get it too, and people who leave lose it.
- **Mail.** A group with an address, such as `sales@example.com`, is a
  mailing list. Mail to the address is filed in each member's personal
  inbox. The address must be on a verified domain and must not already be
  a mailbox or alias.

**Who can post** decides who may send to the address:

| Setting | Accepted from |
| --- | --- |
| Anyone | Any sender |
| The workspace | Addresses on the workspace's domains |
| Members | The group's members |

For *The workspace* and *Members*, the sender's address must also be
proven by SPF, DKIM or DMARC, so a forged From line is refused. Refused
mail is dropped and logged in the audit log (`group.post_refused`), so an
admin can see why a message did not arrive.

With **Members can send as the group** turned on, members can choose the
group's address as From when they write. Replies then come back to the
whole group.

Groups can also be managed from an identity provider through SCIM
(see [Single sign-on](sso.md)).

## Delegation

Under **Settings → Delegation**, you can let a colleague use your personal
mailbox:

- **Read:** they see your mail but cannot change or send it.
- **Read and send:** they can also file and delete messages, and send as
  you. Mail they send carries a `Sender:` header naming them, so
  recipients can see who actually wrote it.

The mailbox appears in the delegate's mailbox list. Either of you can end
the access at any time: the owner takes it away, or the delegate gives it
up. Every grant and removal is recorded in the audit log.

Admins can turn delegation off for the whole workspace under
**Admin → Security**. No one can then add a delegate; people who
already have access keep it until the owner removes them. Shared mailboxes are a separate feature: they belong to
the workspace, not to one person.
