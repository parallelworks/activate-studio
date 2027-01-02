import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore, type ReactNode } from 'react'
import { onPolicyChanged } from './pikoLimit'
import { Button } from '@parallelworks/ui'
import {
  NoticeBar,
  NoticeCard,
  OutputCard,
  PermissionPicker,
  SessionView,
  type SessionViewHandle,
  type ChatMessage,
  useChat,
} from '@parallelworks/ui/ai'
import {
  pendingApprovals,
  promptHistory,
  type PwCodeMessages,
  type PwCodeSessionActivity,
  type PwCodeSessionScreen,
  sessionDraftKey,
  sessionSettingsOptions,
  useComposerPastes,
  useGoalNotice,
  usePanelHost,
  usePwCodeComposer,
  usePwCodeConversation,
  usePwCodeSessionScreen,
  usePwUpdate,
  useStaleFor,
} from '@parallelworks/piko'
import { createTranslator, IntlProvider } from 'use-intl'
import { CitedPaths } from '../citedPaths'
import { type Translate, useStartEffort } from '../code/parts'
import { followCleared, pwCode } from './api'
import { describeError } from './describeError'
import { modesOffered, pickPlan } from './planPick'
import { KEPT_MORE_EVENT } from '../chatGone'
import { notStoppedHolds } from './stopNotice'
import { loadPikoWords } from './pwCommand'
import { STUDIO_MACHINE } from './newChatStart'
import { DO_NOT_SEND, PIKO_STARTING, endWait, notSentAsNotRunning, saysNotAnswering, usePikoStarting, usePikoStartingWhile, watchStart } from './pikoStarting'
import { HELD_GOING, heldWhile, useHeldSends, useSendsGoing } from './session/heldSends'
import { endKept, useKept } from './session/keptUntilAnswer'
import { canRestart, RestartPWCode } from './platform'
import { ofMachine, useRefused } from './refused'
import { type Owed, withEarlier, withoutCarried } from './carried'
import { notListed } from './chatCommands'
import { AccountChip, AccountPanelModal } from './session/AccountPanel'
import { SessionActivity, SessionStatusRow, type StatusActivity, useSessionAgents, useSwitcherState } from './session/AgentSwitcher'
import { BackgroundCommandsContext, useBackgroundShortcut } from './session/BackgroundCommandHint'
import { ComposerImages } from './session/ComposerImages'
import { PwUpdateNotice } from './session/PwUpdateNotice'
import { SessionPlace, SessionPullRequests } from './session/ContextRow'
import { GoalControl } from './session/GoalControl'
import { SessionTasks } from './session/SessionTasks'
import { ContextFull } from './session/SessionTokens'
import { hideSessionTokens, sessionTokens, showSessionTokens } from './session/tokenCounts'
import { SubagentView, type SubagentTasks } from './session/SubagentView'
import { TerminalHandoff } from './session/TerminalHandoff'
import { UsageLimitWait } from './session/UsageLimitWait'
import { useAwayRecap } from './session/useAwayRecap'
import { personsMessages, useNoticeState } from './session/noticeState'
import { type KeptImages, useComposerImages } from './session/useComposerImages'
import { useFirstMessage } from './session/useFirstMessage'
import { sendWhenOpen } from './firstMessage'
import { chatRead } from './useChatLink'
import { useQueuedToSession } from './session/queuedToSession'
import { useTakeHandedBack } from './session/useTakeHandedBack'
import { type StopNote, type StoppedTurn, stoppedTurnsOf, useKeptRecall, useStopHold, useStopSeen, withStopped } from './session/stoppedTurns'
import { usePlatformModels } from './session/usePlatformModels'
import { readEngine, useEngine } from '../chatEngine'
import { AgentModelControls } from '../code/AgentModelControls'
import { ReplyActivity } from '../components/ModelWaitLine'
import { useModelWait } from '../modelWait'
import { useSessionWait } from './session/useSessionWait'
import { PWCodeApprovals, shortModel, useSession } from '../components/PWCodeEngine'
import { cachedChat, forgetChat, readChat } from '../chatRecord'
import { claimLostCopies, mayBeLost, NotSent, pikoKeptItSilently, Unfinished, unfinishedOf, unsentOf, withoutClaimed, type Unsent } from './session/NotSent'
import { useRowlessRecall } from './session/rowlessRecall'
import { useEarlierMessages } from './session/earlierMessages'
import { dismissUnsent, resendThroughStream } from './session/resendUnsent'

import { needsActivate } from '../accounts'
import { NeedsActivate } from '../components/NeedsActivate'
import { announceModel } from './liveModel'
import { announceName } from './chatNames'
import { PlanAnswer, openPlan } from './session/PlanAnswer'
import { useCarriedComposer } from './session/carryComposer'
import { focusComposer, focusWaiting } from './session/focusAnswer'
import { useSendNowProps } from './session/sendNow'
import { noteMachineName } from './session/sendNowSupport'
import { type Answerer, releaseAnswerer, setAnswerer } from '../voice/answer'
import { VoiceButton } from '../components/VoiceMode'
import { endpointLabel, endpointOf, EndpointStopNotice, fixedOf, saidByStop, sessionKey, useEndpointModels, useEndpointStop, useMovePick } from './endpoints'
import { goneReplyOf, ModelGoneNotice } from './ModelGoneNotice'
import { replyModelsOf } from './modelGone'
import { shownMessage, shownMessages as drawnMessages, useKeyStopTold, type KeyOwner } from './turnFailure'
import { messagesWithStepOutcomes, messageWithStepOutcomes } from './stepFailed'
import { endedLast, withoutTurnEnds } from './turnEnd'
import { useNewestState } from './newestState'
import { useKeptWords, withKeptWords } from './keptWords'
import { PIKO_GONE, PikoGoneLine, useKeptWhileGone, usePikoGone } from './pikoGone'
import { askPiko, pikoGoneImages, pikoSaid, usePikoSaid, whileSending } from './pikoGoneMark'
import type { PikoOffer } from './pikoOffer'
import { announceSent } from './sessionSent'
import { showSessionOf } from './sessionChat'

export { describeError }

/**
 * A pw code chat, shown as PW Code on the web shows a session: the
 * session's own transcript and live feed from @parallelworks/piko, drawn
 * with @parallelworks/ui/ai's session view, and composed the way PW Code
 * web's session page composes them. So a turn is followed whoever started
 * it (this chat, PW Code on the web, a terminal, a goal step), from the
 * first event, through asks, plans and approvals, to its end; a dropped
 * feed reconnects after its last frame. The Studio's own parts sit around
 * it: what answers the chat, and its notes.
 */
export function PWCodeSession(props: PWCodeSessionProps) {
  // piko gone from this computer: the chat as it was, its line, and its
  // box, asking piko nothing until pw is back (pikoGone.tsx).
  const { shows, offer } = usePikoGone(props.machine, props.sessionId, props.conversationId)
  // Each request to the session names this chat (sessionChat.ts).
  const { conversationId, machine, sessionId } = props
  useLayoutEffect(() => (conversationId ? showSessionOf(conversationId, machine, sessionId) : undefined), [conversationId, machine, sessionId])
  return (
    <PwCodeWords loading={<div className="pwcode-session pwcode-session-loading" aria-busy="true" />}>
      {shows === 'session' ? <SessionPane {...props} /> : <GonePane {...props} offer={offer} asking={shows === 'asking'} />}
    </PwCodeWords>
  )
}

