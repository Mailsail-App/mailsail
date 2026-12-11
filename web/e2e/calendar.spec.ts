import { expect, test, type Page } from "@playwright/test";

import { row, signIn } from "./helpers";

// The browser runs in UTC (playwright.config.ts), as do the seeded users.
const today = new Date().toISOString().slice(0, 10);

function event(page: Page, title: string) {
  return page.getByRole("main", { name: "Calendar" }).getByRole("button").filter({ hasText: title });
}

test("a weekly event with a guest: invitation, answer and a single-occurrence edit", async ({ browser }) => {
  const harriet = await signIn(browser, "owner@northquay.co");
  await harriet.goto("/calendar");
  await harriet.getByRole("button", { name: "Week", exact: true }).click();
  await harriet.getByRole("button", { name: "New event" }).click();
  const dialog = harriet.getByRole("dialog");
  await dialog.getByLabel("Title").fill("Planning sync");
  await dialog.getByLabel("Starts").fill(`${today}T10:00`);
  await dialog.getByLabel("Ends").fill(`${today}T10:45`);
  await dialog.getByLabel("Repeat").click();
  await harriet.getByRole("option", { name: "Every week", exact: true }).click();
  await dialog.getByLabel("Guests").fill("ana@northquay.co");
  await dialog.getByRole("button", { name: "Save" }).click();
  await expect(dialog).toBeHidden();
  await expect(event(harriet, "Planning sync")).toHaveCount(1);
  await harriet.getByRole("button", { name: "Next" }).click();
  await expect(event(harriet, "Planning sync")).toHaveCount(1);

  // Ana gets the invitation by mail and answers from the card.
  const ana = await signIn(browser, "ana@northquay.co");
  await expect(row(ana, "Invitation: Planning sync")).toBeVisible();
  await row(ana, "Invitation: Planning sync").click();
  const card = ana.getByRole("region", { name: "Invitation" });
  await expect(card).toContainText("Harriet Chen invited you");
  await expect(card).toContainText("Planning sync");
  await card.getByRole("button", { name: "Yes" }).click();
  await expect(card.getByRole("button", { name: "Yes" })).toHaveAttribute("aria-pressed", "true");
  await ana.goto("/calendar");
  await ana.getByRole("button", { name: "Week", exact: true }).click();
  await expect(event(ana, "Planning sync")).toHaveCount(1);

  // Her answer reaches Harriet's event.
  await expect(async () => {
    await harriet.reload();
    await event(harriet, "Planning sync").click();
    await expect(harriet.getByRole("list", { name: "Guests" })).toContainText("Going", { timeout: 1000 });
  }).toPass({ timeout: 30_000 });

  // Rename this week's occurrence only (the reload went back to this week).
  const edit = harriet.getByRole("dialog");
  await edit.getByLabel("Title").fill("Planning sync (moved room)");
  await edit.getByRole("radio", { name: "This event only" }).check();
  await edit.getByRole("button", { name: "Save" }).click();
  await expect(edit).toBeHidden();
  await expect(event(harriet, "Planning sync (moved room)")).toHaveCount(1);
  await harriet.getByRole("button", { name: "Next" }).click();
  await expect(event(harriet, "Planning sync")).toHaveCount(1);
  await expect(event(harriet, "moved room")).toHaveCount(0);
});

test("imports an .ics file into the calendar", async ({ browser }) => {
  const page = await signIn(browser, "lee@northquay.co");
  await page.goto("/calendar");
  await page.getByRole("button", { name: "Week", exact: true }).click();
  const day = today.replaceAll("-", "");
  const next = new Date(Date.parse(`${today}T00:00:00Z`) + 86_400_000).toISOString().slice(0, 10).replaceAll("-", "");
  const ics = [
    "BEGIN:VCALENDAR",
    "VERSION:2.0",
    "PRODID:-//Google Inc//Google Calendar 70.9054//EN",
    "BEGIN:VEVENT",
    `DTSTART;VALUE=DATE:${day}`,
    `DTEND;VALUE=DATE:${next}`,
    "DTSTAMP:20250101T000000Z",
    "UID:e2e-import-1@google.com",
    "SUMMARY:Imported holiday",
    "END:VEVENT",
    "END:VCALENDAR",
    "",
  ].join("\r\n");
  await page.locator("#calendar-import-file").setInputFiles({ name: "basic.ics", mimeType: "text/calendar", buffer: Buffer.from(ics) });
  await expect(page.getByText("Imported: 1 new, 0 updated, 0 skipped.")).toBeVisible();
  await expect(event(page, "Imported holiday")).toHaveCount(1);
});

test("contacts: import a .vcf, add, search and delete", async ({ browser }) => {
  const page = await signIn(browser, "lee@northquay.co");
  await page.goto("/contacts");
  const vcf = [
    "BEGIN:VCARD",
    "VERSION:3.0",
    "FN:Rosa Diaz",
    "N:Diaz;Rosa;;;",
    "EMAIL;TYPE=INTERNET;TYPE=WORK:rosa@example.com",
    "END:VCARD",
    "BEGIN:VCARD",
    "VERSION:3.0",
    "FN:Amy Santiago",
    "N:Santiago;Amy;;;",
    "EMAIL;TYPE=INTERNET:amy@example.com",
    "TEL;TYPE=CELL:+1 555 0100",
    "END:VCARD",
    "",
  ].join("\r\n");
  await page.locator("#contacts-import-file").setInputFiles({ name: "contacts.vcf", mimeType: "text/vcard", buffer: Buffer.from(vcf) });
  await expect(page.getByText("Imported: 2 new, 0 updated, 0 skipped.")).toBeVisible();
  const list = page.getByRole("list", { name: "Contacts" });
  await expect(list.getByRole("button")).toHaveCount(2);

  await page.getByRole("button", { name: "New contact" }).click();
  const form = page.getByRole("form", { name: "New contact" });
  await form.getByLabel("First name").fill("Charles");
  await form.getByLabel("Last name").fill("Boyle");
  await form.getByLabel("Email", { exact: true }).fill("charles@example.com");
  await form.getByRole("button", { name: "Save" }).click();
  await expect(list.getByRole("button")).toHaveCount(3);

  await page.getByLabel("Search contacts").fill("santiago");
  await expect(list.getByRole("button")).toHaveCount(1);
  await list.getByRole("button", { name: /Amy Santiago/ }).click();
  await page.getByRole("button", { name: "Delete" }).click();
  await page.getByRole("alertdialog").getByRole("button", { name: "Delete" }).click();
  await page.getByLabel("Search contacts").fill("");
  await expect(list.getByRole("button")).toHaveCount(2);
});
