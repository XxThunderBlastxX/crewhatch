import tailwind from "@tailwindcss/vite";
import react from "@vitejs/plugin-react";
import { defineConfig } from "vite";
import { licences } from "./licences";

export default defineConfig({
  plugins: [react(), tailwind(), licences()],
  build: { chunkSizeWarningLimit: 900 },
  server: {
    port: 5173,
    // The Go server checks where requests come from, so the proxy keeps the
    // host the browser used.
    proxy: { "/api": { target: "http://127.0.0.1:8080", ws: true, changeOrigin: false } },
  },
});
