import { describe, expect, it } from 'vitest'
import type { ChatMessage } from '@parallelworks/ui/ai'
import { historyToMessages } from '@parallelworks/piko'
import real from './piko-key-history.json'
import { keyStopOf, REFUSED, REFUSED_OLDER, REFUSED_THEN, shownMessages, shownParts, TRIES_ENDED } from '../src/pwcode/turnFailure'

// As piko 0.14.0 writes them (pictures 8 to 10, a real pw v8.5.0).
const REJECTED = "Inference server llm rejected its credential. Update its locally saved configuration on the session host with `pw piko inference-servers auth llm`, or update its configured environment variable or token file."
const UNREAD = 'stream error: could not read the inference server credential file on this host'
const retry = (n: number) => `Connection interrupted (executing request: Post "http://llm.northwind.example:18911/v1/chat/completions": dial tcp 127.0.0.1:18911: connect: connection refused).\nRetrying in about ${2 ** n}s… (attempt ${n}/10)`

const reply = (parts: NonNullable<ChatMessage['parts']>, id = 'a1'): ChatMessage => ({ id, role: 'assistant', content: '', parts })

describe('a failed turn in the session view', () => {
  it('says what failed once: the line piko writes with the same words as its error goes', () => {
    const parts = shownParts([{ kind: 'notice', text: 'The model is overloaded.' }, { kind: 'error', text: 'The model is overloaded.' }])
    expect(parts).toEqual([{ kind: 'error', text: 'The model is overloaded.' }])
  })

  it("says a refused key in the Studio's words on an entry the Studio made, and piko's on the person's own", () => {
    const both = [{ kind: 'notice' as const, text: REJECTED }, { kind: 'error' as const, text: REJECTED }]
    expect(shownParts(both, { name: 'llm', ours: true })).toEqual([{ kind: 'error', text: REFUSED }])
    expect(shownParts(both, { name: 'llm', ours: false })).toEqual([{ kind: 'error', text: REJECTED }])
  })

  it('says a lost key as the stored reply does, in place of the raw stream error', () => {
    expect(shownParts([{ kind: 'error', text: UNREAD }], { name: 'llm', ours: true }))
      .toEqual([{ kind: 'error', text: 'piko has no key for llm on this computer now. Press Give it the key again in the notice on this chat.' }])
    expect(shownParts([{ kind: 'error', text: UNREAD }], { name: 'mine', ours: false }))
      .toEqual([{ kind: 'error', text: 'piko has no key for mine on this computer now. Run pw piko inference-servers auth mine' }])
  })

  it('draws only the latest of a run of lines before a try again', () => {
    const run = [{ kind: 'text' as const, text: 'Looking.' }, ...[2, 3, 4, 5].map(n => ({ kind: 'notice' as const, text: retry(n) }))]
    expect(shownParts(run, undefined, { live: true })).toEqual([{ kind: 'text', text: 'Looking.' }, { kind: 'notice', text: retry(5) }])
    // In a reply that is over nobody tries again: what was so, piko's line behind it.
    expect(shownParts(run)).toEqual([{ kind: 'text', text: 'Looking.' }, { kind: 'notice', text: TRIES_ENDED, detail: retry(5) }])
  })

  it('leaves the list itself where nothing changes, and the person’s messages alone', () => {
    const list: ChatMessage[] = [{ id: 'u1', role: 'user', content: REJECTED }, reply([{ kind: 'text', text: 'Hello.' }])]
    expect(shownMessages(list, { name: 'llm', ours: true })).toBe(list)
  })

  it('says a key line quietly once a later reply was answered: the key works again', () => {
    const owner = { name: 'llm', ours: true }
    const failedOn = (text: string, id: string) => ({ ...reply([{ kind: 'error', text }]), id })
    const asked = (id: string): ChatMessage => ({ id, role: 'user', content: 'Read fan.txt' })
    const list: ChatMessage[] = [asked('u1'), failedOn(REJECTED, 'a1'), asked('u2'), failedOn(UNREAD, 'a2'), asked('u3')]
    // No reply answered since: both still say it as an error.
    expect(shownMessages(list, owner).flatMap(m => m.parts ?? [])).toEqual([
      { kind: 'error', text: REFUSED }, { kind: 'error', text: 'piko has no key for llm on this computer now. Press Give it the key again in the notice on this chat.' },
    ])
    const later = [...list, { ...reply([{ kind: 'text', text: 'fan.txt says: hello' }]), id: 'a3' }]
    expect(shownMessages(later, owner).flatMap(m => m.parts ?? [])).toEqual([
      { kind: 'notice', text: REFUSED_THEN }, { kind: 'notice', text: 'piko had no key for llm for this message. It has one since.' },
      { kind: 'text', text: 'fan.txt says: hello' },
    ])
    // Another failure is not a key line, and stays.
    const other = [asked('u1'), { ...reply([{ kind: 'error', text: 'The model is overloaded.' }]), id: 'a1' }, { ...reply([{ kind: 'text', text: 'ok' }]), id: 'a2' }]
    expect(shownMessages(other, owner)).toBe(other)
  })

  it('puts the way out over the composer for the last reply only, as it failed on its key', () => {
    const owner = { name: 'llm', ours: true }
    expect(keyStopOf([reply([{ kind: 'error', text: UNREAD }])], owner)?.stop).toMatchObject({ kind: 'noKey', name: 'llm', ours: true })
    expect(keyStopOf([reply([{ kind: 'notice', text: REJECTED }, { kind: 'error', text: REJECTED }])], owner)?.stop).toMatchObject({ kind: 'noKey', refused: true, message: REFUSED })
    // The refused message's words, for Retry.
    expect(keyStopOf([{ id: 'u1', role: 'user', content: 'Read fan.txt' }, reply([{ kind: 'error', text: REJECTED }])], owner)?.stop).toMatchObject({ refused: true, retry: 'Read fan.txt' })
    // piko holding an older key than the saved one: the line names the
    // notice's button, and the stop says older, for Give it the key again.
    const older = { name: 'llm', ours: true, older: true }
    expect(keyStopOf([reply([{ kind: 'error', text: REJECTED }])], older)?.stop).toMatchObject({ refused: true, older: true, message: REFUSED_OLDER })
    expect(shownParts([{ kind: 'error', text: REJECTED }], older)).toEqual([{ kind: 'error', text: REFUSED_OLDER }])
    expect(keyStopOf([reply([{ kind: 'error', text: REJECTED }])], owner)?.stop).not.toHaveProperty('older')
    // The person's own entry: piko's advice says it, no button.
    expect(keyStopOf([reply([{ kind: 'error', text: REJECTED }])], { name: 'mine', ours: false })).toBeUndefined()
    // A later message: the failure is behind it.
    expect(keyStopOf([reply([{ kind: 'error', text: UNREAD }]), { id: 'u2', role: 'user', content: 'again' }], owner)).toBeUndefined()
    // A session on no endpoint of piko's list.
    expect(keyStopOf([reply([{ kind: 'error', text: UNREAD }])], undefined)).toBeUndefined()
  })
})

