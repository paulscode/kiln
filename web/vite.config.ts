import { fileURLToPath } from 'node:url'
import { defineConfig, type ProxyOptions } from 'vite'
import { svelte } from '@sveltejs/vite-plugin-svelte'
import { kilnMock } from './mock/plugin.ts'

// By default `vite dev` and `vite preview` serve a mock of the whole API (see mock/).
// Point KILN_API at a running daemon to use the real thing instead:
//   KILN_API=http://192.168.1.50:8371 npm run dev
const api = process.env.KILN_API

const proxy: Record<string, ProxyOptions> | undefined = api
  ? { '/api': { target: api, changeOrigin: true, ws: false } }
  : undefined

export default defineConfig({
  plugins: [svelte(), ...(api ? [] : [kilnMock()])],
  resolve: {
    alias: { $lib: fileURLToPath(new URL('./src/lib', import.meta.url)) },
  },
  server: { port: 5173, strictPort: false, proxy },
  preview: { port: 4173, strictPort: false, proxy },
  build: {
    target: 'es2022',
    sourcemap: false,
    assetsInlineLimit: 2048,
  },
})
