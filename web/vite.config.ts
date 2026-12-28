import react from "@vitejs/plugin-react";
import { defineConfig } from "vite";

export default defineConfig({
  plugins: [react()],
  // The content security policy allows fonts only as files.
  build: { assetsInlineLimit: (file) => (file.endsWith(".woff2") ? false : undefined) },
  server: { proxy: { "/api": "http://localhost:8080" } },
});
