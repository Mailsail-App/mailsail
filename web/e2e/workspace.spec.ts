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

test("an admin corrects a member's sign-in email", async ({ browser }) => {
  const page = await signIn(browser, "owner@northquay.co");
  await page.goto("/admin/members");
  await page.getByRole("button", { name: "Add member" }).click();
  const add = page.getByRole("dialog");
  await add.getByLabel("Email").fill("tess@northqauy.co");
  await add.getByLabel("Initial password").fill("correct horse battery");
  await add.getByRole("button", { name: "Add member" }).click();
  await page.getByRole("button", { name: "Edit tess@northqauy.co" }).click();
  const edit = page.getByRole("dialog");
  await edit.getByLabel("Email").fill("tess@northquay.co");
  await edit.getByRole("button", { name: "Save" }).click();
  await expect(page.getByText("tess@northquay.co")).toBeVisible();
  await expect(page.getByText("tess@northqauy.co")).toBeHidden();

  // One's own takes the password.
  await page.getByRole("button", { name: "Edit owner@northquay.co" }).click();
  await expect(edit.getByLabel("Your password")).toBeHidden();
  await edit.getByLabel("Email").fill("boss@northquay.co");
  await expect(edit.getByLabel("Your password")).toBeVisible();
  await edit.getByRole("button", { name: "Cancel" }).click();
});

test("a shared mailbox shows in the account menu as soon as access is given", async ({ browser }) => {
  const page = await signIn(browser, "owner@northquay.co");
  const address = "e2e-team@northquay.co";
  const menu = async (shown: boolean) => {
    await page.getByRole("button", { name: /^Account/ }).click();
    const entry = page.getByRole("dialog").getByRole("button").filter({ hasText: address });
    await expect(entry).toHaveCount(shown ? 1 : 0);
    return entry;
  };
  // Navigate inside the app: a reload would read the mailboxes anew anyway.
  await page.getByRole("button", { name: /^Account/ }).click();
  await page.getByRole("dialog").getByRole("button", { name: "Admin" }).click();
  await page.getByRole("link", { name: "Mailboxes" }).first().click();
  await page.getByRole("button", { name: "New mailbox" }).click();
  const dialog = page.getByRole("dialog");
  await dialog.getByLabel("Address").first().fill("e2e-team");
  await dialog.getByLabel("Type").click();
  await page.getByRole("option", { name: "Shared" }).click();
  await dialog.locator("button[type=submit]").click();
  await expect(page).toHaveURL(/\/admin\/mailboxes\/[0-9a-f-]+$/);
  await menu(false);
  await page.keyboard.press("Escape");

  await page.getByLabel("Add a person…").click();
  await page.getByRole("option", { name: /owner@northquay\.co/ }).click();
  await page.getByRole("button", { name: "Add", exact: true }).last().click();
  await expect(page.getByLabel(/owner@northquay\.co/)).toBeVisible();
  await (await menu(true)).click();
  await expect(page).toHaveURL(/\/mail\/a\/[0-9a-f-]+/);
});