/**
 * A piko chat on this computer once the server said piko is gone for it:
 * what the chat's record holds, the line that says piko is gone (with
 * Install piko where the offer has it), and the composer with what was
 * typed in it, kept by the session's draft key. Nothing is sent to piko
 * and nothing reconnects; a send asks the session once more: where it
 * answers, the chat goes on and the words go as its view opens, else they
 * stay in the box. The pictures that were to go with the words are shown
 * under the line, kept to go with them. The chat's menu stays, where the
 * Studio can answer the chat instead. `asking`: the same, without the
 * line, while the session is asked whether it answers.
 */
function GonePane({ conversationId, sessionId, notes, settingsExtra, first, offer, asking }: PWCodeSessionProps & { offer: PikoOffer | null; asking: boolean }) {
  const { record } = useChatMessages(conversationId)
  const kept = useKeptWhileGone(sessionId)
  const messages = useMemo(() => messagesWithStepOutcomes(withoutCarried(record ?? (first ? [{ id: 'pw-first', role: 'user' as const, content: first }] as ChatMessage[] : [])) ?? []), [record, first])
  return (
    <div className="pwcode-session pwcode-session-gone" data-session={sessionId} data-conversation={conversationId}>
      <div className="pwcode-main">
        <SessionView
          sessionKey={sessionDraftKey(sessionId, undefined)}
          foldEveryRun
          messages={messages}
          streamingMessage={null}
          onSend={async (text: string) => {
            if (asking) return false
            // pw back before the offer says so: the session answers, and
            // the words go as its view opens. With pictures kept, they stay
            // with them in the box, to go together.
            const now = await askPiko(sessionId, conversationId, true)
            if (now !== 'answers' || !conversationId || kept.images.length > 0) return false
            sendWhenOpen(conversationId, text)
            return true
          }}
          label="piko session"
          flush
          workingIndicator={false}
          composer={{
            attachments: false,
            shell: false,
            tools: false,
            requireModel: false,
            placeholder: 'Reply to piko',
            inputLabel: 'Message to this session',
            sendLabel: 'Send',
            notices: <>{!asking && <PikoGoneLine offer={offer} session={sessionId} conversation={conversationId} />}<ComposerImages images={kept.images} onRemove={kept.remove} />{notes}</>,
            settingsLeft: <>{settingsExtra}</>,
          }}
        />
      </div>
    </div>
  )
}

/** pw code's words around its parts (@parallelworks/piko reads them from
 *  use-intl), and `loading` until they are loaded. */
export function PwCodeWords({ children, loading = null }: { children: ReactNode; loading?: ReactNode }) {
  const [messages, setMessages] = useState<PwCodeMessages | null>(loadedMessages)
  useEffect(() => {
    if (messages) return
    let gone = false
    void loadMessages().then(m => { if (!gone) setMessages(m) }, () => {})
    return () => { gone = true }
  }, [messages])
  if (!messages) return <>{loading}</>
  return (
    <IntlProvider locale="en" messages={messages} timeZone={Intl.DateTimeFormat().resolvedOptions().timeZone}>
      {children}
    </IntlProvider>
  )
}

/** pw code's words for a part drawn before they are loaded: null until then. */
export function usePwCodeWords(): Translate | null {
  const [messages, setMessages] = useState<PwCodeMessages | null>(loadedMessages)
  useEffect(() => {
    if (messages) return
    let gone = false
    void loadMessages().then(m => { if (!gone) setMessages(m) }, () => {})
    return () => { gone = true }
  }, [messages])
  return useMemo(() => (messages ? createTranslator({ locale: 'en', messages, namespace: 'agents' }) as unknown as Translate : null), [messages])
}

// pw code's words, loaded once for the page: a chat switched to after the
// first draws its session in the same frame, not one load later.
let loadedMessages: PwCodeMessages | null = null
let loadingMessages: Promise<PwCodeMessages> | null = null
/** The box of a session with nothing to say of itself names who reads it. */
const withReply = (m: PwCodeMessages): PwCodeMessages => ({
  ...m, agents: { ...m.agents, detail: { ...m.agents.detail, composerPlaceholder: 'Reply to piko' } },
})
function loadMessages(): Promise<PwCodeMessages> {
  loadingMessages ??= loadPikoWords().then(m => (loadedMessages = withReply(m)), e => { loadingMessages = null; throw e })
  return loadingMessages
}

export interface PWCodeSessionProps {
  /** The Studio chat that holds the session; none for one the Code page
   *  shows that no chat does. */
  conversationId?: string
  machine: string
  sessionId: string
  username: string
  /** Studio notes drawn over the composer: the chat's tools. */
  notes?: ReactNode
  /** Studio parts drawn in the composer's settings row, left: what answers. */
  settingsExtra?: ReactNode
  /** The message the session was started with, shown until its transcript
   *  is read. */
  first?: string
  /** /clear made a new session, which the Code page's pane moves to. */
  onMoved?: (session: string) => void
}

const noop = () => {}

// The platform's model list sets when a paste is saved as a file rather than
// sent as text, before the session reports its own limit; the Studio's chat
// does not hold that list, so until then a paste stays text.
const pasteApi = { uploadPaste: pwCode.uploadPaste, usePlatformModels: () => NO_MODELS }
const NO_MODELS = { models: [] }
const NO_NOTES: ChatMessage[] = []

/** A short screen, such as a phone on its side, starts with the task list
 *  folded: open, it would cover the transcript the composer leaves. */
function tasksStartOpen(): boolean {
  return !window.matchMedia?.('(max-height: 32rem)').matches
}

/** A chat record's messages to draw while the session is read: what was
 *  said and the steps the record kept of it. */
function storedMessages(list: unknown[] | undefined): ChatMessage[] | undefined {
  const out = (list ?? []).flatMap(m => {
    const x = m as Partial<ChatMessage>
    return typeof x.id === 'string' && (x.role === 'user' || x.role === 'assistant') && (x.content || x.parts?.length)
      ? [{ id: x.id, role: x.role, content: x.content ?? '', parts: x.parts, parentId: x.parentId, timestamp: x.timestamp, model: x.model }]
      : []
  })
  return out.length ? out : undefined
}

const NO_ROWS: ChatMessage[] = []

/** The chat's messages as this page has them from the Studio's own stream,
 *  which carries a new chat's first reply while the session's view opens:
 *  drawn, with the reply as it is written, until the session's transcript
 *  arrives. Undefined where the page streams nothing of the chat, or its
 *  record has every reply the stream brought. What the person sent after
 *  the first message, which the stream does not carry, comes from the
 *  record and from the chat's own queue: `waiting` under the reply while it
 *  is written, below it once it ended. */
function useStreamedHere(conversationId: string | undefined, record: readonly ChatMessage[] | undefined): { drawn: ChatMessage[] | undefined; waiting: ChatMessage[] } {
  const { currentConversation, isStreaming, queuedMessages } = useChat()
  const ours = !!conversationId && currentConversation?.id === conversationId
  const messages = ours ? currentConversation?.messages : undefined
  const queued = ours ? queuedMessages : undefined
  return useMemo(() => {
    const here = storedMessages(messages)
    const replies = (list: readonly ChatMessage[] | undefined) => (list ?? []).filter(m => m.role === 'assistant').length
    if (!here || !(isStreaming || replies(here) > replies(record))) return { drawn: undefined, waiting: NO_ROWS }
    const ids = new Set(here.map(m => m.id))
    const later = (record ?? []).filter(m => m.role === 'user' && !ids.has(m.id))
    const waits = queued ?? NO_ROWS
    return isStreaming ? { drawn: here, waiting: later.length || waits.length ? [...later, ...waits] : NO_ROWS }
      : { drawn: later.length ? [...here, ...later] : here, waiting: waits }
  }, [messages, queued, isStreaming, record])
}

