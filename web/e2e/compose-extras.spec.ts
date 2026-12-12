import { expect, test } from "@playwright/test";

import { row, signIn } from "./helpers";

// Templates, send later and snooze, from the composer and the reader.
test("templates, send later and snooze", async ({ browser }) => {
  const stamp = Date.now();
  const harriet = await signIn(browser, "owner@northquay.co");

  // An admin adds a workspace template in Settings.
  await harriet.goto("/settings");
  await harriet.getByRole("button", { name: "Add a workspace template" }).click();
  const dialog = harriet.getByRole("dialog");
  await dialog.getByLabel("Name").fill(`Weekly update ${stamp}`);
  await dialog.getByLabel("Subject").fill(`Weekly update ${stamp}`);
  await dialog.getByLabel("Message").fill("Here is what happened this week.");
  await dialog.getByRole("button", { name: "Save" }).click();
  await expect(dialog).toBeHidden();

  // A member inserts it from the composer and schedules the message.
  const ana = await signIn(browser, "ana@northquay.co");
  await ana.getByRole("button", { name: "Compose", exact: true }).click();
  const compose = ana.getByRole("form", { name: "New message" });
  await compose.getByLabel("To", { exact: true }).fill("harriet@northquay.co");
  await compose.getByRole("button", { name: "Insert a template" }).click();
  await ana.getByRole("button", { name: new RegExp(`Weekly update ${stamp}`) }).click();
  await expect(compose.getByLabel("Subject", { exact: true })).toHaveValue(`Weekly update ${stamp}`);
  await expect(compose.getByLabel("Message", { exact: true })).toHaveValue(/Here is what happened this week\./);
  await compose.getByRole("button", { name: "Send later" }).click();
  await ana.getByRole("button", { name: /Tomorrow morning/ }).click();
  await expect(compose).toBeHidden();
  await expect(ana.getByRole("status")).toContainText("Scheduled for");

  // It waits in Scheduled; cancelling puts it back in Drafts.
  await ana.getByRole("link", { name: "Scheduled" }).first().click();
  await row(ana, `Weekly update ${stamp}`).click();
  await expect(ana.getByText(/Scheduled to send/)).toBeVisible();
  await ana.getByRole("button", { name: "Cancel send" }).click();
  await expect(row(ana, `Weekly update ${stamp}`)).toHaveCount(0);
  await ana.getByRole("link", { name: "Drafts" }).first().click();
  await expect(row(ana, `Weekly update ${stamp}`)).toBeVisible();

  // Send one now, and snooze it on arrival.
  const subject = `Snooze me ${stamp}`;
  await ana.getByRole("button", { name: "Compose", exact: true }).click();
  await compose.getByLabel("To", { exact: true }).fill("harriet@northquay.co");
  await compose.getByLabel("Subject", { exact: true }).fill(subject);
  await compose.getByLabel("Message", { exact: true }).fill("Later is fine.");
  await compose.getByRole("button", { name: "Send", exact: true }).click();
  await expect(ana.getByRole("status")).toContainText("Message sent.", { timeout: 30_000 });

  await harriet.goto("/mail/inbox");
  await row(harriet, subject).click({ timeout: 30_000 });
  await harriet.getByRole("button", { name: "Snooze", exact: true }).click();
  await harriet.getByRole("button", { name: /^Tomorrow/ }).click();
  await expect(row(harriet, subject)).toHaveCount(0);
  await harriet.getByRole("link", { name: "Snoozed" }).first().click();
  await row(harriet, subject).click();
  await expect(harriet.getByText(/Snoozed until/)).toBeVisible();
  await harriet.getByRole("button", { name: "Unsnooze" }).click();
  await expect(row(harriet, subject)).toHaveCount(0);
  await harriet.getByRole("link", { name: "Inbox" }).first().click();
  await expect(row(harriet, subject)).toBeVisible();
});
