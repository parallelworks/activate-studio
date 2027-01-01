// Setup for the first test pass when test/run-passes.mjs runs both: notes
// whether this file used anything the guard in index.html replaces on a
// broken engine (test/intlEngine.ts), so the second pass (the RHEL 9 config)
// reruns only the files where that engine could change what happens.
//
// Building a formatter is not counted when it succeeds: the guard's stand-in
// is built as well, and nothing differs until the formatter is used. One
// that throws here is counted, since the stand-in would not throw. Every use
// is counted: a method, getter or static of NumberFormat, PluralRules or
// ListFormat, and toLocaleString on a number or a bigint. The wrappers call
// the engine's own functions with the same receiver and arguments, so this
// pass behaves as it would without them.
//
// Off unless VITEST_INTL_TRACE names a folder; one file per test file is
// written there after its tests. A file that writes nothing (it failed to
// load, or its run stopped) is rerun on the broken engine.
import { createHash } from 'node:crypto'
import { writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { afterAll, expect } from 'vitest'

const dir = process.env.VITEST_INTL_TRACE

if (dir) {
  const used = new Set<string>()

  const wrap = (target: object, key: PropertyKey, label: string) => {
    const d = Object.getOwnPropertyDescriptor(target, key)
    if (!d || !d.configurable) return
    if (typeof d.value === 'function') {
      const fn = d.value as (...args: unknown[]) => unknown
      const wrapped = function (this: unknown, ...args: unknown[]) { used.add(label); return fn.apply(this, args) }
      Object.defineProperty(wrapped, 'name', { value: fn.name })
      Object.defineProperty(wrapped, 'length', { value: fn.length })
      Object.defineProperty(target, key, { ...d, value: wrapped })
    } else if (d.get) {
      const get = d.get
      Object.defineProperty(target, key, { ...d, get: function (this: unknown) { used.add(label); return get.call(this) } })
    }
  }

  const intl = Intl as unknown as Record<string, unknown>
  for (const name of ['NumberFormat', 'PluralRules', 'ListFormat']) {
    const C = intl[name] as (new (...args: unknown[]) => object) | undefined
    if (typeof C !== 'function') continue
    for (const key of Reflect.ownKeys(C.prototype)) {
      if (key !== 'constructor' && key !== Symbol.toStringTag) wrap(C.prototype, key, `${name}.${String(key)}`)
    }
    for (const key of Reflect.ownKeys(C)) {
      if (key !== 'prototype' && key !== 'length' && key !== 'name') wrap(C, key, `${name}.${String(key)}`)
    }
    const threw = (e: unknown) => { used.add(`${name} threw on construction`); return e }
    Object.defineProperty(Intl, name, {
      ...Object.getOwnPropertyDescriptor(Intl, name),
      value: new Proxy(C, {
        construct(t, args, newTarget) { try { return Reflect.construct(t, args, newTarget) } catch (e) { throw threw(e) } },
        apply(t, self, args) { try { return Reflect.apply(t, self, args) } catch (e) { throw threw(e) } },
      }),
    })
  }
  wrap(Number.prototype, 'toLocaleString', 'Number.toLocaleString')
  wrap(BigInt.prototype, 'toLocaleString', 'BigInt.toLocaleString')

  afterAll(() => {
    const file = expect.getState().testPath
    if (!file) return
    const name = createHash('sha1').update(file).digest('hex')
    writeFileSync(join(dir, `${name}.json`), JSON.stringify({ file, used: [...used] }))
    used.clear()
  })
}
