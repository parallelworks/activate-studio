import { readdirSync, readFileSync, statSync } from 'node:fs'
import { join, relative, resolve } from 'node:path'
import { parse } from '@babel/parser'
import traverseModule, { type NodePath } from '@babel/traverse'
import type * as t from '@babel/types'
import { describe, expect, it } from 'vitest'

// Every request in web/src that can end at a library's computer and that
// the page sends by itself (from an effect, a store, a timer, a stream's
// end, a listener of no person's input, or as something is drawn) must say
// so (X-Studio-Auto): the server takes any other as something the person
// did, which tries a computer that refused the sign-in
// (server-go/internal/remote/unreached.go, ActOfRequest). This reads the
// sources, finds each fetch and each call of an api.ts or transferApi.ts
// helper, works out what starts it, and fails on one the page starts that
// is not marked and not in ALLOWED below.

const traverse = ((traverseModule as unknown as { default?: typeof traverseModule }).default ?? traverseModule) as typeof traverseModule

const SRC = resolve(__dirname, '../src')

/** Requests that can end at a library's computer: a path read in a
 *  library, a search or query, a lookup of cited paths, a library on
 *  another computer, transfers, a session's folder shortcuts. */
const REMOTE = [
  /^\/api\/kb\/(?!history\b)/,
  /^\/api\/search\b/,
  /^\/api\/query\b(?!\/saved)/,
  /^\/api\/libraries\/cited\b/,
  /^\/api\/libraries\/[^/]+\/(?:skip|tree)/,
  // known says what the Studio knows and asks no computer (#1691); the
  // pw systems and the ssh hosts are listed from this computer.
  /^\/api\/user-libraries\/(?!known\b|pw\/systems\b|ssh\/hosts\b)/,
  /^\/api\/transfers\//,
  /^\/api\/chat\/pwcode\/start\/machines\//,
]
const remoteUrl = (u: string) => REMOTE.some(r => r.test(u))

/** Requests sent with a body that read and change nothing. Any other with
 *  a method that writes (an upload, a save, a copy, a Check) is made for a
 *  person's press, whatever runs it on the way (a queue, a retry). */
const READ_POSTS = [/^\/api\/libraries\/cited\b/, /^\/api\/search\b/, /^\/api\/query\b/, /^\/api\/user-libraries\/warm\b/, /^\/api\/transfers\/plan\b/]
const readPost = (u: string) => READ_POSTS.some(r => r.test(u))

/** Requests the page starts that are left as the person's, and why. Keyed
 *  `file: call`, as the failure names them. */
const ALLOWED: Record<string, string> = {
  'cloudHome.ts: api.libraryGone': 'GET /api/user-libraries/there is a person\'s act only for the libraries its ?try= names, whose Check was pressed; it tries nothing else (server-go/internal/userlibs/there.go).',
  'components/Viewer.tsx: api.file': 'the file the person opened',
  'components/Viewer.tsx: fetch /api/kb/pdf-info': 'the pages of the file the person opened',
  'components/Viewer.tsx: api.officePreview': 'the outline of the file the person opened',
  'components/Viewer.tsx: api.textFile': 'the text of the file the person pressed Edit on, or opened to edit',
  'components/SheetWorkbook.tsx: api.sheet': 'the sheet the person opened or chose',
  'components/ApplyToFolder.tsx: fetch /api/kb/tree': 'the folder the person went to, in the dialog they opened',
  'components/TagMenu.tsx: api.tagsFor': 'the labels of the files the person chose, as the menu they opened shows them',
  'components/ShareDialog.tsx: api.spaceShares': 'the shares of a folder, as the Share dialog the person opened shows them',
  'components/ShareNameField.tsx: api.shareNames': 'the names to share with, in the Share dialog the person opened',
  'components/EditSession.tsx: api.textFile': 'what is there now, after a save the person made met a file made again (the look as it changes elsewhere is marked)',
  'views/SearchView.tsx: api.search': 'a search the person sent: from the box, from the bar (ade:search), or a search link they opened',
  'views/QueryView.tsx: fetch /api/query': 'a query the person ran from another page (ade-run-query)',
}

/* ---- the sources ---- */

function files(dir: string): string[] {
  return readdirSync(dir).flatMap(n => {
    const p = join(dir, n)
    if (statSync(p).isDirectory()) return files(p)
    return /\.tsx?$/.test(n) && !n.endsWith('.d.ts') ? [p] : []
  })
}

