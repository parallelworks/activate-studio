import { afterEach, describe, expect, it } from 'vitest'
import { catchPageKeys, putInBox } from '../src/chat/keepBox'

const press = (key: string, init: KeyboardEventInit = {}) =>
  (document.activeElement ?? document.body).dispatchEvent(new KeyboardEvent('keydown', { key, bubbles: true, ...init }))

afterEach(() => { document.body.innerHTML = '' })

describe('catchPageKeys', () => {
  it('keeps the letters typed while the keyboard is on the page', () => {
    const keys = catchPageKeys()
    for (const k of 'halie') press(k)
    press('Backspace')
    press('a', { ctrlKey: true })
    press('Shift')
    expect(keys.take()).toBe('hali')
    expect(keys.take()).toBe('')
    keys.stop()
    press('x')
    expect(keys.take()).toBe('')
  })

  it("leaves a field's keys to it, and marks the keyboard the person's once they put it in one", () => {
    document.body.innerHTML = '<input id="search"><textarea id="box"></textarea>'
    const keys = catchPageKeys({ ours: el => el.id === 'box' })
    document.getElementById('box')!.focus()
    press('a')
    expect(keys.moved).toBe(false)
    document.getElementById('search')!.focus()
    press('b')
    expect(keys.moved).toBe(true)
    expect(keys.take()).toBe('')
    keys.stop()
  })
})

describe('putInBox', () => {
  it('adds at the end of what the box holds, with an input event, the cursor after it', () => {
    document.body.innerHTML = '<textarea>ha</textarea>'
    const box = document.querySelector('textarea')!
    const seen: string[] = []
    box.addEventListener('input', () => seen.push(box.value))
    putInBox(box, 'lie')
    expect(box.value).toBe('halie')
    expect(seen).toEqual(['halie'])
    expect(box.selectionStart).toBe(5)
    putInBox(box, '')
    expect(seen).toHaveLength(1)
  })
})
