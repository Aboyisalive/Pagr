// SPDX-License-Identifier: AGPL-3.0-only
import tailwindcss from "@tailwindcss/vite";
import react from "@vitejs/plugin-react";
import { fileURLToPath } from "node:url";
import { VitePWA } from "vite-plugin-pwa";
import { defineConfig } from "vitest/config";

// https://vite.dev/config/
export default defineConfig({
  plugins: [
    react(),
    tailwindcss(),
    VitePWA({
      registerType: "autoUpdate",
      manifest: {
        name: "PaGR",
        short_name: "PaGR",
        description: "Your study and research notebook",
        lang: "en",
        start_url: "/",
        scope: "/",
        display: "standalone",
        // Brand tokens (src/styles/tokens.css): dark background.
        background_color: "#1A0508",
        theme_color: "#1A0508",
        icons: [
          {
            src: "pwa-192x192.png",
            sizes: "192x192",
            type: "image/png",
          },
          {
            src: "pwa-512x512.png",
            sizes: "512x512",
            type: "image/png",
          },
          {
            src: "maskable-512x512.png",
            sizes: "512x512",
            type: "image/png",
            purpose: "maskable",
          },
        ],
      },
      workbox: {
        // App shell only. The service worker must never cache or
        // intercept API responses: they hold user data (and the OAuth
        // callbacks live under /api too).
        navigateFallback: "/index.html",
        // The lazy three.js tunnel chunk is landing decoration and
        // the PDF.js chunk only loads when a source is opened; do
        // not precache either into the installed app shell.
        globIgnores: [
          "**/three.module-*.js",
          "**/pdf-*.js",
          "**/pdf.worker*.js",
          // On-device engine (F9): large, lazy, and its weights are
          // cached by the engine itself — never precache it.
          "**/web-llm*.js",
          "**/worker-*.js",
          "**/*.wasm",
        ],
        navigateFallbackDenylist: [/^\/api\//],
        // NetworkOnly for every method, not just GET.
        runtimeCaching: (["GET", "POST", "PUT", "PATCH", "DELETE"] as const).map(
          (method) => ({
            urlPattern: /^https?:\/\/[^/]+\/api\//,
            handler: "NetworkOnly" as const,
            method,
          }),
        ),
      },
    }),
  ],
  worker: {
    format: "es",
  },
  build: {
    rollupOptions: {
      output: {
        // Name the lazy on-device engine chunk so the PWA precache
        // exclusion above can target it exactly.
        manualChunks: (id: string) =>
          id.includes("@mlc-ai/web-llm") ? "web-llm" : undefined,
      },
    },
  },
  resolve: {
    alias: {
      "@": fileURLToPath(new URL("./src", import.meta.url)),
    },
  },
  server: {
    host: "0.0.0.0",
    port: 5173,
    proxy: {
      "/api": "http://localhost:8080",
    },
  },
  preview: {
    host: "0.0.0.0",
    port: 5173,
    proxy: {
      "/api": "http://localhost:8080",
    },
  },
  test: {
    environment: "jsdom",
    include: ["src/**/*.test.{ts,tsx}"],
    setupFiles: ["./src/test/setup.ts"],
  },
});