const parsed = new Map<string, t.File>()
function ast(file: string): t.File {
  let a = parsed.get(file)
  if (!a) {
    a = parse(readFileSync(file, 'utf8'), { sourceType: 'module', plugins: ['typescript', 'jsx'], errorRecovery: true })
    parsed.set(file, a)
  }
  return a
}

/** The text a url expression starts with: a literal, a template's first
 *  part, or withLibrary(...) of one. */
function urlStart(n: t.Node | undefined | null): string | null {
  if (!n) return null
  if (n.type === 'StringLiteral') return n.value
  if (n.type === 'TemplateLiteral') return n.quasis[0]?.value.cooked ?? null
  if (n.type === 'BinaryExpression' && n.operator === '+') return urlStart(n.left)
  if (n.type === 'CallExpression' && n.arguments.length) return urlStart(n.arguments[0] as t.Node)
  return null
}

/** The url a const or a url-making function of the file gives, where a
 *  fetch is handed one: `const url = ...`, `const urlOf = (x) => \`...\``. */
function builtUrl(at: NodePath, n: t.Node | undefined): string | null {
  const id = n?.type === 'Identifier' ? n.name : n?.type === 'CallExpression' && n.callee.type === 'Identifier' ? n.callee.name : null
  const decl = id ? at.scope.getBinding(id)?.path.node : null
  if (decl?.type !== 'VariableDeclarator' || !decl.init) return null
  const init = decl.init
  if (n?.type === 'CallExpression' && (init.type === 'ArrowFunctionExpression' || init.type === 'FunctionExpression')) return init.body.type === 'BlockStatement' ? null : urlStart(init.body)
  return urlStart(init)
}

/** Every url a function's body names. */
function urlsIn(path: NodePath): string[] {
  const out: string[] = []
  path.traverse({
    StringLiteral(p) { if (p.node.value.startsWith('/api/')) out.push(p.node.value) },
    TemplateLiteral(p) { const s = p.node.quasis[0]?.value.cooked; if (s?.startsWith('/api/')) out.push(s) },
  })
  return out
}

const AUTO_MARK = /AUTO_REQUEST|readAnswer\(|getJson<[^>]*>\([^)]*,\s*(?:undefined|signal|[a-z]+),\s*true\)/

/* ---- the helpers of api.ts and transferApi.ts ---- */

