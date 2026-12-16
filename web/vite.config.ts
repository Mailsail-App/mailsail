import tailwindcss from "@tailwindcss/vite";
import react from "@vitejs/plugin-react";
import { fileURLToPath } from "node:url";
import { defineConfig } from "vitest/config";

const backend = process.env.MAILSAIL_DEV_BACKEND ?? "http://localhost:8080";

export default defineConfig({
  plugins: [react(), tailwindcss()],
  resolve: { alias: { "@": fileURLToPath(new URL("./src", import.meta.url)) } },
  build: {
    // The Go binary embeds this directory (see internal/webui).
    outDir: "../internal/webui/dist",
    emptyOutDir: true,
    // The CSP is default-src 'self': nothing may be inlined as a data: URL.
    assetsInlineLimit: 0,
  },
  server: {
    proxy: Object.fromEntries(
      ["/api", "/jmap", "/healthz", "/readyz", "/.well-known", "/mcp", "/oauth/token", "/oauth/register", "/oauth/revoke"].map((path) => [path, backend]),
    ),
  },
  test: {
    environment: "node",
    include: ["src/**/*.test.{ts,tsx}"],
  },
});
