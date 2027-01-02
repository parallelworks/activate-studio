import { describe, expect, it } from 'vitest'
import { chatTitleFor } from '../src/chatTitle'

describe("a new chat's title", () => {
  it('names a linked file as the library has it', () => {
    expect(chatTitleFor('read @[zqat/a\\]b.txt] and @[zqat/x\\[1.txt]')).toBe('read @zqat/a]b.txt and @zqat/x[1.txt')
    expect(chatTitleFor("Plain @[notes/o'neil's [draft] (v2).txt] here")).toBe("Plain @notes/o'neil's [draft] (v2).txt here")
    expect(chatTitleFor('See @[Archive:specs/pump.pdf]')).toBe('See @Archive:specs/pump.pdf')
  })
  it('is made as before where there is no link', () => {
    expect(chatTitleFor('## What *changed* in `x` (today)?')).toBe('What changed in today?')
    expect(chatTitleFor('Count the meshes of the wing and of the two tail parts then')).toBe('Count the meshes of the wing and of the two tail...')
    expect(chatTitleFor('a [b] c')).toBe('a b c')
  })
})
