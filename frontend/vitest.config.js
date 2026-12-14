import { defineConfig } from 'vitest/config'
import { fileURLToPath } from 'node:url'

export default defineConfig({
  resolve: {
    // The import map's specifier for the Wails runtime, which only the desktop
    // app serves.
    alias: { '@wailsio/runtime': fileURLToPath(new URL('./test/helpers/wails-runtime-absent.js', import.meta.url)) },
  },
  test: {
    environment: 'happy-dom',
    include: ['test/**/*.test.js'],
    setupFiles: ['test/setup.js'],
  },
})
