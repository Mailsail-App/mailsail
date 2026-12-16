import { createHash } from "node:crypto";

import { expect, test } from "@playwright/test";

import { password } from "./helpers";

test("an AI tool connects by signing in, and is disconnected", async ({ page, request, baseURL }) => {
  // The tool: it knows the /mcp address and nothing else.
  const redirect = "https://tool.example/callback";
  const ping = (headers: Record<string, string> = {}) => request.post("/mcp", { headers, data: { jsonrpc: "2.0", id: 1, method: "tools/list" } });
  const challenge = (await ping()).headers()["www-authenticate"] ?? "";
  const resource = await (await request.get(new URL(/resource_metadata="([^"]+)"/.exec(challenge)![1]!).pathname)).json();
  const server = await (await request.get("/.well-known/oauth-authorization-server")).json();
  expect(resource.authorization_servers).toEqual([server.issuer]);
  const path = (u: string) => new URL(u).pathname;
  const { client_id } = await (
    await request.post(path(server.registration_endpoint), { data: { client_name: "Example Tool", redirect_uris: [redirect], token_endpoint_auth_method: "none" } })
  ).json();
  const verifier = "v".repeat(50);
  const query = new URLSearchParams({
    client_id,
    redirect_uri: redirect,
    response_type: "code",
    scope: resource.scopes_supported.join(" "),
    state: "xyz",
    code_challenge: createHash("sha256").update(verifier).digest("base64url"),
    code_challenge_method: "S256",
    resource: resource.resource,
  });

  // The person: signs in on the way, chooses, allows.
  await page.route("https://tool.example/**", (r) => r.fulfill({ contentType: "text/html", body: "connected" }));
  await page.goto(`${path(server.authorization_endpoint)}?${query}`);
  await page.getByLabel("Email").fill("owner@northquay.co");
  await page.getByLabel("Password").fill(password);
  await page.getByRole("button", { name: "Sign in", exact: true }).click();
  await expect(page.getByRole("heading", { name: "Allow Example Tool to use your mail?" })).toBeVisible();
  await expect(page.getByText("tool.example")).toBeVisible();
  const access = page.getByRole("combobox", { name: "Access", exact: true });
  await expect(access).toContainText("Read and draft"); // never sending by default
  await access.click();
  await page.getByRole("option", { name: "Read only", exact: true }).click();
  await page.getByRole("button", { name: "Allow" }).click();
  await page.waitForURL(/^https:\/\/tool\.example\//);
  const back = new URL(page.url()).searchParams;
  expect(back.get("state")).toBe("xyz");

  const tokens = await (
    await request.post(path(server.token_endpoint), {
      form: { grant_type: "authorization_code", code: back.get("code")!, redirect_uri: redirect, code_verifier: verifier, client_id },
    })
  ).json();
  const headers = { Authorization: `Bearer ${tokens.access_token}` };
  const names = (await (await ping(headers)).json()).result.tools.map((t: { name: string }) => t.name);
  expect(names).toContain("read_message");
  expect(names).not.toContain("send_message");

  // It is listed, and removing it cuts it off.
  await page.goto(`${baseURL}/account/security`);
  const row = page.getByRole("listitem").filter({ hasText: "Example Tool" });
  await row.getByRole("button", { name: "Remove" }).click();
  await expect(row).toBeHidden();
  expect((await ping(headers)).status()).toBe(401);
});
