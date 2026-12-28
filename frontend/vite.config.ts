import { defineConfig, type Plugin } from 'vite'
import react from '@vitejs/plugin-react'
import tailwindcss from '@tailwindcss/vite'
import { VitePWA } from 'vite-plugin-pwa'
import { resolve } from 'path'
import { rmSync } from 'fs'

/** Strips public/mockServiceWorker.js from production dist builds while keeping it in dev. */
function excludeMswInProd(): Plugin {
  let outDir = 'dist'
  let isBuild = false
  return {
    name: 'exclude-msw-in-prod',
    configResolved(cfg) {
      outDir = cfg.build.outDir
      isBuild = cfg.command === 'build'
    },
    closeBundle() {
      if (isBuild) {
        rmSync(resolve(import.meta.dirname, outDir, 'mockServiceWorker.js'), { force: true })
      }
    },
  }
}

export default defineConfig({
  plugins: [
    react(),
    tailwindcss(),
    excludeMswInProd(),
    VitePWA({
      registerType: 'autoUpdate',
      injectRegister: 'auto',
      workbox: {
        globPatterns: ['**/*.{js,css,html,ico,png,svg,woff2}'],
        globIgnores: ['**/mockServiceWorker.js'],
        runtimeCaching: [
          {
            urlPattern: /^\/v1\/journeys\/[^/]+\/summary/,
            handler: 'NetworkOnly',
          },
          {
            urlPattern: /^\/v1\/stations/,
            handler: 'NetworkOnly',
          },
        ],
        navigateFallback: '/index.html',
      },
      manifest: false, // served from public/manifest.json
    }),
  ],
  resolve: {
    alias: { '@': resolve(import.meta.dirname, './src') },
  },
  optimizeDeps: {
    exclude: ['msw/browser'],
  },
  server: {
    proxy: {
      '/v1': process.env.VITE_DEV_PROXY_TARGET ?? 'http://localhost:8080',
      '/health': process.env.VITE_DEV_PROXY_TARGET ?? 'http://localhost:8080',
      '/readyz': process.env.VITE_DEV_PROXY_TARGET ?? 'http://localhost:8080',
    },
  },
})
