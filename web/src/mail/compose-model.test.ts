import { describe, expect, it } from "vitest";

import { emptyDraft, prefixSubject, quote, replyDraft, replyRecipients, signatureHtml, swapSignature } from "./compose-model";
import type { Email, Identity } from "./jmap";

const email = (over: Partial<Email>): Email => ({
  id: "e1",
  threadId: "t1",
  mailboxIds: {},
  keywords: {},
  receivedAt: "2026-12-01T00:00:00Z",
  sentAt: null,
  from: [{ name: "Ana", email: "ana@example.org" }],
  to: [{ name: null, email: "me@northquay.co" }, { name: null, email: "bob@example.org" }],
  cc: [{ name: null, email: "cat@example.org" }],
  bcc: null,
  replyTo: null,
  subject: "Plans",
  preview: "",
  hasAttachment: false,
  size: 1,
  messageId: ["m1@example.org"],
  references: ["m0@example.org"],
  inReplyTo: null,
  ...over,
});

const me: Identity = { id: "i", name: "Me", email: "me@northquay.co", replyTo: null, textSignature: "Me", htmlSignature: "", mayDelete: false };

describe("compose", () => {
  it("prefixes subjects once", () => {
    expect(prefixSubject("Re", "Re: RE: Plans")).toBe("Re: Plans");
    expect(prefixSubject("Re", "回复：计划")).toBe("Re: 计划");
    expect(prefixSubject("Fwd", "Fw: x")).toBe("Fwd: x");
    expect(prefixSubject("Re", null)).toBe("Re: ");
  });

  it("replies to the sender, or everyone but me", () => {
    expect(replyRecipients(email({}), ["me@northquay.co"], false)).toEqual({ to: [{ name: "Ana", email: "ana@example.org" }], cc: [] });
    expect(replyRecipients(email({}), ["ME@northquay.co"], true).cc.map((a) => a.email)).toEqual(["bob@example.org", "cat@example.org"]);
    expect(replyRecipients(email({ replyTo: [{ name: null, email: "desk@example.org" }] }), [], false).to[0]!.email).toBe("desk@example.org");
    // My own sent message: reply to its recipients.
    const sent = email({ from: [{ name: null, email: "me@northquay.co" }], to: [{ name: null, email: "dana@example.org" }] });
    expect(replyRecipients(sent, ["me@northquay.co"], false).to.map((a) => a.email)).toEqual(["dana@example.org"]);
  });

  it("quotes and threads replies", () => {
    expect(quote("a\n> b\n")).toBe("> a\n>> b");
    const d = replyDraft(email({ textBody: [{ partId: "1", blobId: null, size: 1, name: null, type: "text/plain", disposition: null, cid: null }], bodyValues: { "1": { value: "hello" } } }), "reply", "acct", me, ["me@northquay.co"], () => "On Monday, Ana wrote:");
    expect(d.subject).toBe("Re: Plans");
    expect(d.to).toBe("Ana <ana@example.org>");
    expect(d.inReplyTo).toEqual(["m1@example.org"]);
    expect(d.references).toEqual(["m0@example.org", "m1@example.org"]);
    expect(d.body).toBe("\n\n-- \nMe\n\nOn Monday, Ana wrote:\n> hello\n");
  });

  it("forwards attachments", () => {
    const d = replyDraft(email({ attachments: [{ partId: "2", blobId: "b1", size: 3, name: "a.pdf", type: "application/pdf", disposition: "attachment", cid: null }] }), "forward", "acct", me, [], () => "Forwarded");
    expect(d.subject).toBe("Fwd: Plans");
    expect(d.to).toBe("");
    expect(d.attachments).toEqual([{ blobId: "b1", name: "a.pdf", type: "application/pdf", size: 3 }]);
  });

  it("swaps the signature when the sender changes", () => {
    const work: Identity = { ...me, id: "w", email: "me@work.co", textSignature: "Me\nNorth Quay" };
    const bare: Identity = { ...me, id: "b", email: "me@bare.co", textSignature: "" };
    // A new message: the body is only the signature.
    const d = emptyDraft("acct", me);
    expect(swapSignature(d.body, me, work)).toBe("\n\n-- \nMe\nNorth Quay");
    expect(swapSignature(d.body, me, bare)).toBe("");
    expect(swapSignature("", bare, me)).toBe("\n\n-- \nMe");
    // What the user wrote above it stays.
    expect(swapSignature(`Hi Ana${d.body}`, me, work)).toBe("Hi Ana\n\n-- \nMe\nNorth Quay");
    // A reply: the signature sits above the quote.
    const r = replyDraft(email({}), "reply", "acct", bare, [], () => "On Monday, Ana wrote:");
    expect(swapSignature(r.body, bare, me)).toBe(replyDraft(email({}), "reply", "acct", me, [], () => "On Monday, Ana wrote:").body);
    // Text above the quote with no signature slot left: nothing is added.
    expect(swapSignature("Thanks!\n\nOn Monday, Ana wrote:", bare, me)).toBe("Thanks!\n\nOn Monday, Ana wrote:");
    // A signature the user edited is left alone.
    expect(swapSignature("Hi\n\n-- \nMe, edited", me, work)).toBe("Hi\n\n-- \nMe, edited");
    // Replacement text is literal, even with $ in it.
    expect(swapSignature(d.body, me, { ...me, textSignature: "$& costs" })).toBe("\n\n-- \n$& costs");
  });

  it("writes the signature as HTML too", () => {
    expect(signatureHtml("")).toBe("");
    expect(signatureHtml("  \n")).toBe("");
    expect(signatureHtml("Ana <ana@x.org>\nR&D")).toBe("<div>Ana &lt;ana@x.org&gt;<br>R&amp;D</div>");
  });
});
