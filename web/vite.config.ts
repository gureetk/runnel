// SPDX-License-Identifier: GPL-3.0-or-later
// How the web interface is built (docs/02-architecture.md, section 12).
// `npm run dev` serves it from Vite with the API passed on to a running
// server: RUNNEL_DEV_SERVER, or http://127.0.0.1:8610.
import { svelte } from '@sveltejs/vite-plugin-svelte'
import { defineConfig } from 'vite'

const server = process.env.RUNNEL_DEV_SERVER ?? 'http://127.0.0.1:8610'

export default defineConfig({
  plugins: [svelte()],
  build: {
    outDir: 'dist',
    assetsDir: 'assets',
    // scripts/pack.mjs reads it to find what the first page loads.
    manifest: true,
    // Every asset is a file of its own: an inlined data: address would need
    // the content policy to allow data:, which it does not.
    assetsInlineLimit: 0,
    // Every browser the web interface supports preloads modules itself.
    modulePreload: { polyfill: false },
    sourcemap: false,
  },
  // The subtitle renderer's worker is a module, and imports others.
  worker: { format: 'es' },
  server: {
    proxy: { '/api': server },
  },
})
