import { defineConfig } from 'vitest/config'
import react from '@vitejs/plugin-react'

export default defineConfig({
  plugins: [react()],
  test: {
    environment: 'jsdom',
    // The trace comes first, to see what the app's modules do as they load;
    // it does nothing unless test/run-passes.mjs turns it on.
    setupFiles: ['./test/intlTrace.setup.ts', './test/setup.ts'],
    include: ['test/**/*.test.{ts,tsx}'],
    // Node 25+ defines its own localStorage global, unusable without
    // --localstorage-file, and it shadows jsdom's.
    execArgv: ['--no-experimental-webstorage'],
    // Processed by Vite rather than loaded by Node, so the CSS its lazily
    // loaded Markdown renderer imports (KaTeX's) does not fail a test run.
    server: { deps: { inline: ['@parallelworks/ui'] } },
  },
})
