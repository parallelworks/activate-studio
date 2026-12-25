import type { Plugin } from 'vite'
import { posix } from 'node:path'

/** Sends each part of the page that loads on first use, and fails to, to
 *  web/src/partLoad.ts (partAgain), which loads it again once the Studio
 *  answers or says it cannot come. The import stays as written, so Vite
 *  still loads the part's stylesheets and preloads its files; only a
 *  failure takes the other way. A worker's imports, where partAgain is
 *  not set, fail as before. */
export function partRetry(): Plugin {
  return {
    name: 'part-retry',
    apply: 'build',
    renderDynamicImport({ chunk, targetChunk }) {
      if (!chunk || !targetChunk) return null
      let spec = posix.relative(posix.dirname(chunk.fileName), targetChunk.fileName)
      if (!spec.startsWith('.')) spec = './' + spec
      return {
        left: 'import(',
        right: `).catch(e=>globalThis.__studioPartAgain?globalThis.__studioPartAgain(e,${JSON.stringify(spec)},import.meta.url):Promise.reject(e))`,
      }
    },
  }
}

