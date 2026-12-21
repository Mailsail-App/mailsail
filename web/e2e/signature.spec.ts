import { expect, test } from "@playwright/test";

import { signIn } from "./helpers";

// A signature set in Settings starts each new message.
test("signature from settings goes into new messages", async ({ browser }) => {
  const stamp = Date.now();
  const ana = await signIn(browser, "ana@northquay.co");

  await ana.goto("/settings");
  const signature = ana.getByLabel("Signature", { exact: true });
  await signature.fill(`Ana ${stamp}\nNorth Quay`);
  await signature.locator("xpath=ancestor::form").getByRole("button", { name: "Save" }).click();
  await expect(ana.getByRole("status").filter({ hasText: "Saved." })).toBeVisible();

  await ana.goto("/mail/inbox");
  await ana.getByRole("button", { name: "Compose", exact: true }).click();
  const compose = ana.getByRole("form", { name: "New message" });
  await expect(compose.getByLabel("Message", { exact: true })).toHaveValue(`\n\n-- \nAna ${stamp}\nNorth Quay`);
});
