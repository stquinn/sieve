import { defineConfig } from 'vitest/config'
import { fileURLToPath } from 'node:url'

export default defineConfig({
  resolve: {
    // The import map's specifier for the Wails runtime, which only the desktop
    // app serves: a fake of it.
    alias: { '@wailsio/runtime': fileURLToPath(new URL('./test/helpers/wails-runtime.js', import.meta.url)) },
  },
  test: {
    environment: 'happy-dom',
    // No test reaches the network: a script, a stylesheet or a frame the page
    // asks for fails to load, as from a server that is not there.
    environmentOptions: {
      happyDOM: {
        settings: { disableJavaScriptFileLoading: true, disableCSSFileLoading: true, disableIframePageLoading: true },
      },
    },
    include: ['test/**/*.test.js'],
    setupFiles: ['test/setup.js'],
  },
})
