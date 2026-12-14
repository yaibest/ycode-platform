import tailwindcss from '@tailwindcss/vite'
import react from '@vitejs/plugin-react'
import path from 'node:path'
import { defineConfig } from 'vite'

// The platform's web app. `pnpm build` writes dist/, which the Go binary embeds (web/embed.go).
// `pnpm dev` serves it with /api proxied to a running platform (PLATFORM, default https://127.0.0.1:8443).
export default defineConfig({
  plugins: [react(), tailwindcss()],
  resolve: { alias: { '@': path.resolve(import.meta.dirname, 'src') } },
  build: { outDir: 'dist', emptyOutDir: true, assetsDir: 'assets', sourcemap: false },
  server: {
    // (the Host kept: the platform's same-site check compares it with the page's Origin)
    proxy: { '/api': { target: process.env.PLATFORM ?? 'https://127.0.0.1:8443', changeOrigin: false, secure: false } },
  },
})