const SENDS = /\bfetch\(|\b(?:getJson|postJson|putJson|sendJson|uploadCall|sendUpdates|readAnswer|jget|jsend|request)\b|XMLHttpRequest/
const SHARED_READS = new Set(['/api/kb/stats', '/api/tags'])

interface Helper { urls: string[]; auto: 'always' | 'never' | number; writes: boolean }

function helpers(file: string, name: string): Map<string, Helper> {
  const out = new Map<string, Helper>()
  traverse(ast(file), {
    VariableDeclarator(p) {
      if (p.node.id.type !== 'Identifier' || p.node.id.name !== name || p.node.init?.type !== 'ObjectExpression') return
      for (const prop of p.get('init').get('properties') as NodePath[]) {
        if (!prop.isObjectProperty() && !prop.isObjectMethod()) continue
        const key = (prop.node as t.ObjectProperty).key
        const k = key.type === 'Identifier' ? key.name : key.type === 'StringLiteral' ? key.value : null
        if (!k) continue
        const fn = prop.isObjectMethod() ? prop : (prop.get('value') as NodePath)
        if (!fn.isFunction()) continue
        const params = (fn.node as t.Function).params
        const at = params.findIndex(q => (q.type === 'AssignmentPattern' && q.left.type === 'Identifier' && q.left.name === 'auto') || (q.type === 'Identifier' && q.name === 'auto'))
        const text = readFileSync(file, 'utf8').slice(fn.node.start ?? 0, fn.node.end ?? 0)
        // A helper that only makes a url (for an <img>, a link) sends nothing.
        if (!SENDS.test(text)) continue
        const urls = urlsIn(fn)
        // Reads that parts share go out as the page's own (sharedRead.ts).
        const shared = urls.length > 0 && urls.every(u => SHARED_READS.has(u.split('?')[0]))
        const reads = /\bgetJson\b|\breadAnswer\(|sendJson<[^(]*\(\s*'GET'|\bsendJson\(\s*'GET'/.test(text) || (/\bfetch\(/.test(text) && !/method:/.test(text))
        out.set(k, { urls, writes: !reads && !urls.some(readPost), auto: at >= 0 ? at : shared || (/AUTO_REQUEST|readAnswer\(/.test(text) && !/OWN_REQUEST/.test(text)) ? 'always' : 'never' })
      }
    },
  })
  return out
}

/* ---- what starts a call ---- */

type Who = 'page' | 'person'

/** Hooks and timers whose function the page runs by itself. */
const PAGE_RUNS = /^(?:useEffect|useLayoutEffect|useInsertionEffect|useMemo|useState|useReducer|useSyncExternalStore|setTimeout|setInterval|requestAnimationFrame|requestIdleCallback|queueMicrotask|then|catch|finally|subscribe|onLastSearch|onReached|onLibrariesLooked|onReconnect|watch|on)$/
/** Listeners of a person's input. */
const INPUT_EVENT = /^(?:click|dblclick|auxclick|contextmenu|keydown|keyup|keypress|pointer\w*|mouse\w*|touch\w*|submit|input|change|drop|paste|cut|copy|beforeinput)$/
/** JSX handlers that are no person's input: something drawn. */
const DRAWN_HANDLER = /^on(?:Load|Error|LoadedMetadata|LoadedData|CanPlay|Animation\w*|Transition\w*|Scroll|Resize|Mount|Ready|Change)$/

interface Ctx { file: string; refs: Map<string, { file: string; path: NodePath }[]> }

function calleeName(n: t.Node): string | null {
  if (n.type === 'Identifier') return n.name
  if (n.type === 'MemberExpression' && n.property.type === 'Identifier') return n.property.name
  return null
}

const seen = new Map<NodePath, Who | 'busy'>()
/** Why a function is the page's: the place that runs it. */
const because = new Map<NodePath, string>()
const where = (file: string, p: NodePath) => `${relative(SRC, file)}:${p.node.loc?.start.line ?? 0}`

/** Who starts what runs at path: the person (an input's handler), or the
 *  page (anything else). */
function whoAt(path: NodePath, ctx: Ctx): Who {
  let p: NodePath | null = path
  while (p) {
    const parent: NodePath | null = p.parentPath
    if (!parent) return 'page'
    if (p.isFunction()) {
      // As an argument: of a hook, a timer, a listener.
      if (parent.isCallExpression() && (parent.node.arguments as t.Node[]).includes(p.node)) {
        const name = calleeName(parent.node.callee)
        if (name === 'addEventListener') {
          const ev = parent.node.arguments[0]
          return ev?.type === 'StringLiteral' && INPUT_EVENT.test(ev.value) ? 'person' : 'page'
        }
        if (name && PAGE_RUNS.test(name)) {
          if (name === 'then' || name === 'catch' || name === 'finally') { p = parent; continue }
          return 'page'
        }
        if (name === 'useCallback') { p = parent; continue }
      }
      // As a JSX attribute: a person's input, or something drawn.
      if (parent.isJSXExpressionContainer() && parent.parentPath?.isJSXAttribute()) {
        const attr = (parent.parentPath.node as t.JSXAttribute).name
        const an = attr.type === 'JSXIdentifier' ? attr.name : ''
        if (DRAWN_HANDLER.test(an)) return 'page'
        return /^on[A-Z]/.test(an) ? 'person' : 'page'
      }
      // Named: who calls it, wherever it is called.
      const named = nameOf(p)
      if (named) return whoCalls(named, p, ctx)
      // A class's method: a store's, which the page runs.
      if (parent.isClassBody() || parent.isClassProperty() || parent.isClassMethod()) return 'page'
      if (p.isClassMethod()) return 'page'
      if (p.isObjectMethod() || parent.isObjectProperty()) {
        const key = (p.isObjectMethod() ? p.node : (parent.node as t.ObjectProperty)).key as t.Node
        const k = key.type === 'Identifier' ? key.name : ''
        if (/^on[A-Z]/.test(k) && !DRAWN_HANDLER.test(k)) return 'person'
        return 'page'
      }
    }
    p = parent
  }
  return 'page'
}

/** The name a function is known by: its declaration's, a const's, a
 *  useCallback's const. */
function nameOf(fn: NodePath): { name: string; binding: NodePath } | null {
  if (fn.isFunctionDeclaration() && fn.node.id) return { name: fn.node.id.name, binding: fn }
  let p: NodePath | null = fn.parentPath
  if (p?.isCallExpression() && calleeName(p.node.callee) === 'useCallback') p = p.parentPath
  if (p?.isVariableDeclarator() && p.node.id.type === 'Identifier') return { name: p.node.id.name, binding: p }
  return null
}

function componentOrHook(name: string): boolean {
  return /^[A-Z]/.test(name) || /^use[A-Z]/.test(name)
}

function whoCalls(named: { name: string; binding: NodePath }, fn: NodePath, ctx: Ctx): Who {
  const was = seen.get(fn)
  if (was === 'busy') return 'person'
  if (was) return was
  // A component or hook runs as the page draws.
  if (componentOrHook(named.name)) { seen.set(fn, 'page'); return 'page' }
  seen.set(fn, 'busy')
  const binding = named.binding.scope.getBinding(named.name) ?? named.binding.parentPath?.scope.getBinding(named.name)
  const refs: { file: string; path: NodePath }[] = (binding?.referencePaths ?? []).map(path => ({ file: ctx.file, path }))
  if (isExported(named.binding, named.name)) refs.push(...(ctx.refs.get(`${ctx.file}#${named.name}`) ?? []))
  let who: Who = 'person'
  for (const r of refs) {
    if (referenceWho(r.path, { ...ctx, file: r.file }) === 'page') { who = 'page'; because.set(fn, `${named.name} at ${where(r.file, r.path)}`); break }
  }
  seen.set(fn, who)
  return who
}

function isExported(binding: NodePath, name: string): boolean {
  let p: NodePath | null = binding
  while (p && !p.isProgram()) {
    if (p.isExportNamedDeclaration() || p.isExportDefaultDeclaration()) return true
    p = p.parentPath
  }
  return !!binding.scope.getProgramParent().path.node && (binding.scope.getProgramParent().path.node as t.Program).body.some(s =>
    s.type === 'ExportNamedDeclaration' && s.specifiers.some(x => x.type === 'ExportSpecifier' && x.local.name === name))
}

/** Who runs a function where it is named: called there, handed to a JSX
 *  handler, to a hook or timer, or to a component's prop. */
function referenceWho(ref: NodePath, ctx: Ctx): Who | 'none' {
  const parent = ref.parentPath
  if (!parent) return 'page'
  // Taken off a listener or a timer: nothing runs it there.
  if (parent.isCallExpression() && /^(?:removeEventListener|clearTimeout|clearInterval|cancelAnimationFrame)$/.test(calleeName(parent.node.callee) ?? '')) return 'none'
  // Only tested or compared.
  if (parent.isUnaryExpression({ operator: 'typeof' }) || parent.isBinaryExpression()) return 'none'
  // A hook's dependency list names it, nothing runs it there.
  if (parent.isArrayExpression() && parent.parentPath?.isCallExpression() && /^use(?:Effect|LayoutEffect|Callback|Memo)$/.test(calleeName(parent.parentPath.node.callee) ?? '')) return 'none'
  if (parent.isCallExpression() && parent.node.callee === ref.node) return whoAt(parent, ctx)
  if (parent.isJSXExpressionContainer() && parent.parentPath?.isJSXAttribute()) {
    const attr = (parent.parentPath.node as t.JSXAttribute).name
    const an = attr.type === 'JSXIdentifier' ? attr.name : ''
    if (DRAWN_HANDLER.test(an)) return 'page'
    return /^on[A-Z]/.test(an) ? 'person' : 'page'
  }
  if (parent.isCallExpression()) {
    const name = calleeName(parent.node.callee)
    if (name === 'addEventListener') {
      const ev = parent.node.arguments[0]
      return ev?.type === 'StringLiteral' && INPUT_EVENT.test(ev.value) ? 'person' : 'page'
    }
    if (name && PAGE_RUNS.test(name)) return name === 'then' || name === 'catch' || name === 'finally' ? whoAt(parent, ctx) : 'page'
  }
  if (parent.isExportSpecifier() || parent.isImportSpecifier()) return 'none'
  // Handed on in an object (a hook's answer, a prop bag): where it lands
  // runs it, which is not followed here; a handler's name says a person's.
  if (parent.isObjectProperty()) {
    const key = parent.node.key
    const k = key.type === 'Identifier' ? key.name : ''
    return /^on[A-Z]/.test(k) && !DRAWN_HANDLER.test(k) ? 'person' : 'none'
  }
  if (parent.isMemberExpression()) return 'none'
  return whoAt(parent, ctx)
}

/* ---- the calls ---- */

interface Found { file: string; line: number; call: string; who: Who; marked: boolean; chain?: string }

function findAll(): Found[] {
  const api = helpers(join(SRC, 'api.ts'), 'api')
  const xfer = helpers(join(SRC, 'transferApi.ts'), 'transferApi')
  const all = files(SRC)
  // Exported names, as other files import them.
  const refs: Ctx['refs'] = new Map()
  for (const file of all) {
    traverse(ast(file), {
      ImportDeclaration(p) {
        const from = p.node.source.value
        if (!from.startsWith('.')) return
        let target = resolve(file, '..', from)
        for (const ext of ['.ts', '.tsx', '/index.ts', '/index.tsx']) {
          try { if (statSync(target + ext).isFile()) { target += ext; break } } catch { /* next */ }
        }
        for (const spec of p.node.specifiers) {
          if (spec.type !== 'ImportSpecifier') continue
          const imported = spec.imported.type === 'Identifier' ? spec.imported.name : spec.imported.value
          const b = p.scope.getBinding(spec.local.name)
          const key = `${target}#${imported}`
          refs.set(key, [...(refs.get(key) ?? []), ...(b?.referencePaths ?? []).map(path => ({ file, path }))])
        }
      },
    })
  }
  const out: Found[] = []
  for (const file of all) {
    const helperFile = file.endsWith('/api.ts') || file.endsWith('/transferApi.ts') || file.endsWith('/sharedRead.ts')
    const text = readFileSync(file, 'utf8')
    traverse(ast(file), {
      CallExpression(p) {
        const c = p.node.callee
        let call: string | null = null
        let marked = false
        if (c.type === 'Identifier' && c.name === 'fetch' && !helperFile) {
          const u = urlStart(p.node.arguments[0] as t.Node) ?? builtUrl(p, p.node.arguments[0] as t.Node)
          if (!u || !remoteUrl(u)) return
          call = `fetch ${u.split('?')[0]}`
          const init = p.node.arguments[1]
          const initText = init ? text.slice(init.start ?? 0, init.end ?? 0) : ''
          if (/method:\s*['"](?:POST|PUT|PATCH|DELETE)/.test(initText) && !readPost(u)) return
          marked = !!init && AUTO_MARK.test(initText)
          if (!marked && init && /\bauto\b|picked/.test(text.slice(init.start ?? 0, init.end ?? 0))) marked = true
        } else if (!helperFile && c.type === 'MemberExpression' && c.object.type === 'Identifier' && (c.object.name === 'api' || c.object.name === 'transferApi') && c.property.type === 'Identifier') {
          const h = (c.object.name === 'api' ? api : xfer).get(c.property.name)
          if (!h || h.writes || !h.urls.some(remoteUrl)) return
          call = `${c.object.name}.${c.property.name}`
          if (h.auto === 'always') marked = true
          else if (typeof h.auto === 'number') {
            const a = p.node.arguments[h.auto]
            marked = !!a && !(a.type === 'BooleanLiteral' && !a.value)
          }
        } else return
        const who = whoAt(p, { file, refs })
        const chain: string[] = []
        for (let q: NodePath | null = p; q; q = q.parentPath) { const b = q.isFunction() ? because.get(q) : undefined; if (b) { chain.push(b); break } }
        out.push({ file: relative(SRC, file), line: p.node.loc?.start.line ?? 0, call, who, marked, chain: chain.join(' ') })
      },
    })
  }
  return out
}

describe("the page's own requests", () => {
  const found = findAll()

  it('finds the requests it is to judge', () => {
    // A few that must be among them, so a change of the sources that hides
    // them from this reading fails here and not in silence.
    const has = (file: string, call: string) => found.some(f => f.file === file && f.call === call)
    expect(has('citedPaths.tsx', 'fetch /api/libraries/cited')).toBe(true)
    expect(has('pwcode/libraryShortcuts.ts', 'fetch /api/chat/pwcode/start/machines/')).toBe(true)
    expect(found.length).toBeGreaterThan(40)
  })

  it('marks every one the page starts that can reach a library computer, but those allowed', () => {
    const bad = found.filter(f => f.who === 'page' && !f.marked && !ALLOWED[`${f.file}: ${f.call}`])
    if (process.env.WHY) console.log(bad.map(f => `${f.file}:${f.line} ${f.call}  <= ${f.chain}`).join('\n'))
    expect(bad.map(f => `${f.file}:${f.line} ${f.call}`)).toEqual([])
  })

  it('allows only what is still there and still unmarked', () => {
    const live = new Set(found.filter(f => f.who === 'page' && !f.marked).map(f => `${f.file}: ${f.call}`))
    expect(Object.keys(ALLOWED).filter(k => !live.has(k))).toEqual([])
  })
})
