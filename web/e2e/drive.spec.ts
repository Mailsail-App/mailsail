import { expect, test } from "@playwright/test";

import { signIn } from "./helpers";

test("files upload into folders, are shared by a password link, and come back from the trash", async ({ browser }) => {
  const page = await signIn(browser, "ana@northquay.co");
  await page.getByRole("button", { name: "Apps" }).click();
  await page.getByRole("menuitem", { name: "Drive" }).click();
  await expect(page).toHaveURL(/\/drive$/);

  // A folder, then a file uploaded into it.
  await page.getByRole("button", { name: "New folder" }).click();
  await page.getByRole("dialog").getByLabel("Name").fill("Holiday");
  await page.getByRole("dialog").getByRole("button", { name: "Save" }).click();
  await page.getByRole("link", { name: "Holiday" }).click();
  await expect(page.getByRole("navigation", { name: "Folder path" })).toContainText("Holiday");
  await page.locator("#drive-upload").setInputFiles({ name: "itinerary.txt", mimeType: "text/plain", buffer: Buffer.from("Day 1: the harbour") });
  const file = page.getByTestId("drive-row").filter({ hasText: "itinerary.txt" });
  await expect(file).toBeVisible();

  // A link with a password, opened by someone who is not signed in.
  await file.getByRole("button", { name: "Share" }).click();
  const dialog = page.getByRole("dialog");
  await dialog.getByLabel("Password (optional)").fill("harbour");
  await dialog.getByRole("button", { name: "Make link" }).click();
  const link = await dialog.getByLabel("Link").inputValue();
  expect(link).toMatch(/\/s\/[A-Za-z0-9_-]+$/);
  await dialog.getByRole("button", { name: "Close" }).click();
  await expect(file).toContainText("Shared");

  const visitor = await (await browser.newContext()).newPage();
  await visitor.goto(link);
  await expect(visitor.getByText("This link is protected by a password.")).toBeVisible();
  await visitor.getByLabel("Password").fill("wrong");
  await visitor.getByRole("button", { name: "Open" }).click();
  await expect(visitor.getByRole("alert")).toContainText("The password is wrong.");
  await visitor.getByLabel("Password").fill("harbour");
  await visitor.getByRole("button", { name: "Open" }).click();
  await expect(visitor.getByText("itinerary.txt")).toBeVisible();
  const [download] = await Promise.all([visitor.waitForEvent("download"), visitor.getByRole("link", { name: "Download" }).click()]);
  expect(download.suggestedFilename()).toBe("itinerary.txt");

  // Search, trash and restore.
  await page.getByLabel("Search files").fill("itin");
  await expect(page.getByTestId("drive-row")).toHaveCount(1);
  await page.getByLabel("Search files").fill("");
  await file.getByRole("button", { name: "Move itinerary.txt to the trash" }).click();
  await expect(file).toHaveCount(0);
  await page.getByRole("link", { name: "Trash" }).click();
  const trashed = page.getByTestId("drive-row").filter({ hasText: "itinerary.txt" });
  await trashed.getByRole("button", { name: "Restore" }).click();
  await expect(trashed).toHaveCount(0);
  await page.getByRole("link", { name: "My drive" }).click();
  await page.getByRole("link", { name: "Holiday" }).click();
  await expect(page.getByTestId("drive-row").filter({ hasText: "itinerary.txt" })).toBeVisible();
});
