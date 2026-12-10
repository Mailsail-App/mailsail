import { expect, type Browser, type Page } from "@playwright/test";

// Seeded by TestE2EServer.
export const password = "correct horse battery staple";

/** A signed-in page of its own (cookies are per context). */
export async function signIn(browser: Browser, email: string): Promise<Page> {
  const page = await (await browser.newContext()).newPage();
  await page.goto("/");
  await page.getByLabel("Email").fill(email);
  await page.getByLabel("Password").fill(password);
  await page.getByRole("button", { name: "Sign in", exact: true }).click();
  await expect(page).toHaveURL(/\/mail\/[^/]+\/[^/]+/);
  return page;
}

/** The message list's row for a subject. */
export function row(page: Page, subject: string | RegExp) {
  return page.getByRole("list", { name: "Messages" }).getByRole("button").filter({ hasText: subject });
}
