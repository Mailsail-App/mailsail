import { expect, request, test } from "@playwright/test";

import { password, signIn } from "./helpers";

test("an app signed in from the mobile API is listed and signed out from the web", async ({ browser, baseURL }) => {
  // The app's side, with no cookies: only the mobile API.
  const app = await request.newContext({ baseURL });
  const login = await app.post("/api/mobile/v1/login", {
    data: { email: "ana@northquay.co", password, device: { name: "Ana's iPhone", platform: "ios", model: "iPhone 17", app_version: "1.0" } },
  });
  expect(login.status()).toBe(200);
  const { token } = (await login.json()) as { token: string };
  const auth = { Authorization: `Bearer ${token}` };
  expect((await app.get("/.well-known/jmap", { headers: auth })).status()).toBe(200);

  const page = await signIn(browser, "ana@northquay.co");
  await page.goto("/account/security");
  const list = page.getByRole("list", { name: "Phones and computers" });
  await expect(list).toContainText("Ana's iPhone");
  await expect(list).toContainText("iPhone / iPad");

  // A QR code signs another app in.
  await page.getByRole("button", { name: "Sign in an app" }).click();
  const dialog = page.getByRole("dialog");
  await expect(dialog.getByRole("img", { name: "QR code that signs an app in" })).toBeVisible();
  await expect(dialog).toContainText(/Expires in 4:5\d/);
  // On a Mac, the same link opens the Mac app.
  await expect(dialog.getByRole("link", { name: "Open in the Mac app" })).toHaveAttribute("href", /^mailsail:\/\/pair\?/);
  await dialog.getByRole("button", { name: "Done" }).click();

  await list.getByRole("button", { name: "Sign out" }).click();
  await page.getByRole("alertdialog").getByRole("button", { name: "Sign out" }).click();
  await expect(page.getByText("No apps are signed in.")).toBeVisible();
  const me = await app.get("/api/mobile/v1/me", { headers: auth });
  expect(me.status()).toBe(401);
  expect(((await me.json()) as { error: { code: string } }).error.code).toBe("device_signed_out");
  expect((await app.get("/.well-known/jmap", { headers: auth })).status()).toBe(401);
});
