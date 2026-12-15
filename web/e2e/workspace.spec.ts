import { expect, test } from "@playwright/test";

import { signIn } from "./helpers";

test("an admin exports the whole workspace and downloads the zip", async ({ browser }) => {
  const page = await signIn(browser, "owner@northquay.co");
  await page.goto("/admin/workspace");
  await expect(page.getByRole("heading", { name: "Workspace", exact: true, level: 1 })).toBeVisible();
  await expect(page.getByText("Users", { exact: true })).toBeVisible();

  await page.getByRole("button", { name: "Start export" }).click();
  const row = page.getByTestId("export-row").first();
  await expect(row).toContainText("Ready", { timeout: 60_000 });
  const download = page.waitForEvent("download");
  await row.getByRole("link", { name: "Download" }).click();
  expect((await download).suggestedFilename()).toMatch(/^mailsail-export-\d{4}-\d{2}-\d{2}\.zip$/);

  // Deleting needs the exact name and a password; cancel leaves it alone.
  await page.getByRole("button", { name: "Delete workspace" }).click();
  const dialog = page.getByRole("dialog");
  await expect(dialog.getByRole("button", { name: "Delete workspace" })).toBeDisabled();
  await dialog.getByRole("button", { name: "Cancel" }).click();
  await expect(dialog).toBeHidden();
});

test("an admin renames the workspace", async ({ browser }) => {
  const page = await signIn(browser, "owner@northquay.co");
  await page.goto("/admin/workspace");
  const rename = async (to: string) => {
    await page.getByRole("button", { name: "Rename", exact: true }).click();
    const dialog = page.getByRole("dialog");
    const name = dialog.getByLabel("Name");
    const before = await name.inputValue();
    await expect(dialog.getByRole("button", { name: "Save" })).toBeDisabled();
    await name.fill(to);
    await dialog.getByRole("button", { name: "Save" }).click();
    await expect(dialog).toBeHidden();
    return before;
  };
  const before = await rename("Harbour Trading");
  await expect(page.getByText("Harbour Trading", { exact: true })).toBeVisible();
  await page.reload();
  await expect(page.getByText("Harbour Trading", { exact: true })).toBeVisible();
  await rename(before);
  await expect(page.getByText(before, { exact: true }).first()).toBeVisible();
});
