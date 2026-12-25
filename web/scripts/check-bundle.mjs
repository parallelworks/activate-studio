// Checks the built bundle (web/dist) for assignments to a name no enclosing
// scope declares. A module is strict, so each is a ReferenceError when it
// runs. The source can be right and the bundle wrong: esbuild 0.25's
// minifier, lowering ||=, ??= or &&= for an older target, dropped the
// declaration of a variable whose only uses were in one, and xterm's
// requestMode became `(void 0||(n={}))` with no n, which left the terminal
// blank once a program asked it a mode.
//
// Usage: node scripts/check-bundle.mjs [dist]   (default: web/dist)
// Exits 1 and names each chunk, name and place when it finds one.
import { readdirSync, readFileSync, statSync } from 'node:fs'
import { dirname, join, relative } from 'node:path'
import { fileURLToPath } from 'node:url'
import { parse } from '@babel/parser'
import traverseModule from '@babel/traverse'

const traverse = traverseModule.default ?? traverseModule
const web = join(dirname(fileURLToPath(import.meta.url)), '..')
const dist = process.argv[2] ?? join(web, 'dist')

const files = []
const walk = d => {
  for (const n of readdirSync(d)) {
    const p = join(d, n)
    if (statSync(p).isDirectory()) walk(p)
    else if (/\.m?js$/.test(n)) files.push(p)
  }
}
walk(join(dist, 'assets'))
if (files.length === 0) {
  console.error(`check-bundle: no chunks under ${join(dist, 'assets')}; run the build first`)
  process.exit(1)
}

let found = 0
for (const f of files.sort()) {
  const code = readFileSync(f, 'utf8')
  let ast
  try {
    ast = parse(code, { sourceType: 'module', errorRecovery: false })
  } catch (e) {
    console.error(`${relative(dist, f)}: not parsed as a module: ${e.message}`)
    found++
    continue
  }
  const report = (path, name) => {
    const at = path.node.start ?? 0
    const near = code.slice(Math.max(0, at - 60), at + 60).replace(/\s+/g, ' ')
    console.error(`${relative(dist, f)}: assignment to undeclared ${name} at ${at}: ...${near}...`)
    found++
  }
  traverse(ast, {
    AssignmentExpression(path) {
      const left = path.node.left
      if (left.type === 'Identifier' && !path.scope.hasBinding(left.name, true)) report(path, left.name)
    },
    UpdateExpression(path) {
      const arg = path.node.argument
      if (arg.type === 'Identifier' && !path.scope.hasBinding(arg.name, true)) report(path, arg.name)
    },
  })
}
if (found) {
  console.error(`check-bundle: ${found} found in ${files.length} chunks`)
  process.exit(1)
}
console.log(`check-bundle: ${files.length} chunks, no assignment to an undeclared name`)
