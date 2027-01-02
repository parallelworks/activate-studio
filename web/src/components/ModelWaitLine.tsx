import { type RefObject, useEffect, useState } from 'react'
import { createPortal } from 'react-dom'
import { ActivityLine, type MessagePart, useChat, useChatStream } from '@parallelworks/ui/ai'
import { lastHeard, linkUp, useModelWait } from '../modelWait'
import { modelLabel } from '../statusShare'
import { durationText } from '../transferApi'
import { useByComposer } from '../pwcode/NewChatTarget'
import { answersNow, useEngine } from '../chatEngine'
import { gufiToolPresentation } from './GufiCommands'
import { middleCut } from './NextUp'

// The line over the message box while a reply runs says what the Studio
// waits for, and a quiet one under it says so once the model has shown
// nothing for a while. Both tick by themselves: the thread is not drawn
// again for them.

/** How long nothing came before the quiet line shows. */
export const QUIET_MS = 20_000
/** And how long the chat must have been on the page: what a chat opened
 *  again missed arrives first. */
const SETTLE_MS = 1_500

/** A model's name, short enough for the line on a phone. */
export const nameCut = (name: string): string => middleCut(name, 26)

/** The last step still running. */
export function runningStep(parts: readonly MessagePart[]): Extract<MessagePart, { kind: 'tool_call' }> | undefined {
  for (let i = parts.length - 1; i >= 0; i--) { const p = parts[i]; if (p.kind === 'tool_call' && p.status === 'running') return p }
  return undefined
}

/** What a running step does, in a word or two, where its tool is known. */
export function stepWord(part: Extract<MessagePart, { kind: 'tool_call' }>): string | undefined {
  const own = gufiToolPresentation(part)?.label
  if (own) return own.length <= 32 ? own : own.split(/ |:/)[0]
  const name = part.name.replace(/^mcp__.*__/, '')
  if (/^(read|readfile|read_file|view)$/i.test(name)) return 'Reading'
  if (/^(grep|glob|search|websearch|web_search|ls|list)$/i.test(name)) return 'Searching'
  if (/^(write|writefile|edit|multiedit|notebookedit|apply_patch)$/i.test(name)) return 'Editing'
  if (/^(bash|shell|exec)$/i.test(name)) return 'Running a command'
  return undefined
}

/**
 * Nothing has come from the model for QUIET_MS. Mounted only while the page
 * waits for the model itself. `told` is a page that hears of everything the
 * model sends; piko says nothing while its model writes a tool call, so its
 * line says what it may be. `up` is false while the Studio itself is not
 * heard. A screen reader is told once.
 */
export function QuietLine({ name, heard, up, told, started }: { name: string; heard: () => number; up?: () => boolean; told: boolean; started: boolean }) {
  const [since, setSince] = useState<number | null>(null)
  useEffect(() => {
    const mounted = Date.now()
    let timer = 0
    const look = () => {
      const now = Date.now(), quiet = now - heard()
      const wait = Math.max(QUIET_MS - quiet, SETTLE_MS - (now - mounted))
      setSince(wait > 0 || up?.() === false ? null : Math.floor(quiet / 1000))
      timer = window.setTimeout(look, wait > 0 ? wait : 1000 - (quiet % 1000))
    }
    look()
    return () => { window.clearTimeout(timer) }
  }, [heard, up])
  const why = !told ? 'It may be starting, thinking or writing a long step.' : started ? '' : 'A model that is starting can take a few minutes.'
  const what = told ? `Nothing from ${name}` : `Nothing to show from ${name}`
  return (
    <>
      <span role="status" className="sr-only">{since === null ? '' : `${what} for a while. ${why}`.trim()}</span>
      {since !== null && <p aria-hidden="true" className="model-quiet" data-testid="model-quiet">{what} for {durationText(since)}. {why}</p>}
    </>
  )
}

/** A reply the page's own chat stream brings: its activity line, and the
 *  quiet one under it. Keeps its clock when the chat is opened again. */
export function ReplyActivity({ conversationId, name }: { conversationId: string; name?: string | undefined }) {
  const { isStreaming, tools, models, selectedProvider } = useChat()
  const { streamingParts, streamingUsage } = useChatStream()
  const wait = useModelWait(conversationId)
  const pikoAnswers = answersNow(useEngine(conversationId)) === 'pwcode'
  const [{ heard, up }] = useState(() => ({ heard: () => lastHeard(conversationId), up: () => linkUp(conversationId) }))
  if (!isStreaming) return null
  const asks = streamingParts.some(p => p.kind === 'approval' && !p.resolved)
  const step = runningStep(streamingParts)
  const model = models.find(m => m.id === selectedProvider)
  const cut = nameCut(name || (model ? modelLabel(model) : selectedProvider ? modelLabel({ id: selectedProvider }) : '') || 'the model')
  const phase = wait?.phase ?? ''
  let word: string | undefined
  if (asks) word = 'Waiting for your answer'
  else if (step) word = stepWord(step) ?? tools.find(t => t.id === step.name)?.label
  else if (phase === 'asked' && !wait?.spoke) word = `Waiting for ${cut}`
  else if (phase === 'thinks') word = 'Thinking'
  else if (phase === 'again') word = 'Trying again'
  else if (phase === '' && pikoAnswers) word = 'Starting piko'
  return (
    <>
      <ActivityLine testId="reply-activity" startedAt={wait ? new Date(wait.began).toISOString() : null} word={word}
        inputTokens={streamingUsage?.prompt_tokens} outputTokens={streamingUsage?.completion_tokens} />
      {wait && !asks && !step && (phase === 'asked' || phase === 'thinks' || phase === 'writes')
        && <QuietLine key={phase} name={cut} heard={heard} up={up} told={!wait.piko} started={wait.spoke} />}
    </>
  )
}

/** ReplyActivity over the box of a chat whose thread the package draws, in
 *  place of the package's own line (styles.css), which has no way to say it. */
export function ReplyActivitySlot({ conversationId, canvas }: { conversationId: string | null; canvas: RefObject<HTMLElement | null> }) {
  const { isStreaming, currentConversation } = useChat()
  const wait = useModelWait(conversationId)
  const on = isStreaming && !!wait && currentConversation?.id === conversationId
  const host = useByComposer(canvas, on, 'over')
  return on && conversationId ? createPortal(<div className="reply-line"><ReplyActivity conversationId={conversationId} /></div>, host) : null
}
