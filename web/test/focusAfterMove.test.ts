import { afterEach, describe, expect, it } from 'vitest'
import { followBoxFocus, stopFollowing } from '../src/chat/focusAfterMove'

// The page as a browser had it after a move from a piko chat: the piko view
// left behind stays drawn, hidden as React's Activity hides it, before the
// new chat's thread and its box.
function movedPage(): { left: HTMLTextAreaElement; shown: HTMLTextAreaElement } {
  document.body.innerHTML = `
    <div class="chat-canvas">
      <div class="pwcode-session" data-conversation="old-chat" style="display: none !important">
        <div class="chat-composer-dock"><textarea id="left"></textarea></div>
      </div>
      <div class="chat-thread"><div class="chat-composer-dock"><textarea id="shown"></textarea></div></div>
    </div>`
  return { left: document.getElementById('left') as HTMLTextAreaElement, shown: document.getElementById('shown') as HTMLTextAreaElement }
}

const later = (ms: number) => new Promise(r => setTimeout(r, ms))

afterEach(() => { stopFollowing(); document.body.innerHTML = '' })

describe('the focus after a move to a kept chat', () => {
  it('goes to the box shown, not to the hidden one of the view left behind', async () => {
    const { left, shown } = movedPage()
    followBoxFocus('new-chat', 4)
    await later(150)
    expect(document.activeElement).not.toBe(left)
    expect(document.activeElement).toBe(shown)
  })

  it('waits for a box that is disabled while the chat loads', async () => {
    const { shown } = movedPage()
    shown.disabled = true
    followBoxFocus('new-chat', 10)
    await later(120)
    expect(document.activeElement).toBe(document.body)
    shown.disabled = false
    await later(120)
    expect(document.activeElement).toBe(shown)
  })

  it('puts the caret after the words carried to the box', async () => {
    const { shown } = movedPage()
    shown.value = 'typ'
    shown.setSelectionRange(0, 0)
    followBoxFocus('new-chat', 4)
    await later(150)
    expect(document.activeElement).toBe(shown)
    expect([shown.selectionStart, shown.selectionEnd]).toEqual([3, 3])
  })

  it('types in the box the keys pressed while no box took them', async () => {
    const { shown } = movedPage()
    shown.value = 'ty'
    shown.disabled = true
    const typed: string[] = []
    shown.addEventListener('input', () => typed.push(shown.value))
    followBoxFocus('new-chat', 10)
    const keys = ['p', 'e', 'Shift'].map(key => new KeyboardEvent('keydown', { key, bubbles: true, cancelable: true }))
    for (const k of keys) document.body.dispatchEvent(k)
    expect(keys.map(k => k.defaultPrevented)).toEqual([true, true, false])
    shown.disabled = false
    await later(120)
    expect(document.activeElement).toBe(shown)
    expect(shown.value).toBe('type')
    expect(typed).toEqual(['type'])
  })

  it('leaves the focus where the person put it elsewhere', async () => {
    movedPage()
    const elsewhere = document.createElement('button')
    document.body.append(elsewhere)
    elsewhere.focus()
    followBoxFocus('new-chat', 4)
    await later(150)
    expect(document.activeElement).toBe(elsewhere)
  })

  it('ends at a press of the pointer, which may leave the focus on the body', async () => {
    const { shown } = movedPage()
    shown.disabled = true
    followBoxFocus('new-chat', 10)
    await later(60)
    document.body.dispatchEvent(new Event('pointerdown', { bubbles: true }))
    const key = new KeyboardEvent('keydown', { key: 'c', bubbles: true, cancelable: true })
    document.body.dispatchEvent(key)
    expect(key.defaultPrevented).toBe(false)
    shown.disabled = false
    await later(150)
    expect(document.activeElement).toBe(document.body)
    expect(shown.value).toBe('')
  })
})
