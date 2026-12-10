import { defineConfig, devices } from "@playwright/test";

// The suite runs against a complete server on a throwaway database (Docker
// required): TestE2EServer in internal/api, which serves the built frontend.
// Build it first with `pnpm build`.
const port = Number(process.env.MAILSAIL_E2E_PORT ?? 4777);

export default defineConfig({
  testDir: "e2e",
  timeout: 90_000,
  expect: { timeout: 15_000 },
  workers: 1,
  forbidOnly: !!process.env.CI,
  reporter: process.env.CI ? [["list"], ["html", { open: "never" }]] : "list",
  use: { baseURL: `http://localhost:${port}`, extraHTTPHeaders: { Origin: `http://localhost:${port}` }, locale: "en-US", timezoneId: "UTC", trace: "retain-on-failure" },
  projects: [{ name: "chromium", use: { ...devices["Desktop Chrome"], viewport: { width: 1440, height: 900 } } }],
  webServer: {
    command: "go test -tags integration -count=1 -timeout 0 -run '^TestE2EServer$' ./internal/api/",
    cwd: "..",
    env: { MAILSAIL_E2E_ADDR: `localhost:${port}` },
    url: `http://localhost:${port}/healthz`,
    timeout: 600_000,
    reuseExistingServer: !process.env.CI,
    stdout: "pipe",
  },
});
