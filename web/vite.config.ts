import { fileURLToPath } from "node:url"

import tailwindcss from "@tailwindcss/vite"
import react from "@vitejs/plugin-react"
import { defineConfig } from "vite"

// base "./" and hash routes keep every URL relative, so the app works under a proxy's path prefix.
export default defineConfig({
  base: "./",
  plugins: [react(), tailwindcss()],
  resolve: { alias: { "@": fileURLToPath(new URL("./src", import.meta.url)) } },
  build: { outDir: "../internal/webui/dist", emptyOutDir: true, assetsInlineLimit: 0 },
  // "just web-dev" serves the app and passes API calls to a locally running server.
  server: { proxy: { "/ui/api": process.env.RSS2TORZNAB_DEV ?? "http://127.0.0.1:8080" } },
})
