import { expect, test } from "@playwright/test";

import { signIn } from "./helpers";

// Delegation opens from the settings dialog, not only from /settings.
test("mailbox delegation has an entry in Settings", async ({ browser }) => {
  const ana = await signIn(browser, "ana@northquay.co");
  await ana.getByRole("button", { name: "Settings", exact: true }).click();
  const dialog = ana.getByRole("dialog", { name: "Settings" });
  await dialog.getByRole("button", { name: "Delegation", exact: true }).click();
  await expect(ana).toHaveURL(/[?&]settings=delegation/);
  await expect(dialog.getByRole("heading", { name: "Mailbox delegation" })).toBeVisible();
  await expect(dialog.getByRole("button", { name: "Add", exact: true })).toBeVisible();

  // The test server offers no IMAP, so there is no mail apps entry to show.
  await expect(dialog.getByRole("button", { name: "Mail apps", exact: true })).toHaveCount(0);
});
