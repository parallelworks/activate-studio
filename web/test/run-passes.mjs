// `pnpm test`: the suite, then the suite again on an engine whose Intl is
// broken as on RHEL 9 (vitest.rhel9.config.ts). The first pass notes which
// files used what that engine lacks (test/intlTrace.setup.ts); the second
// skips only the files that recorded using none of it, and runs every other
// file, including any that recorded nothing. Arguments go to both passes.
import { spawnSync } from 'node:child_process'
import { mkdtempSync, readdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { dirname, join, relative, sep } from 'node:path'
import { fileURLToPath } from 'node:url'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
// The CLI vitest's package names as its bin, as `vitest` on the command line runs.
const pkg = join(root, 'node_modules', 'vitest')
const bin = JSON.parse(readFileSync(join(pkg, 'package.json'), 'utf8')).bin
const vitest = join(pkg, typeof bin === 'string' ? bin : bin.vitest)
const args = process.argv.slice(2)
const trace = mkdtempSync(join(tmpdir(), 'studio-intl-trace-'))

const run = (extra, env) => {
  const r = spawnSync(process.execPath, [vitest, 'run', ...extra, ...args], { cwd: root, stdio: 'inherit', env: { ...process.env, ...env } })
  return r.status ?? 1
}

let code
try {
  code = run([], { VITEST_INTL_TRACE: trace })
  if (code === 0) {
    const notes = readdirSync(trace).filter(n => n.endsWith('.json')).map(n => JSON.parse(readFileSync(join(trace, n), 'utf8')))
    // Paths the exclude list takes as they are: no glob characters.
    const skip = notes.filter(n => n.used.length === 0).map(n => relative(root, n.file).split(sep).join('/')).filter(p => /^[\w./-]+$/.test(p)).sort()
    const list = join(trace, 'untouched.txt')
    writeFileSync(list, skip.join('\n'))
    console.log(`\nRHEL 9 pass: ${notes.length - skip.length} of ${notes.length} files used NumberFormat, PluralRules, ListFormat or toLocaleString and run again; ${skip.length} did not.\n`)
    code = run(['--config', 'vitest.rhel9.config.ts', '--passWithNoTests'], { VITEST_INTL_UNTOUCHED: list })
  }
} finally {
  rmSync(trace, { recursive: true, force: true })
}
process.exit(code)