/** The chat's record's messages (chatRecord.ts): the one kept from the
 *  chat's open first, then read here, since what it says of the messages
 *  not sent may have changed since (a new chat's first message is marked
 *  so once the Studio gives up starting piko, after the chat was read). */
function useChatMessages(conversationId: string | undefined): { record: ChatMessage[] | undefined; owed: Owed | undefined; unsent: Unsent[]; unfinished: Unsent | null; lostMaybe: string | null; stopped: StoppedTurn[]; reread: () => void; replyModels: ReadonlyMap<string, string> } {
  const [record, setRecord] = useState(() => cachedChat(conversationId))
  const [reads, setReads] = useState(0)
  useEffect(() => {
    if (!reads) setRecord(cachedChat(conversationId))
    if (!conversationId) return
    let gone = false
    readChat(conversationId).then(c => {
      if (gone) return
      setRecord(c)
      // Read anew for a change made here: the chat's link (its tools
      // note) follows.
      if (reads) chatRead(conversationId, c)
    }, () => {})
    return () => { gone = true }
  }, [conversationId, reads])
  // The record changed on the server (a message sent from here): read anew.
  const reread = useCallback(() => {
    if (conversationId) forgetChat(conversationId)
    setReads(n => n + 1)
  }, [conversationId])
  // Another message kept in this chat (KEPT_MORE_EVENT): read anew, so its
  // Not sent card shows.
  useEffect(() => {
    const on = (e: Event) => { if ((e as CustomEvent<{ conversationId?: string }>).detail?.conversationId === conversationId) reread() }
    window.addEventListener(KEPT_MORE_EVENT, on)
    return () => window.removeEventListener(KEPT_MORE_EVENT, on)
  }, [conversationId, reread])
  return useMemo(() => ({ record: storedMessages(record?.messages), owed: (record?.pwcode as { owed?: Owed } | null | undefined)?.owed, unsent: unsentOf(record?.messages), unfinished: unfinishedOf(record?.messages), lostMaybe: mayBeLost(record?.messages), stopped: stoppedTurnsOf(record?.messages), reread, replyModels: replyModelsOf(record?.messages) }), [record, reread])
}

/** What a command typed in the composer opens here in place of being sent. */
const PANELS = ['models', 'claude'] as const
const NO_CARDS: Unsent[] = []
/** A session drawn from the copy the Studio kept while piko on this
 *  computer does not answer: its newest turns may be missing. */
/** How long a kept copy's read may take before the Studio is asked afresh
 *  whether piko answers. */
export const OLD_COPY_ASK_MS = 4000
export const OLD_COPY = 'piko on this computer is not answering, so this is the copy the Studio kept, and its newest turns may be missing. They show once piko answers.'
// The reply running now, as turnFailure.ts draws it.
const LIVE = { live: true }

