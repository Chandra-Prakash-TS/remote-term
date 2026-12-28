import { defineConfig } from 'vite'

// `npm run dev -- --host` serves the UI with hot reload; /ws goes to the local daemon.
export default defineConfig({
  build: { outDir: '../cmd/rt/webdist', emptyOutDir: true },
  server: { proxy: { '/ws': { target: 'ws://localhost:7681', ws: true } } },
})
