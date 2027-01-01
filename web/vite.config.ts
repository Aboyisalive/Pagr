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
      includeManifestIcons: false,
      manifest: {
        name: "PaGR",
        short_name: "PaGR",
        description: "Your study and research notebook",
        lang: "en",
        // Installed PWA launches straight into the notebooks home,
        // not the marketing landing page.
        start_url: "/app",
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
            purpose: "any",
          },
          {
            src: "pwa-512x512.png",
            sizes: "512x512",
            type: "image/png",
            purpose: "any",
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
          // Install icons are fetched by the browser at install time;
          // precaching the 512s only bloats every shell update.
          "**/pwa-512x512.png",
          "**/maskable-512x512.png",
          "**/three.module-*.js",
          "**/pdf-*.js",
          "**/pdf.worker*.js",
          // On-device engines (F9): large, lazy, and their weights
          // are cached by the engines themselves — never precache
          // them. That covers the WebGPU engine, the WASM/CPU
          // fallback for browsers without WebGPU (Firefox on Linux),
          // both workers, and the ONNX Runtime WASM binaries.
          "**/web-llm*.js",
          "**/transformers*.js",
          "**/worker-*.js",
          "**/wasmWorker-*.js",
          // Voice capture (Phase 1C): flag-gated and lazy; the
          // modal, its queue and the Whisper worker load only when
          // the mic is opened on a voice-enabled deployment.
          "**/VoiceCaptureModal-*.js",
          "**/ChatDictation-*.js",
          "**/whisperWorker-*.js",
          "**/queue-*.js",
          "**/ort-wasm-*.mjs",
          "**/*.wasm",
        ],
        navigateFallbackDenylist: [/^\/api\//],
        // NetworkOnly for every method, not just GET.
        runtimeCaching: (
          ["GET", "POST", "PUT", "PATCH", "DELETE"] as const
        ).map((method) => ({
          urlPattern: /^https?:\/\/[^/]+\/api\//,
          handler: "NetworkOnly" as const,
          method,
        })),
      },
    }),
  ],
  worker: {
    format: "es",
  },
  build: {
    rollupOptions: {
      output: {
        manualChunks: (id: string) => {
          // On-device engines first: their chunk names must stay
          // exactly web-llm*/transformers* so the PWA precache
          // exclusions above keep targeting them, and they must
          // never merge into a vendor chunk the shell loads upfront.
          if (id.includes("@mlc-ai/web-llm")) return "web-llm";
          if (
            id.includes("@huggingface/transformers") ||
            id.includes("onnxruntime-web")
          )
            return "transformers";
          if (!id.includes("node_modules")) return undefined;
          // Editor: only reachable through the lazy NotesPanel, so
          // Tiptap/ProseMirror stay out of the workspace and initial
          // chunks and load with notes.
          if (id.includes("@tiptap/") || id.includes("prosemirror-"))
            return "tiptap";
          // Stable vendor splits for cacheability: app-code deploys
          // should not bust React/router/query/i18n in every cache.
          // Deliberately selective rather than "all node_modules":
          // three.js and pdf.js are lazy chunks with their own
          // precache exclusions, and lucide icons are tree-shaken
          // per route — forcing any of those into a shared vendor
          // chunk would pull them (or unused icons) into the
          // initial load.
          if (/node_modules\/(react|react-dom|scheduler)\//.test(id))
            return "vendor-react";
          if (
            /node_modules\/(react-router|react-router-dom|cookie|set-cookie-parser)\//.test(
              id,
            )
          )
            return "vendor-router";
          if (id.includes("@tanstack/")) return "vendor-query";
          if (/node_modules\/(i18next|react-i18next)\//.test(id))
            return "vendor-i18n";
          if (
            /node_modules\/(zustand|clsx|tailwind-merge|class-variance-authority|openapi-fetch)\//.test(
              id,
            ) ||
            id.includes("@radix-ui/")
          )
            return "vendor";
          return undefined;
        },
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
