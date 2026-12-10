import { expect, test } from "@playwright/test";

import { row, signIn } from "./helpers";

const takeout = (labels: string, id: string, subject: string) =>
  `From 1@xxx Tue Mar 04 10:00:00 +0000 2025\r\nX-Gmail-Labels: ${labels}\r\nFrom: Old Friend <friend@gmail.example>\r\n` +
  `To: harriet@northquay.co\r\nSubject: ${subject}\r\nMessage-ID: <${id}@gmail.example>\r\nDate: Tue, 04 Mar 2025 10:00:00 +0000\r\n\r\nHello from the old account.\r\n>From a quoted line.\r\n\r\n`;

test("a Google Takeout file imported from Settings", async ({ browser }) => {
  const page = await signIn(browser, "owner@northquay.co");
  await page.goto("/settings");
  const section = page.locator("section, div").filter({ has: page.getByRole("heading", { name: "Import mail" }) }).last();
  await expect(section.getByRole("button", { name: "Choose .mbox file" })).toBeVisible();

  const stamp = Date.now();
  const mbox = takeout("Inbox,Opened", `a${stamp}`, `Imported hello ${stamp}`) + takeout("Clients/Acme,Starred,Unread", `b${stamp}`, `Imported invoice ${stamp}`);
  await page.locator("#takeout-file").setInputFiles({ name: "All mail Including Spam and Trash.mbox", mimeType: "application/mbox", buffer: Buffer.from(mbox) });

  const item = page.getByRole("listitem").filter({ hasText: "All mail Including Spam and Trash.mbox" }).first();
  await expect(item.getByText("Done")).toBeVisible({ timeout: 30_000 });
  await expect(item).toContainText("2 imported, 0 skipped, 0 failed");

  // The labels became a folder, the mail is in the inbox.
  await page.goto("/mail");
  await expect(row(page, `Imported hello ${stamp}`)).toBeVisible();
  await page.getByRole("link", { name: /Acme/ }).click();
  await expect(row(page, `Imported invoice ${stamp}`)).toBeVisible();
});
