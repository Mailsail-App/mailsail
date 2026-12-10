import { expect, test } from "@playwright/test";
import JamClient from "jmap-jam";

import { password } from "./helpers";

// M4 acceptance 2: a third-party JMAP client library (jmap-jam) works
// against the server, authenticated with an API key as Bearer token.

async function apiKey(request: import("@playwright/test").APIRequestContext, scope: string) {
  const login = await request.post("/api/v1/auth/login", { data: { email: "ana@northquay.co", password } });
  expect(login.ok()).toBeTruthy();
  const res = await request.post("/api/v1/account/api-keys", { data: { name: `jmap-jam ${scope}`, scope } });
  expect(res.ok()).toBeTruthy();
  return ((await res.json()) as { secret: string }).secret;
}

test("jmap-jam reads, writes and syncs mail", async ({ request, baseURL }) => {
  const jam = new JamClient({ bearerToken: await apiKey(request, "mail"), sessionUrl: `${baseURL}/.well-known/jmap` });
  const session = await jam.session;
  expect(session.username).toBe("ana@northquay.co");
  expect(session.capabilities).toHaveProperty(["urn:ietf:params:jmap:mail"]);
  const accountId = await jam.getPrimaryAccount();
  expect(session.accounts[accountId]?.name).toBe("ana@northquay.co");

  const [boxes] = await jam.api.Mailbox.get({ accountId });
  expect(boxes.list.map((m) => m.role).filter(Boolean)).toEqual(expect.arrayContaining(["inbox", "drafts", "sent", "archive", "junk", "trash"]));
  const [{ state: emailState }] = await jam.api.Email.get({ accountId, ids: [] });

  // A folder, and a message imported into it from an uploaded blob.
  const [made] = await jam.api.Mailbox.set({ accountId, create: { f: { name: `Interop ${Date.now()}` } } });
  const folder = made.created!.f!.id;
  const raw = "From: Jam <jam@example.org>\r\nTo: ana@northquay.co\r\nSubject: Hello from jmap-jam\r\nMessage-ID: <jam-1@example.org>\r\nDate: Thu, 10 Dec 2026 09:00:00 +0000\r\n\r\nImported by a third-party client.\r\n";
  const blob = await jam.uploadBlob(accountId, new Blob([raw], { type: "message/rfc822" }));
  expect(blob.size).toBe(raw.length);
  const [imported] = await jam.api.Email.import({ accountId, emails: { m: { blobId: blob.blobId, mailboxIds: { [folder]: true }, keywords: { $seen: true } } } });
  const emailId = imported.created!.m!.id;

  // Query and get in one request, with a result reference.
  const [{ q, g }] = await jam.requestMany((b) => {
    const q = b.Email.query({ accountId, filter: { inMailbox: folder } });
    const g = b.Email.get({ accountId, ids: q.$ref("/ids"), properties: ["subject", "from", "keywords", "bodyValues", "textBody"], fetchTextBodyValues: true });
    return { q, g };
  });
  expect(q.ids).toEqual([emailId]);
  const email = g.list[0]!;
  expect(email.subject).toBe("Hello from jmap-jam");
  expect(email.from?.[0]?.email).toBe("jam@example.org");
  expect(Object.values(email.bodyValues ?? {})[0]?.value).toContain("Imported by a third-party client.");

  // The change shows up as a delta.
  const [changes] = await jam.api.Email.changes({ accountId, sinceState: emailState });
  expect(changes.created).toContain(emailId);

  // Updates and search.
  await jam.api.Email.set({ accountId, update: { [emailId]: { "keywords/$flagged": true } } });
  const [found] = await jam.api.Email.query({ accountId, filter: { text: "third-party", hasKeyword: "$flagged" } });
  expect(found.ids).toContain(emailId);

  // The raw message downloads unchanged.
  const download = await jam.downloadBlob({ accountId, blobId: blob.blobId, mimeType: "message/rfc822", fileName: "message.eml" });
  expect(await download.text()).toBe(raw);

  // Clean up.
  const [gone] = await jam.api.Email.set({ accountId, destroy: [emailId] });
  expect(gone.destroyed).toEqual([emailId]);
  const [removed] = await jam.api.Mailbox.set({ accountId, destroy: [folder] });
  expect(removed.destroyed).toEqual([folder]);
});

test("a read-only API key cannot change mail", async ({ request, baseURL }) => {
  const jam = new JamClient({ bearerToken: await apiKey(request, "mail:read"), sessionUrl: `${baseURL}/.well-known/jmap` });
  const accountId = await jam.getPrimaryAccount();
  expect((await jam.session).accounts[accountId]?.isReadOnly).toBe(true);
  const [boxes] = await jam.api.Mailbox.get({ accountId });
  expect(boxes.list.length).toBeGreaterThan(0);
  // jmap-jam rejects with the method error.
  await expect(jam.api.Mailbox.set({ accountId, create: { f: { name: "Nope" } } })).rejects.toMatchObject({ type: "accountReadOnly" });
});