// What the real piko wrote (pw v8.5.0, piko 0.14.0, its endpoint daemon):
// server-go/internal/pikoinstall/real_keysaid_test.go keeps it in step.
describe('the real piko, as the session view reads it', () => {
  const owner = { name: 'trial', ours: true }
  const read = (h: unknown[]) => historyToMessages(h as Parameters<typeof historyToMessages>[0]) as unknown as ChatMessage[]
  const failures = (list: ChatMessage[]) => list.flatMap(m => (m.parts ?? []).filter(p => p.kind === 'notice' || p.kind === 'error'))

  it('8: a refused key on the entry the Studio made is one message, in its words, with the way out over the composer', () => {
    const raw = read(real.refused)
    expect(failures(raw)).toHaveLength(2)
    expect(failures(shownMessages(raw, owner))).toEqual([{ kind: 'error', text: REFUSED }])
    expect(keyStopOf(raw, owner)?.stop).toMatchObject({ kind: 'noKey', name: 'trial', ours: true, refused: true })
    // The person's own entry: piko's words, once.
    expect(failures(shownMessages(raw, { name: 'trial', ours: false }))).toEqual([{ kind: 'error', text: real.refused[2]!.text }])
  })

  it('9: a lost key says what the stored reply says, with the way out, in place of the stream error', () => {
    const raw = read(real.lost)
    expect(failures(shownMessages(raw, owner))).toEqual([{ kind: 'error', text: 'piko has no key for trial on this computer now. Press Give it the key again in the notice on this chat.' }])
    expect(keyStopOf(raw, owner)?.stop).toMatchObject({ kind: 'noKey', name: 'trial', ours: true })
  })
})