function SessionPane({ conversationId, machine, sessionId, username, notes, settingsExtra, first, onMoved }: PWCodeSessionProps) {
  const [note, setNote] = useState('')
  const notify = useCallback((text: string) => setNote(text), [])
  const { current: panel, open: openPanel, close: closePanel, handleLocally, addsToTranscript } = usePanelHost(PANELS)
  // /clear makes a new session: the chat goes on with it, as PW Code on the
  // web moves to it.
  const onCleared = useCallback((newId: string) => {
    if (!newId || newId === sessionId) return
    const follow = conversationId ? followCleared(conversationId, newId) : Promise.resolve()
    follow.then(() => onMoved?.(newId), (e: unknown) => setNote(describeError(e)))
  }, [conversationId, sessionId, onMoved])
  const sessions = pwCode.useSessions()
  const listed = sessions.data?.sessions?.find(s => s.id === sessionId && s.machineId === machine)
  const read = pwCode.useSessionDetail(machine, sessionId, listed)
  const { data: detail, mutate, fresh } = read
  // The conversation takes the session from the list, else from its
  // transcript, which carries no machine for one the Studio reaches itself:
  // a session not listed (just made, or its daemon ended) sent Stop to an
  // unfilled machine. It is the machine the session is open on.
  const detailOn = useMemo(() => detail && !detail.machineId ? { ...detail, machineId: machine } : detail, [detail, machine])
  const machineRead = pwCode.useMachine(machine)
  // A limit changed in Settings, piko (here or in another tab) is read again
  // at once: the listing may follow its feed, which does not carry it.
  const recheckMachine = machineRead.recheck
  useEffect(() => onPolicyChanged(() => recheckMachine()), [recheckMachine])

  const goalNotice = useGoalNotice()
  const pkgConversation = usePwCodeConversation({
    api: pwCode,
    machine,
    sessionId,
    sessions: { data: sessions.data, mutate: sessions.mutate },
    detail: { ...read, data: detailOn },
    describeError,
    notify,
    onCleared,
    // A session moved to another machine is continued from there again.
    onMoved: noop,
    goalNotice,
  })
  // The words of a reply piko takes back to try its model again stay on
  // screen while it tries (keptWords.ts).
  const keptWords = useKeptWords(pkgConversation.onEvent)
  // A turn stopped before piko's first word: the chat keeps its message,
  // which then stays there and not in the box (stoppedTurns.ts).
  const [stop, setStop] = useState<StopNote | null>(null)
  const clearStop = useCallback(() => setStop(null), [])
  const stopSeen = useStopSeen(keptWords.onEvent, pkgConversation.messages, setStop)
  // The mode, model and effort shown are the newer of the feed's newest
  // state and the session as read (newestState.ts).
  const newest = useNewestState(machine, sessionId, pkgConversation.liveState, detail, stopSeen)
  const onFeed = newest.onEvent
  const conversation = useMemo(() => newest.live === pkgConversation.liveState ? pkgConversation : { ...pkgConversation, liveState: newest.live },
    [pkgConversation, newest.live])
  const { liveState, transcript, messages, streaming, queued, notice, dismissNotice, showError, addDirs, allowedDirs } = conversation

  const imageNumbers = useRef(0)
  // A subagent's composer closes whenever another conversation is in view.
  const [keptImages] = useState<KeptImages>(() => new Map())
  // piko gone from this computer: the pictures waiting in the box, and
  // those of a message refused, are kept while the chat shows its line, and
  // come back with the session's view once piko is (pikoGone.tsx). Said
  // gone as the view closes (the line takes its place in the same render
  // that learns it), not as it was last drawn.
  const said = usePikoSaid(sessionId, conversationId)
  const keepGone = useCallback(() => pikoSaid(sessionId, conversationId) === 'gone', [sessionId, conversationId])
  const composerImages = useComposerImages({ machine, sessionId, messages: transcript?.messages, after: conversation.imageSeq, numbering: imageNumbers, keep: { in: pikoGoneImages, as: sessionId, when: keepGone }, onError: notify })
  const { connected, disconnected } = pwCode.useSessionEvents(machine, sessionId, fresh ? conversation.cursor : undefined, onFeed)
  const staleFor = useStaleFor(detail, connected)
  const page = usePwCodeComposer({
    api: pwCode,
    machine,
    sessionId,
    conversation,
    machineInfo: machineRead.machine,
    feed: { connected, disconnected },
    staleFor,
    images: composerImages,
    handleLocally,
    notify,
    onCleared,
    onArchived: noop,
  })
  const { composer: state, background } = page
  // What is sent keeps this view until it is answered, so what piko gone
  // refuses comes back to this box before the chat's line takes its place.
  const pageSend = page.send
  // One to this computer's piko asks meanwhile whether piko is being
  // started for it (pikoStarting.ts), which the composer then says.
  // Its words are kept in the browser until the send ends (heldSends.ts).
  const sendHeld = useCallback((...a: Parameters<typeof pageSend>) => {
    if (conversationId) announceSent(conversationId)
    return heldWhile(conversationId, machine, sessionId, () => whileSending(sessionId, machine === STUDIO_MACHINE ? watchStart(machine, sessionId, pageSend(...a)) : pageSend(...a)))
  }, [conversationId, sessionId, machine, pageSend])
  const uploads = useSyncExternalStore(composerImages.uploads.subscribe, composerImages.uploads.getSnapshot)
  usePikoStartingWhile(machine, sessionId, machine === STUDIO_MACHINE && (!!composerImages.taking || uploads.size > 0))
  const pikoStarting = usePikoStarting(machine, sessionId) && machine === STUDIO_MACHINE
  // Stop while piko starts ends the wait, as Do not send does: piko's own
  // Stop waits for the send it would end, which then goes and is stopped.
  // A send held while piko gives no answer ends too (keptUntilAnswer).
  const pageStop = page.turn.stop
  const stopTurn = useCallback(() => {
    if (pikoStarting) { void endWait(machine, sessionId); return }
    if (machine === STUDIO_MACHINE) endKept(sessionId)
    void pageStop()
  }, [pikoStarting, machine, sessionId, pageStop])

  // A subagent is shown in place of the main transcript, as PW Code on the
  // web shows one picked in its status row.
  const [agent, setAgent] = useState<string | undefined>(undefined)
  useEffect(() => { setAgent(undefined) }, [sessionId])
  useBackgroundShortcut(background, !agent)
  const sessionView = useRef<SessionViewHandle>(null)
  const sendNow = useSendNowProps(page.sendNow, machine)
  useEffect(() => { noteMachineName(machine, page.machineName) }, [machine, page.machineName])
  const keptRecall = useKeptRecall(page.recall)
  // The message the chat started with, where it is the session's to run.
  const { pending, recall, putBack } = useFirstMessage({
    conversationId,
    view: sessionView,
    read: !!detail || !!read.error,
    open: !!detail && fresh && !!transcript && !state.disabled,
    send: sendHeld,
    recall: keptRecall.recall,
    notify,
  })
  // What a page closed before its send ended left: back in the box with a
  // line where neither the chat nor piko has it (heldSends.ts).
  const held = useHeldSends({ chat: conversationId, live: connected, transcript, drawn: !agent, putBack })
  // What this page still sends, where the session cannot be drawn (piko
  // does not answer): its words with a line, as they are nowhere else on
  // the page while the send waits for piko.
  // A send held while piko gives no answer, its words in their bubble.
  const keptHere = useKept(machine === STUDIO_MACHINE ? sessionId : '')
  const sendsGoing = useSendsGoing(conversationId)
  const switcher = useSwitcherState()
  const agents = useSessionAgents(conversation)
  const [tasksOpen, setTasksOpen] = useState(tasksStartOpen)

  // The person's earlier messages as they typed them, without the turns
  // the Studio carried over to the session (carried.ts).
  const history = useMemo(() => promptHistory(username, { id: sessionId, messages: withoutCarried(transcript?.messages) }), [username, sessionId, transcript?.messages])
  const draftKey = sessionDraftKey(sessionId, detail)
  useAwayRecap({ machine, sessionId, draftKey, turnEndSeq: transcript?.turnEndSeq, idle: page.idle })
  const pastes = useComposerPastes(pasteApi, { machine, sessionId, liveState, detail, describeError })
  const { remember: rememberEffort } = useStartEffort()
  const settings = pwCode.useSessionSettings({
    ...sessionSettingsOptions(machine, conversation, page),
    onPatched: () => void mutate(),
    onError: showError,
    // An effort picked here is the one new sessions start at, as a model
    // picked here is the one they start on (server-go chat, pwcodelast.go).
    onEffortPicked: rememberEffort,
  })
  // The chat bar's engine button names the model this session runs on now.
  useEffect(() => { if (conversationId) announceModel(conversationId, settings.model.value) }, [conversationId, settings.model.value])
  // The models of piko's own list, and a pick that crosses to or from one,
  // which moves the chat after it says what that sends.
  const endpoints = useEndpointModels()
  // The daemon is the chat's (its link's endpoint, server-go
  // pwcode/endpointwho.go): the model alone does not say it, as an entry
  // the person made is the account's piko's where they are signed in. A
  // session with no chat goes by its model.
  const chat = useSession(conversationId ?? null)
  const onEndpoint = conversationId ? !!chat.endpoint : !!endpointOf(settings.model.value)
  const move = useMovePick(conversationId, settings.model.value, onEndpoint, endpoints.models)
  // The chat's title follows the session's name: the Studio has taken it by
  // the time this view reads it, so the chat list is read again.
  const name = listed ? listed.name || listed.autoName || '' : detail?.name || detail?.autoName || ''
  useEffect(() => { if (conversationId && name) announceName(conversationId, name) }, [conversationId, name])
  const screen = usePwCodeSessionScreen({
    conversation,
    composer: page,
    read,
    machine: machineRead,
    staleFor,
    settings,
    images: composerImages.images,
    describeError,
  })

  // A send that waited for piko (sendsGoing) ended: piko answered it, so the session is read again at
  // once, and its words show there in place of the line.
  const wasGoing = useRef(0)
  const failedNow = screen.failed
  const retryRead = screen.retry
  useEffect(() => {
    const ended = sendsGoing.length < wasGoing.current
    wasGoing.current = sendsGoing.length
    if (ended && failedNow) retryRead()
  }, [sendsGoing.length, failedNow, retryRead])
  // piko on this computer not answering this chat (a stall; or, for one
  // of the account's, the account's daemon), as the chat bar asks every few
  // seconds (PWCodeEngine.tsx). The session is then undrawn, or drawn from
  // the copy the Studio kept, which may lack its newest turns: its reads
  // wait longer each time they fail, so once piko answers it is read at once.
  const engineNow = useEngine(conversationId ?? null).info
  const pikoSilent = machine === STUDIO_MACHINE && (!!engineNow?.stalled || (!!engineNow?.activateWhy && !onEndpoint))
  // The copy is old until a read of this visit answers (a failed one still
  // counts as the visit's read for fresh, so its error is looked at too).
  const notRead = !fresh || !!read.error
  // The Studio keeps that piko answered for a while: a kept copy whose read
  // has not answered in a few seconds asks it afresh, so the line comes.
  const copyNotRead = machine === STUDIO_MACHINE && !!detail && notRead && !failedNow && !pikoSilent
  useEffect(() => {
    if (!copyNotRead) return
    const t = window.setTimeout(() => void readEngine(conversationId ?? null, false, true), OLD_COPY_ASK_MS)
    return () => window.clearTimeout(t)
  }, [copyNotRead, conversationId])
  // A stall that ends counts too: the Studio keeps the account's daemon as
  // not answering a little longer, while its session can be read already.
  const stalledNow = machine === STUDIO_MACHINE && !!engineNow?.stalled
  const was = useRef({ silent: pikoSilent, stalled: stalledNow })
  useEffect(() => {
    const back = (was.current.silent && !pikoSilent) || (was.current.stalled && !stalledNow)
    was.current = { silent: pikoSilent, stalled: stalledNow }
    if (back && (failedNow || notRead)) retryRead()
  }, [pikoSilent, stalledNow, failedNow, notRead, retryRead])

  // Less the commands the Studio does not send, and the terminal's, which
  // its palette names.
  const commands = useMemo(() => {
    if (!page.palette) return []
    const out = notListed(page.palette)
    return screen.commands.filter(c => !out.includes(c.name))
  }, [screen.commands, page.palette])

  // A newer pw for the session's machine, which /upgrade installs from here.
  const pwUpdate = usePwUpdate({
    upgrade: pwCode.upgradePw,
    machine: machineRead,
    sessionId,
    archived: !!listed?.archivedAt,
    notify,
    onError: showError,
  })

  // The chat list and the menu mark the chat as the session is now, and a
  // reply that ends in front of the person is seen.
  const running = page.turn.running
  useNoticeState(conversationId, running, transcript ? pendingApprovals(transcript).length : 0, personsMessages(transcript?.messages.slice(transcript.paged ?? 0)))

  // Until the session's transcript first arrives, the chat's own record of
  // it (read as this person, chatRecord.ts) is drawn, as before the session
  // view: a first open over a slow relay shows the conversation at once.
  const { record, owed, unsent, unfinished, lostMaybe, stopped, reread, replyModels } = useChatMessages(conversationId)
  // A steer or a queued message piko's daemon lost before it landed is the
  // chat's own Not sent card's; the view's own copy of it, which no daemon
  // will take, is not shown as waiting too, nor later as a message.
  const copiesThere = !!transcript
  // The view's copies come with its transcript: until it is there (a chat
  // opened again shows its record's cards first), no card is counted seen.
  // A message still in this window while its pictures upload never reached
  // piko's daemon, so no card is of it: none claims it, whatever its words.
  const going = conversation.unsent
  const claimed = useMemo(() => {
    const inWindow = new Set(going.map(u => u.id))
    const sent = <T extends { id?: unknown }>(list: readonly T[]) => inWindow.size ? list.filter(q => typeof q.id !== 'string' || !inWindow.has(q.id)) : list
    return claimLostCopies(conversationId ?? sessionKey(sessionId), copiesThere ? unsent : NO_CARDS, sent(queued), sent(messages))
  }, [conversationId, sessionId, copiesThere, unsent, queued, messages, going])
  const shownQueued = useMemo(() => withoutClaimed(queued, claimed), [queued, claimed])
  const rowless = useRowlessRecall(recall, page.handedBack > 0 || shownQueued.some(m => conversation.canRemoveQueued(m.id)), sessionView)
  // A message sent here changes the chat's record: one listed as not sent
  // is named sent again (by its Retry, or from the box with its words), and
  // one marked not sent since the record was read shows. It is read anew
  // after each, and as each turn ends.
  // A notice that an earlier message was not sent as piko was not running
  // goes once one sent from here does; one that piko does not answer goes
  // once it answers: a message taken, a turn ended, the session drawn again.
  const saidNow = useRef({ notice: notice?.text, note })
  saidNow.current = { notice: notice?.text, note }
  const answered = useCallback((sent: boolean) => {
    const untrue = (t: unknown) => saysNotAnswering(t) || (sent && notSentAsNotRunning(t))
    if (untrue(saidNow.current.notice)) dismissNotice()
    if (untrue(saidNow.current.note)) setNote('')
  }, [dismissNotice])
  const send = useCallback(async (text: string) => {
    const took = await sendHeld(text)
    if (took) {
      reread()
      answered(true)
    }
    return took
  }, [sendHeld, reread, answered])
  // What the chat queued while its first reply runs goes first, in order
  // (queuedToSession.ts); then what is sent from here.
  const sendInOrder = useQueuedToSession({ conversationId, open: !!detail && !!transcript && !state.disabled && pending === undefined, send, putBack, holdsImages: composerImages.images.length > 0, notify })
  const wasRunning = useRef(running)
  useEffect(() => {
    if (wasRunning.current && !running) { reread(); answered(false) }
    wasRunning.current = running
  }, [running, reread, answered])
  // The session drawn again after it could not be.
  const drawnNow = !!detail && !failedNow
  const wasFailed = useRef(!!failedNow)
  useEffect(() => {
    if (failedNow) wasFailed.current = true
    else if (drawnNow && wasFailed.current) { wasFailed.current = false; answered(false) }
  }, [failedNow, drawnNow, answered])
  // The chat keeps a stopped turn's reply as its turn ends, which may come
  // after the record was read anew: the message the stop gave back is held
  // aside while it is read again, and goes back into the box where the
  // record does not draw it. While a subagent shows, what came back waits
  // for the main composer's return.
  const stopHold = useStopHold({ stop, clear: clearStop, conversationId, sessionId, running, turns: stopped, record, reread, handedBack: page.handedBack, putBack })
  useTakeHandedBack(sessionView, page, { shown: !agent, holdsImages: composerImages.images.length > 0, hold: stopHold.hold, letGo: stopHold.letGo ? keptRecall.letGoNext : undefined })
  // The Studio marks a turn piko kept nothing of as the session is read on
  // the chat's open (with its transcript), which may come after the record
  // was read: where the record's last turn may be such a one, it is read
  // once more when the session's transcript first arrives.
  const lostRead = useRef(false)
  useEffect(() => {
    if (!detail || !transcript || lostRead.current) return
    lostRead.current = true
    if (lostMaybe) reread()
  }, [detail, transcript, lostMaybe, reread])
  // A message with files goes through the chat's stream with them; one
  // put away is kept so by the chat. Either way the record is read anew.
  const resend = useCallback(async (m: Unsent) => {
    if (!conversationId) return false
    const took = await resendThroughStream(conversationId, m)
    reread()
    return took
  }, [conversationId, reread])
  // The last turn did not finish where piko kept its message: Retry sends
  // the message again, as the Not sent card's does.
  const retryUnfinished = useCallback((m: Unsent) => (m.files.length ? resend(m) : sendInOrder(m.text)), [resend, sendInOrder])
  const dismiss = useCallback(async (m: Unsent) => {
    if (!conversationId) return false
    const done = await dismissUnsent(conversationId, m.id)
    if (done) reread()
    return done
  }, [conversationId, reread])
  const { drawn: streamed, waiting: sentLater } = useStreamedHere(conversationId, record)
  const stored = useMemo(() => {
    if (detail) return undefined
    if (streamed) return streamed
    const said = first ?? pending
    return record?.length ? record : (said ? [{ id: 'pw-first', role: 'user' as const, content: said }] as ChatMessage[] : undefined)
  }, [detail, streamed, record, first, pending])
  const fromStream = !!stored && stored === streamed
  // While piko does not answer, what there is to draw stays drawn with the
  // line, whatever the session's read says: the copy the Studio kept, else
  // the chat's own record. The read's error shows only where there is
  // nothing to draw. A chat whose engine answer never says so (one on an
  // endpoint) learns it from the read's error, and nothing then reads it
  // again by itself, so its line has Try again.
  const readSilent = machine === STUDIO_MACHINE && !!read.error && saysNotAnswering(describeError(read.error))
  const oldCopy = (pikoSilent || readSilent) && (detail ? notRead : !!record?.length)
  const failedShown = screen.failed && !oldCopy
  // The session's transcript holds what the Studio sent it, the turns it
  // missed before the person's message: the chat draws those turns from
  // its record, where they came, and the message as the person typed it.
  // A failed turn is said once, in the Studio's words where the key is the
  // matter, with the way out over the composer (turnFailure.ts).
  const keyEntry = endpointOf(settings.model.value)
  // An entry whose key piko holds older than the saved one is the Studio's
  // own, listed or not (its endpoint may refuse the older key).
  const keyOlder = endpoints.models.some(m => m.endpoint === keyEntry && m.olderKey) || endpoints.failed.some(f => f.endpoint === keyEntry && f.olderKey)
  const keyOurs = keyOlder || endpoints.models.some(m => m.endpoint === keyEntry && m.ours)
  // A failed reply's own model, where the endpoint may not serve it
  // (modelGone.ts): the chat's record of that reply (piko names a reply by
  // the message it answers), else the session's model as the reply came
  // in while the chat was open. Neither known, it is said with no entry,
  // and only in a session that has been on an endpoint's model.
  const [lastOnEndpoint, setLastOnEndpoint] = useState('')
  useEffect(() => { if (keyEntry) setLastOnEndpoint(settings.model.value ?? '') }, [keyEntry, settings.model.value])
  const [seenOn, setSeenOn] = useState<Readonly<Record<string, string>>>({})
  const firstIds = useRef<{ session: string; ids: Set<string> } | null>(null)
  useEffect(() => {
    if (!transcript || stored) return
    if (firstIds.current?.session !== sessionId) { firstIds.current = { session: sessionId, ids: new Set(messages?.map(m => m.id)) }; return }
    const now = settings.model.value ?? ''
    for (const m of transcript.messages.slice(0, transcript.paged ?? 0)) firstIds.current.ids.add(m.id)
    const fresh = (messages ?? []).filter(m => m.role !== 'user' && !firstIds.current!.ids.has(m.id) && !(m.id in seenOn) && m.parts?.some(p => p.kind === 'error'))
    if (fresh.length && now) setSeenOn(was => ({ ...was, ...Object.fromEntries(fresh.map(m => [m.id, now])) }))
  }, [transcript, stored, sessionId, messages, settings.model.value, seenOn])
  const nowModel = settings.model.value
  const everOnEndpoint = !!(keyEntry || lastOnEndpoint)
  const gone = useCallback((id: string) => {
    const was = replyModels.get(id) ?? seenOn[id] ?? ''
    if (was) return endpointOf(was) ? { reply: was, now: nowModel, fixed: fixedOf(endpoints, endpointOf(was)) } : undefined
    return everOnEndpoint ? { reply: '', now: nowModel } : undefined
  }, [replyModels, seenOn, nowModel, endpoints, everOnEndpoint])
  const owner = useMemo<KeyOwner | undefined>(() => (keyEntry ? { name: keyEntry, ours: keyOurs, ...(keyOlder ? { older: true } : {}), gone } : { name: '', ours: false, gone }), [keyEntry, keyOurs, keyOlder, gone])
  const goneReply = useMemo(() => goneReplyOf(messages, gone), [messages, gone])
  const goneOurs = !!goneReply?.entry && !!fixedOf(endpoints, goneReply.entry)?.ours
  const kept = keptWords.kept
  // They belong to the reply running as piko took them back: a turn that
  // ended without its reply keeps them on that reply, by its id, also once
  // another turn follows, and nowhere where piko did not keep the reply.
  const streamingId = streaming?.id
  const [keptReply, setKeptReply] = useState<{ id: string; text: string } | null>(null)
  useEffect(() => {
    if (!streamingId) return
    if (kept) setKeptReply(was => (was?.id === streamingId && was.text === kept ? was : { id: streamingId, text: kept }))
    else setKeptReply(was => (was?.id === streamingId ? null : was))
  }, [streamingId, kept])
  // The line over the message box says why the last turn did not finish.
  const endTold = !!(detail && unfinished && !running && pikoKeptItSilently(transcript?.messages, unfinished.text))
  const [shownMessages, ended] = useMemo(() => {
    const list = withoutCarried(stored ?? withStopped(withEarlier(withoutClaimed(messages, claimed), record, owed), stopped))
    const withKept = keptReply && list ? list.map(m => (m.id === keptReply.id ? withKeptWords(m, keptReply.text) : m)) : list
    // A step's status as piko's words give it (stepFailed.ts): the
    // package reads only "Error:" and the exit code.
    const drawn = drawnMessages(withKept, owner, endTold)
    return [messagesWithStepOutcomes(withoutTurnEnds(drawn)), endedLast(drawn)] as const
  }, [stored, messages, claimed, record, owed, stopped, owner, keptReply, endTold])
  const shownStreaming = useMemo(() => messageWithStepOutcomes(shownMessage(withKeptWords(streaming, kept), owner, LIVE)), [streaming, kept, owner])
  useKeyStopTold(conversationId ?? sessionKey(sessionId), !stored && !!transcript, messages, owner)
  // Voice mode's way into this chat (voice/answer.ts): the person's words
  // go out as this composer sends a message, and the reply is read from
  // the session's transcript.
  const voiceAnswerer = useRef<Answerer | null>(null)
  useEffect(() => {
    voiceAnswerer.current = {
      conversationId: conversationId ?? null,
      busy: running,
      messages: shownMessages ?? [],
      send: text => { void sendInOrder(text) },
      stop: stopTurn,
    }
    setAnswerer('pwcode', voiceAnswerer.current)
  })
  useEffect(() => () => releaseAnswerer('pwcode', voiceAnswerer.current), [])

  // The library files its replies name open in the Library: its paths are
  // from its folder, on its machine.
  const listedMachine = sessions.data?.machines?.find(m => m.id === machine)
  const cited = useMemo(() => (detail && (machine === STUDIO_MACHINE || sessions.data) ? {
    machine: { id: machine, ...(machine !== STUDIO_MACHINE && listedMachine ? { name: listedMachine.name, hostname: listedMachine.hostname } : {}) },
    cwd: detail.workspace,
  } : null), [detail?.workspace, machine, !!sessions.data, listedMachine?.name, listedMachine?.hostname]) // eslint-disable-line react-hooks/exhaustive-deps

  // pw code there is not on this Studio's platform, and nothing went to it.
  const refused = useRefused(ofMachine(machine))
  const restart = refused && canRestart(refused)
    ? <RestartPWCode platform={refused} conversationId={conversationId ?? null} machine={machine} onRestarted={screen.retry} />
    : null
  const noticeText = notice?.text ?? note
  // A Stop that was not taken says so until what it names has ended.
  const stopNoticeHolds = notStoppedHolds(notice?.text, conversation.mainState, conversation.subagents)
  useEffect(() => { if (!stopNoticeHolds) dismissNotice() }, [stopNoticeHolds, dismissNotice])
  // A refusal for want of an ACTIVATE sign-in gets the one prompt every
  // feature shows, with Open Accounts.
  // A send the endpoint's notice speaks for is said there alone.
  const endpointStop = useEndpointStop(conversationId, sessionId)
  // piko gone is said by the chat's line alone.
  const noticeCard = (notice || note) && !saidByStop(noticeText, endpointStop) && !(said === 'gone' && noticeText === PIKO_GONE) && (needsActivate(typeof noticeText === 'string' ? noticeText : '')
    ? <NeedsActivate>{noticeText}</NeedsActivate>
    : (
      <NoticeCard tone={notice?.warn ? 'warning' : 'neutral'} onDismiss={() => { dismissNotice(); setNote('') }}>
        {noticeText}
      </NoticeCard>
    ))
  // The platform models pw code can run, for the model picker: ACTIVATE's
  // one line in their place while piko for the account does not answer.
  const platformModels = usePlatformModels(useEngine(conversationId ?? null).info?.activateWhy)

  // A question, plan or approval that arrives waits for the person: the
  // thread goes to it, as it would while following the turn, even when a
  // note over the composer moved the thread off its end meanwhile.
  const pane = useRef<HTMLDivElement>(null)
  // A chat that just became this session's: its box's text and focus come here.
  useCarriedComposer(conversationId, pane)
  // What the session has spent, for the status panel, the phone's menu and the line under the box:
  // its stored totals until a state frame on its feed brings the latest.
  const tokens = useMemo(() => sessionTokens({ live: liveState, stored: [listed, detail], subagents: conversation.subagents, context: conversation.context }),
    [liveState, listed, detail, conversation.subagents, conversation.context])
  const tokensKey = `${machine}/${sessionId}`
  useEffect(() => { showSessionTokens(tokensKey, tokens, () => pane.current) }, [tokensKey, tokens])
  useEffect(() => () => hideSessionTokens(tokensKey), [tokensKey])
  const waiting = transcript ? pendingApprovals(transcript).length : 0
  const waited = useRef(waiting)
  // Whether the session's transcript has been seen yet: a card already
  // waiting when the chat opens arrives with it.
  const seen = useRef(false)
  useEffect(() => {
    const timers: number[] = []
    const opening = !seen.current
    let moved = false
    if (waiting > waited.current) {
      // The card renders and grows after the event: the thread's own
      // "Jump to latest" goes to its end once it has settled.
      for (const ms of [150, 500, 1200]) {
        timers.push(window.setTimeout(() => {
          const jump = [...(pane.current?.querySelectorAll<HTMLButtonElement>('button') ?? [])].find(b => b.textContent?.trim() === 'Jump to latest')
          if (jump) jump.click()
          // And the keyboard goes to its first answer (session/focusAnswer.ts).
          if (!moved) moved = focusWaiting(pane.current, opening)
        }, ms))
      }
    } else if (waiting === 0 && waited.current > 0) {
      for (const ms of [100, 400]) timers.push(window.setTimeout(() => { focusComposer(pane.current) }, ms))
    }
    waited.current = waiting
    return () => { for (const t of timers) window.clearTimeout(t) }
  }, [waiting])
  useEffect(() => { if (transcript) seen.current = true }, [transcript])

  const openAccounts = () => openPanel('claude')
  const modelValue = settings.model.value ?? ''
  const modelName = modelValue ? endpointLabel(endpoints.models, modelValue, onEndpoint) || liveState?.modelNames?.[modelValue] || shortModel(modelValue) : ''
  // The first turn's clock is from when its message was sent, before piko
  // had the session.
  const sent = useModelWait(conversationId)
  const firstTurn = !!sent && Math.abs(Date.parse(transcript?.turnStartedAt ?? '') - sent.began) < 600_000 && (transcript?.messages.filter(m => m.role === 'user').length ?? 0) <= 1 && !transcript?.paged
  const shownActivity = useMemo(() => (screen.activity?.kind === 'working' && screen.activity.startedAt && !screen.activity.word && sent && firstTurn
    ? { ...screen.activity, startedAt: new Date(sent.began).toISOString() } : screen.activity), [screen.activity, sent, firstTurn])
  const wait = useSessionWait({ conversation, transcript, activity: shownActivity, approvals: waiting, model: modelName })
  const activityLine = (a: PwCodeSessionActivity | null): StatusActivity =>
    a ? brief => (a.kind === 'usageLimit'
      ? <UsageLimitWait resumeAt={a.resumeAt} onOpenAccounts={openAccounts} />
      : <SessionActivity activity={a.kind === 'working' && !a.word ? { ...a, word: wait.word } : a} brief={brief} />) : null
  const tasksNode = (todos: SubagentTasks | undefined) => todos?.length
    ? <SessionTasks todos={todos} open={tasksOpen} onOpenChange={setTasksOpen} />
    : null
  const status = (line: StatusActivity, { goal, tasks }: { goal?: ReactNode; tasks?: SubagentTasks }) =>
    line || goal || tasks?.length || agents.length > 0
      ? <SessionStatusRow conversation={conversation} activity={line} goal={goal} tasks={tasksNode(tasks)}
          agent={agent} onSelectAgent={setAgent} switcher={switcher} />
      : undefined
  const withQuiet = (row: ReactNode, quiet: ReactNode) => (row && quiet ? <>{row}{quiet}</> : row)
  const banner = <SessionBanner banner={screen.banner} />
  const earlier = useEarlierMessages(conversation, describeError)
  const contextRow = detail && !!detail.pullRequests?.length && <SessionPullRequests machine={machine} sessionId={sessionId} pullRequests={detail.pullRequests} />
  const place = detail && (
    <SessionPlace machine={machine} sessionId={sessionId} machineName={page.machineName} on={machineRead.machine ?? undefined}
      workspace={detail.workspace} added={addDirs} allowed={allowedDirs} />
  )
  const viewing = agent ? agents.find(a => a.id === agent) : undefined
  // A plan waiting on an answer is answered here (session/PlanAnswer.tsx).
  const plan = useMemo(() => openPlan(transcript ? pendingApprovals(transcript) : null), [transcript])

  return (
    <div className="pwcode-session" ref={pane} data-session={sessionId} data-conversation={conversationId} data-ended={ended ? '' : undefined}>
      <p className="sr-only" role="status">{screen.statusText}</p>
      <CitedPaths where={cited} busy={running} messages={transcript?.messages}>
        <BackgroundCommandsContext value={background}>
          {agent && (
            <SubagentView key={agent} machine={machine} sessionId={sessionId} subId={agent}
              listed={viewing} usage={liveState?.subagentUsage?.[agent]}
              subscribe={conversation.subscribe} loadPalette={page.loadPalette} sessionLock={page.sessionLock}
              sessionBanner={banner} notice={noticeCard} status={(line, { tasks }) => status(line, { tasks })} context={contextRow}
              modelNames={liveState?.modelNames} pastes={pastes} imageNumbers={imageNumbers} keptImages={keptImages} username={username}
              onSent={conversation.refreshSubagents} onBack={() => setAgent(undefined)} />
          )}
          <div className="pwcode-main" hidden={!!agent} onKeyDownCapture={rowless.onKeyDownCapture}>
            <SessionView
              ref={sessionView}
              sessionKey={draftKey}
              foldEveryRun
              messages={shownMessages}
              streamingMessage={fromStream ? undefined : stored ? null : shownStreaming}
              queuedMessages={fromStream ? sentLater : shownQueued}
              // Those the running turn took in: one piko has not answered for
              // yet only waits, whatever can be done with it.
              handedOverMessages={transcript?.notes ?? NO_NOTES}
              canRemoveQueued={conversation.canRemoveQueued}
              queueDelivery={conversation.queueDelivery}
              // A message whose pictures are still uploading is drawn as
              // the newest row with "Uploading" under it, and one whose
              // pictures failed comes back to the box with its warning
              // (showsUnsent is left false), so no message looks sent
              // before piko has it.
              unsent={page.unsent}
              onRetryUnsent={page.retryUnsent}
              {...sendNow}
              // The reply the page streams itself is the chat's turn, with its Stop.
              {...(fromStream ? {} : { turn: { running: page.turn.running, onStop: stopTurn, stopping: page.turn.stopping } })}
              onSend={sendInOrder}
              addsToTranscript={addsToTranscript}
              onApprovalAnswer={conversation.answerApproval}
              showAuthor={screen.showAuthor}
              currentUsername={username}
              loading={screen.loading && !stored}
              error={failedShown ? (
                <div className="pwcode-session-failed">
                  <p role="alert">{describeError(read.error) || 'The session could not be read.'}</p>
                  <button type="button" className="code-approval-more" onClick={screen.retry}>Try again</button>
                  {restart}
                </div>
              ) : undefined}
              banners={<>{banner}{earlier.notice}</>}
              label="piko session"
              flush
              find
              {...earlier.view}
              loadingStart={earlier.loadingStart}
              workingIndicator={false}
              dropFiles
              footer={<>
                {page.outputs.map(o => (
                  <OutputCard key={o.id} title={o.command} text={o.text} onDismiss={() => page.dismissOutput(o.id)} dismissLabel="Dismiss" />
                ))}
                {page.endNote && <NoticeCard><span className="pwcode-end-note">{page.endNote}</span></NoticeCard>}
                {/* What the turn waits for, until the transcript has the card. */}
                {!detail && conversationId && <PWCodeApprovals conversationId={conversationId} inline />}
                {plan && <PlanAnswer key={plan.id} approvalId={plan.id}
                  approvals={conversationId ? `/api/chat/pwcode/${encodeURIComponent(conversationId)}/approvals` : `/api/chat/pwcode/page/${encodeURIComponent(machine)}/${encodeURIComponent(sessionId)}/approvals`} />}
              </>}
              composer={{
                attachments: false,
                files: composerImages.files,
                shell: true,
                tools: false,
                allowEmpty: screen.allowEmpty,
                requireModel: false,
                history,
                recall: rowless.recall,
                disabled: state.disabled,
                placeholder: state.placeholder,
                inputLabel: 'Message to this session',
                sendLabel: 'Send',
                pastes,
                slash: { commands, label: 'Commands', onOpen: page.openPalette, loading: page.paletteLoading },
                activity: fromStream && conversationId ? <ReplyActivity conversationId={conversationId} name={modelName} /> : withQuiet(status(activityLine(shownActivity), {
                  goal: screen.goal && conversation.goal ? (
                    <GoalControl key={`${machine}/${sessionId}`} machine={machine} sessionId={sessionId}
                      label={screen.goal} status={conversation.goal} locked={state.locked} />
                  ) : null,
                  tasks: transcript?.todos,
                }), wait.quiet),
                notices: <>
                  {held.line && <NoticeCard testId="held-not-sent" onDismiss={held.dismiss}>{held.line}</NoticeCard>}
                  {screen.failed && sendsGoing.map((words, i) => (
                    <NoticeCard key={i} testId="held-going"><span role="status"><q className="pwcode-held-words">{words}</q> {HELD_GOING}</span></NoticeCard>
                  ))}
                  {!screen.failed && keptHere && <NoticeCard testId="held-kept"><span role="status">{HELD_GOING}</span></NoticeCard>}
                  {pikoStarting && <NoticeCard testId="piko-starting"><span role="status">{PIKO_STARTING}</span>{' '}<Button size="sm" variant="secondary" onClick={() => { void endWait(machine, sessionId) }}>{DO_NOT_SEND}</Button></NoticeCard>}
                  {screen.untrusted && <NoticeCard tone="warning">{screen.untrusted}</NoticeCard>}
                  {pwUpdate.notice && (
                    <PwUpdateNotice notice={pwUpdate.notice} starting={pwUpdate.starting} onUpdate={pwUpdate.update} onDismiss={pwUpdate.dismiss} />
                  )}
                  {noticeCard}
                  <EndpointStopNotice conversationId={conversationId} sessionId={sessionId} inComposer onRetry={send} />
                  {!running && <ModelGoneNotice reply={goneReply} current={settings.model.value} ours={goneOurs} onRetry={send} />}
                  {move.notice}
                  {restart && !failedShown && <NoticeCard tone="warning">{restart}</NoticeCard>}
                  {oldCopy && (
                    <NoticeCard tone="warning" testId="pwcode-old-copy">
                      {OLD_COPY}
                      {!pikoSilent && <> <button type="button" className="code-approval-more" onClick={screen.retry}>Try again</button></>}
                    </NoticeCard>
                  )}
                  {detail && <NotSent messages={unsent} send={sendInOrder} resend={resend} dismiss={dismiss} disabled={state.disabled} />}
                  {detail && unfinished && !running && pikoKeptItSilently(transcript?.messages, unfinished.text) && (
                    <Unfinished key={unfinished.id} turn={unfinished} retry={retryUnfinished} disabled={state.disabled} />
                  )}
                  <ComposerImages images={composerImages.images} onRemove={composerImages.remove} />
                  {notes}
                </>,
                context: contextRow,
                settingsLeft: <div className="chat-line">
                  {place}
                  <PermissionPicker
                    mode={screen.permission.mode}
                    ceiling={screen.permission.ceiling}
                    accepted={modesOffered(screen.permission.accepted, machine, machineRead.machine)}
                    onPick={m => { if (m !== 'plan') settings.setMode(m); else void pickPlan(machine, sessionId, screen.permission.mode).then(why => { if (why) showError(why) }) }}
                    disabled={screen.permission.disabled}
                  />
                  <AccountChip model={settings.model.value} account={settings.account.value} onOpen={openAccounts} />
                  {settingsExtra}
                  <ContextFull usage={conversation.context} tokens={tokens} />
                  {settings.saving && <span className="muted pwcode-saving">Saving…</span>}
                </div>,
                settingsRight: <>
                  <AgentModelControls
                    key={`${machine}/${sessionId}`}
                    api={pwCode}
                    platform={platformModels}
                    machine={machine}
                    machineName={page.machineName}
                    sessionId={sessionId}
                    claudeReady={screen.claude.available}
                    canStart={screen.canStart}
                    model={settings.model}
                    modelNames={liveState?.modelNames}
                    effort={settings.effort}
                    allocation={settings.allocation}
                    account={settings.account.value ?? undefined}
                    panel={panel}
                    onPanelChange={open => { if (!open) { closePanel('models'); return } openPanel('models'); void readEngine(conversationId ?? null, false, true) }}
                    onAccounts={openAccounts}
                    endpoints={endpoints}
                    onEndpoint={onEndpoint}
                    onPick={move.onPick}
                  />
                  {/* Speech goes to a voice service of its own: a chat on
                      the person's own endpoint sends its text nowhere else. */}
                  {!onEndpoint && <VoiceButton />}
                  <TerminalHandoff machine={machine} sessionId={sessionId} username={username} chatLabel={name || chatTitle(conversationId)} />
                </>,
                hint: state.hint || undefined,
              }}
            />
          </div>
        </BackgroundCommandsContext>
      </CitedPaths>
      {panel === 'claude' && (
        <AccountPanelModal key={`accounts:${machine}/${sessionId}`} machine={machine} machineName={page.machineName}
          sessionId={sessionId} machineFacts={screen.claude} waitingAtLimit={screen.waitingAtLimit}
          account={settings.account} onClose={() => closePanel('claude')}
          onMovedOthers={notify} onMoveError={showError} />
      )}
    </div>
  )
}

function SessionBanner({ banner }: { banner: PwCodeSessionScreen['banner'] }) {
  if (!banner) return null
  return (
    <NoticeBar tone={banner.tone} title={banner.title} action={banner.action} onAction={banner.act}>
      {banner.body}
    </NoticeBar>
  )
}

/** The chat's title as last read, which names its tab in the Studio's
 *  terminal where the session has no name of its own. */
function chatTitle(conversationId: string | null | undefined): string | undefined {
  const t = cachedChat(conversationId)?.title
  return typeof t === 'string' && t.trim() ? t : undefined
}
