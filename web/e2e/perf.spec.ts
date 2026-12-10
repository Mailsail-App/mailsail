import { expect, test } from "@playwright/test";

import { signIn } from "./helpers";

// M4 acceptance 7: an inbox of 100,000 messages shows its first screen
// within a second, rendering only the rows in view.
test("a 100,000-message inbox opens within a second", async ({ browser }) => {
  const page = await signIn(browser, "lee@northquay.co");
  const list = page.getByRole("list", { name: "Messages" });
  await expect(list.getByRole("button").first()).toBeVisible();

  let best = Infinity;
  for (let i = 0; i < 3; i++) {
    await page.reload();
    await expect(list.getByRole("button").nth(5)).toBeVisible();
    // Milliseconds since the navigation started, so it counts loading the app too.
    best = Math.min(best, await page.evaluate(() => performance.now()));
  }
  console.log(`first screen: ${Math.round(best)} ms`);
  expect(best).toBeLessThan(1000);
  await expect(page.getByText("33,334 unread")).toBeVisible();
  expect(await list.getByRole("listitem").count()).toBeLessThan(60);

  // Far down the list, rows load on demand.
  await list.evaluate((el) => (el.scrollTop = el.scrollHeight * 0.9));
  await expect(list.getByRole("button").filter({ hasText: /Bulk message 9\d{4}/ }).first()).toBeVisible();
});
