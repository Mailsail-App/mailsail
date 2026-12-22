import { expect, test } from "@playwright/test";

import { row, signIn } from "./helpers";

const png = Buffer.from("iVBORw0KGgoAAAANSUhEUgAAAAoAAAAKCAYAAACNMs+9AAAAFUlEQVR42mNk+M9Qz0AEYBxVSF+FAAhKDveksOjmAAAAAElFTkSuQmCC", "base64");

// Formatting, a link and an image in the text, through a saved draft, to the
// recipient, and kept in what they quote.
test("formatted messages", async ({ browser }) => {
  const subject = `Formatted ${Date.now()}`;
  const ana = await signIn(browser, "ana@northquay.co");
  const refused: string[] = [];
  ana.on("console", (m) => {
    if (/Content Security Policy/i.test(m.text())) refused.push(m.text());
  });
  await ana.getByRole("button", { name: "Compose", exact: true }).click();
  const compose = ana.getByRole("form", { name: "New message" });
  const form = ana.locator("form", { has: ana.getByLabel("Message", { exact: true }) });
  await compose.getByLabel("To", { exact: true }).fill("harriet@northquay.co");
  await compose.getByLabel("Subject", { exact: true }).fill(subject);
  const body = form.getByLabel("Message", { exact: true });
  await body.click();
  await ana.keyboard.press("ControlOrMeta+Home");
  await form.getByRole("button", { name: "Bold", exact: true }).click();
  await ana.keyboard.type("Loud");
  await form.getByRole("button", { name: "Bold", exact: true }).click();
  await form.getByRole("button", { name: "Size", exact: true }).click();
  await ana.getByRole("button", { name: "Huge", exact: true }).click();
  await form.getByRole("button", { name: "Color", exact: true }).click();
  await ana.getByRole("group", { name: "Text color" }).getByRole("button", { name: "#ff0000" }).click();
  await ana.keyboard.type(" red");
  await ana.keyboard.press("Enter");
  await form.getByRole("button", { name: "Bulleted list" }).click();
  await ana.keyboard.type("point");
  await ana.keyboard.press("Enter");
  await ana.keyboard.press("Enter");
  await form.getByRole("button", { name: "Insert link" }).click();
  await ana.getByLabel("Text to show").fill("our site");
  await ana.getByLabel("Link", { exact: true }).fill("northquay.co");
  await ana.keyboard.press("Enter");
  await form.locator('input[type="file"][accept]').setInputFiles({ name: "dot.png", mimeType: "image/png", buffer: png });
  await expect(body.locator("img[data-cid]")).toHaveJSProperty("naturalWidth", 10);
  await expect(body.locator("strong").first()).toHaveText("Loud");
  await expect(body.locator("span", { hasText: "red" }).first()).toHaveCSS("color", "rgb(255, 0, 0)");

  // Saved twice, so that the second copy takes the image from the first.
  await expect(form.getByText(/Draft saved/)).toBeVisible();
  await body.press("ControlOrMeta+End");
  await body.pressSequentially("!");
  await form.getByRole("button", { name: "Close" }).click();
  await ana.getByRole("link", { name: "Drafts" }).first().click();
  await row(ana, subject).click();
  await ana.getByRole("button", { name: "Edit draft" }).first().click();
  await expect(body.locator("strong").first()).toHaveText("Loud");
  await expect(body.locator("li")).toHaveText("point");
  await expect(body.locator('a[href="https://northquay.co"]')).toHaveText("our site");
  await expect(body.locator("img[data-cid]")).toHaveJSProperty("naturalWidth", 10);
  await expect(body.locator("span", { hasText: "red" }).first()).toHaveCSS("font-size", "32px");
  await body.click();
  await ana.keyboard.press("ControlOrMeta+Enter");
  await expect(form).toBeHidden();
  await expect(ana.getByRole("status")).toContainText("Message sent.", { timeout: 30_000 });
  expect(refused).toEqual([]);

  const harriet = await signIn(browser, "owner@northquay.co");
  await row(harriet, subject).click({ timeout: 30_000 });
  const read = harriet.frameLocator('iframe[title="Message body"], iframe').first();
  await expect(read.locator("strong").first()).toHaveText("Loud");
  await expect(read.locator("img")).toHaveJSProperty("naturalWidth", 10);
  await harriet.getByRole("button", { name: "Reply", exact: true }).last().click();
  const reply = harriet.locator("form", { has: harriet.getByLabel("Message", { exact: true }) });
  await reply.getByLabel("Message", { exact: true }).pressSequentially("Got it.");
  await reply.getByRole("button", { name: "Show quoted text" }).click();
  const quoted = reply.frameLocator("iframe");
  await expect(quoted.locator("strong").first()).toHaveText("Loud");
  await reply.getByRole("button", { name: "Send", exact: true }).click();
  await expect(harriet.getByRole("status")).toContainText("Message sent.", { timeout: 30_000 });
  await ana.goto("/mail/inbox");
  await row(ana, subject).click({ timeout: 30_000 });
  const answer = ana.locator("iframe").last().contentFrame();
  await expect(answer.locator("blockquote strong").first()).toHaveText("Loud");
  await expect(answer.locator("blockquote img")).toHaveJSProperty("naturalWidth", 10);
});
