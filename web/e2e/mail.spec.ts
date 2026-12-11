import { expect, test } from "@playwright/test";

import { row, signIn } from "./helpers";

// M4 acceptance 9: sign in → compose → send (through a relay that delivers
// back to the server) → receive → reply → archive → search.
test("a conversation from compose to search", async ({ browser }) => {
  const subject = `Quarterly plan ${Date.now()}`;

  const harriet = await signIn(browser, "owner@northquay.co");
  await harriet.getByRole("button", { name: "Compose", exact: true }).click();
  const compose = harriet.getByRole("form", { name: "New message" });
  await compose.getByLabel("To", { exact: true }).fill("ana@northquay.co");
  await compose.getByLabel("Subject", { exact: true }).fill(subject);
  await compose.getByLabel("Message", { exact: true }).fill("Here is the plan for next quarter.");
  await compose.getByRole("button", { name: "Send", exact: true }).click();
  await expect(compose).toBeHidden();
  // Undo send holds the message for 10 seconds by default.
  await expect(harriet.getByRole("status")).toContainText("Message sent.", { timeout: 30_000 });

  // Ana's inbox updates by push, without a reload.
  const ana = await signIn(browser, "ana@northquay.co");
  await row(ana, subject).click({ timeout: 30_000 });
  await expect(ana.getByRole("heading", { name: subject })).toBeVisible();
  await expect(ana.frameLocator("iframe").first().getByText("Here is the plan for next quarter.")).toBeVisible();
  await ana.getByRole("button", { name: "Reply", exact: true }).click();
  const reply = ana.getByRole("form", { name: "New message" });
  await expect(reply.getByLabel("To", { exact: true })).toHaveValue(/harriet@northquay\.co/);
  await expect(reply.getByLabel("Subject", { exact: true })).toHaveValue(`Re: ${subject}`);
  await reply.getByLabel("Message", { exact: true }).press("ControlOrMeta+Home");
  await reply.getByLabel("Message", { exact: true }).pressSequentially("Looks good. 计划没问题。\n");
  await reply.getByRole("button", { name: "Send", exact: true }).click();
  await expect(ana.getByRole("status")).toContainText("Message sent.", { timeout: 30_000 });

  // Harriet gets the reply in the same conversation, and archives it.
  await row(harriet, `Re: ${subject}`).click({ timeout: 30_000 });
  await expect(harriet.getByText("2 messages in this conversation")).toBeVisible();
  // The reader's button: rows in the list have their own, which come first.
  await harriet.getByRole("button", { name: "Archive", exact: true }).last().click();
  await expect(row(harriet, subject)).toHaveCount(0);

  // Search finds it in the archive, by sender and English or Chinese words.
  // Each search waits for its own address. The page puts the previous
  // query back in the box when it renders that query's address, which can
  // land just after the next one is typed, so the search is retried.
  const searchFor = async (q: string) => {
    await expect(async () => {
      await harriet.getByLabel("Search mail").fill(q);
      await harriet.getByLabel("Search mail").press("Enter");
      await harriet.waitForURL((u) => u.searchParams.get("q") === q, { timeout: 2_000 });
    }).toPass({ timeout: 20_000 });
  };
  for (const q of [`from:ana subject:quarterly`, "计划", "looks good is:read"]) {
    await searchFor(q);
    await expect(row(harriet, `Re: ${subject}`)).toBeVisible();
  }
  await searchFor("from:nobody@example.org");
  await expect(harriet.getByText("No messages match your search.")).toBeVisible();
});
