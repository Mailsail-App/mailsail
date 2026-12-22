// @vitest-environment jsdom
import { describe, expect, it } from "vitest";

import { htmlText } from "./compose-html";
import { draftFrom, emptyDraft, prefixSubject, quote, replyDraft, replyRecipients, repointFiles, signatureBlock, swapSignature, toEmail, withoutFiles } from "./compose-model";
import type { BodyPart, Email, Identity } from "./jmap";

const part = (partId: string, type: string): BodyPart => ({ partId, blobId: null, size: 1, name: null, type, disposition: null, cid: null });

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

  const text = (id: string, value: string) => ({ textBody: [part(id, "text/plain")], htmlBody: [part(id, "text/plain")], bodyValues: { [id]: { value } } });

  it("quotes and threads replies", () => {
    expect(quote("a\n> b\n")).toBe("> a\n>> b");
    const d = replyDraft(email(text("1", "hello")), "reply", "acct", me, ["me@northquay.co"], () => ["On Monday, Ana wrote:"]);
    expect(d.subject).toBe("Re: Plans");
    expect(d.to).toBe("Ana <ana@example.org>");
    expect(d.inReplyTo).toEqual(["m1@example.org"]);
    expect(d.references).toEqual(["m0@example.org", "m1@example.org"]);
    expect(htmlText(d.body)).toBe("\n\n-- \nMe");
    const e = toEmail(d, me, "drafts", [], [], []) as { bodyValues: Record<string, { value: string }> };
    expect(e.bodyValues.t!.value).toBe("\n\n-- \nMe\n\nOn Monday, Ana wrote:\n> hello\n");
    expect(e.bodyValues.h!.value).toContain('<div class="gmail_quote"><div dir="auto">On Monday, Ana wrote:</div><br><blockquote');
  });

  it("keeps the original's formatting and pictures, but nothing that runs", () => {
    const original = email({
      htmlBody: [part("1", "text/html")],
      textBody: [part("2", "text/plain")],
      attachments: [{ ...part("3", "image/png"), blobId: "logo", cid: "Logo@x", name: "logo.png" }, { ...part("4", "application/pdf"), blobId: "pdf", name: "a.pdf" }],
      bodyValues: { "1": { value: '<table><tr><td style="color:red" onclick="x()">Hi</td></tr></table><script>x()</script><img src="cid:logo@x"><img src="cid:gone">' }, "2": { value: "Hi" } },
    });
    const d = replyDraft(original, "forward", "acct", undefined, [], () => ["Forwarded"]);
    expect(d.quote!.html).toContain('<td style="color:red">Hi</td>');
    expect(d.quote!.html).not.toMatch(/script|onclick|cid:gone/);
    expect(d.attachments.map((a) => a.name)).toEqual(["a.pdf"]);
    const e = toEmail(d, me, "drafts", [], [], []) as { attachments: { disposition: string; cid?: string }[] };
    expect(e.attachments.map((a) => [a.disposition, a.cid])).toEqual([["inline", "Logo@x"], ["attachment", undefined]]);
    // Another account cannot read them.
    expect(withoutFiles(d).quote!.html).not.toContain("<img");
  });

  it("opens a saved draft as it was left", () => {
    const d = replyDraft(email(text("1", "hello")), "reply", "acct", me, [], () => ["Ana wrote:"]);
    d.body = '<div dir="auto"><strong>Yes</strong> &amp; <img src="cid:pic@web" alt="p.png"></div>' + d.body;
    d.inline = [{ cid: "pic@web", blobId: "b1", name: "p.png", type: "image/png", size: 9 }];
    const sent = toEmail(d, me, "drafts", [], [], []) as { bodyValues: Record<string, { value: string }> };
    const saved = email({
      htmlBody: [part("h", "text/html")],
      bodyValues: { h: sent.bodyValues.h! },
      attachments: [{ ...part("5", "image/png"), blobId: "b2", cid: "pic@web", name: "p.png", size: 9 }],
    });
    const again = draftFrom(saved, "acct", "i");
    expect(again.body).toBe(d.body);
    expect(again.quote!.html).toBe(d.quote!.html);
    expect(again.quote!.text).toBe("\n\nAna wrote:\n\n> hello\n");
    expect(again.inline).toEqual([{ ...d.inline[0], blobId: "b2" }]);
    expect(again.attachments).toEqual([]);
  });

  it("follows files to the copy a save made", () => {
    const d = emptyDraft("acct", undefined);
    d.inline = [{ cid: "a@web", blobId: "old1", name: "a.png", type: "image/png", size: 1 }];
    d.attachments = [{ blobId: "old2", name: "b.pdf", type: "application/pdf", size: 2 }, { blobId: "just uploaded", name: "c.pdf", type: "application/pdf", size: 3 }];
    const next = repointFiles(d, [{ ...part("2", "application/pdf"), blobId: "new2", name: "b.pdf", size: 2 }, { ...part("1", "image/png"), blobId: "new1", cid: "a@web", size: 1 }]);
    expect(next.inline[0]!.blobId).toBe("new1");
    expect(next.attachments.map((a) => a.blobId)).toEqual(["new2", "just uploaded"]);
  });

  it("forwards attachments, and says where the message came from", () => {
    const d = replyDraft(email({ attachments: [{ ...part("2", "application/pdf"), blobId: "b1", size: 3, name: "a.pdf" }] }), "forward", "acct", me, [], (e, forward) => [`${forward}`, e.subject!]);
    expect(d.subject).toBe("Fwd: Plans");
    expect(d.to).toBe("");
    expect(d.attachments).toEqual([{ blobId: "b1", name: "a.pdf", type: "application/pdf", size: 3 }]);
    expect(d.quote!.text).toMatch(/^\n\ntrue\nPlans\n\n/);
  });

  it("swaps the signature when the sender changes", () => {
    const work: Identity = { ...me, id: "w", email: "me@work.co", textSignature: "Me\nNorth Quay" };
    const bare: Identity = { ...me, id: "b", email: "me@bare.co", textSignature: "" };
    const swap = (body: string, a: Identity, b: Identity) => htmlText(swapSignature(body, a, b));
    // A new message: the body is only the signature.
    const d = emptyDraft("acct", me);
    expect(swap(d.body, me, work)).toBe("\n\n-- \nMe\nNorth Quay");
    expect(swapSignature(d.body, me, bare)).toBe("");
    expect(swap("", bare, me)).toBe("\n\n-- \nMe");
    // What the user wrote above it stays.
    expect(swap(`<div>Hi Ana</div>${d.body}`, me, work)).toBe("Hi Ana\n\n\n-- \nMe\nNorth Quay");
    expect(swap("<div>Thanks!</div>", bare, me)).toBe("Thanks!\n-- \nMe");
    // One the user took out, or edited, is left alone.
    expect(swap("<div>Thanks!</div>", me, work)).toBe("Thanks!");
    const edited = d.body.replace("Me", "Me, edited");
    expect(swapSignature(edited, me, work)).toBe(edited);
  });

  it("uses a signature's formatting unless an app changed its text since", () => {
    expect(signatureBlock({ ...me, htmlSignature: "<div><strong>Me</strong></div>" })).toContain("<strong>Me</strong>");
    expect(signatureBlock({ ...me, textSignature: "New", htmlSignature: "<div>Old</div>" })).not.toContain("Old");
    expect(signatureBlock({ ...me, textSignature: "" })).toBe("");
  });
});
