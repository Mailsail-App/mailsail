# Groups and delegation

## Groups

A group is a named set of people in the workspace. Admins make groups and
manage their members under **Admin → Groups**. Each member is either a
*member* or a *manager*. Through the API (`/api/v1`), a manager can add and
remove people and make others managers without being an admin, and a member
can leave; the web client has no screen for this yet, so in the browser
only admins change membership. A group holds up to 2,000 people.

Groups are used in two places:

- **Drive.** Share a file or folder with a group, and everyone in it gets
  access. People who join later get it too, and people who leave lose it.
- **Mail.** A group with an address, such as `sales@example.com`, is a
  mailing list. Mail to the address is filed in each member's personal
  inbox. The address must be on a domain added to the workspace (receiving
  needs its MX records, so in practice a verified one) and must not already
  be a mailbox, alias or another group. Members who are suspended, or who
  have no personal mailbox, get nothing.

**Who can post** decides who may send to the address. New groups start at
*The workspace*.

| Setting | Accepted from |
| --- | --- |
| Anyone | Any sender |
| The workspace | Addresses on the workspace's domains |
| Members | The group's members, and any mailbox address a member can open (shared mailboxes and mailboxes delegated to them) |

For *The workspace* and *Members*, the sender's address must also be
proven by SPF, DKIM or DMARC, so a forged From line is refused. Refused
mail is dropped and logged in the audit log (`group.post_refused`), so an
admin can see why a message did not arrive.

With **Members can send as the group** turned on, members can choose the
group's address as From when they write. Replies then come back to the
whole group.

Groups can also be managed from an identity provider through SCIM
(see [Single sign-on](sso.md)). Groups made that way have no address until
an admin gives them one.

Deleting a group also ends every Drive share made with it.

## Delegation

You can let a colleague, such as an assistant, read your personal mailbox
or send from it. Only personal mailboxes can be delegated; shared
mailboxes are a separate feature that belongs to the workspace.

**To add a delegate**

1. In the web client, open the Settings page at
   `https://<your Mailsail address>/settings` and find **Mailbox
   delegation**. (It is not in the Settings dialog behind the gear button
   yet.)
2. If you own more than one personal mailbox, pick the mailbox.
3. Pick the person (active members of the workspace, not yourself), choose
   the access and select **Add**.

| Access | What the delegate can do |
| --- | --- |
| **Can read** | See your mail, read only, in every app: reading it does not even mark it as read |
| **Can read and send** | Also file and delete messages, and send from your address. Mail they send carries a `Sender:` header naming them, so recipients can see who actually wrote it |

To change someone's access, add them again with the other choice. To end
it, select the **×** next to their name.

**For the delegate**, your mailbox appears as a separate account in their
mailbox list in the web client, and under `Shared Mailboxes/<your
address>/` in IMAP mail apps. A
delegate can give up access through the API
(`DELETE /api/v1/mail/mailboxes/{id}/delegates/{their user id}`); the web
client has no button for that yet, so usually the owner removes them.

Every grant and removal is in the audit log (`mailbox.delegate` and
`mailbox.undelegate`).

Admins can turn delegation off for the whole workspace under
**Admin → Security policies**. No one can then add a delegate or change an
existing delegate's access; people who already have access keep it until
the owner removes them.
