import React, { Activity, useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore } from 'react'
import { ModelNotOffered } from '../components/ModelNotOffered'
import { focusSignIn, holdForSignIn, PWCodeSignInNotice, SignInAtOpen, useSignInFirst } from '../pwcode/signIn'
import { PWCodeUnsentDetail } from '../pwcode/unsent'
import { PWCodePlatformNotice } from '../pwcode/platform'
import { PikoMissingNotice } from '../pwcode/pikoMissing'
import { EndpointStopNotice, useEndpointDaemonFor } from '../pwcode/endpoints'
import { PIKO_OFFER_EVENT } from '../pwcode/pikoOffer'
import { useNewChatModel } from '../pwcode/useNewChatModel'
import { SIGN_IN_AGAIN, SIGN_IN_STOPPED, accountsHref } from '../accounts'
import { InfoIcon } from '@parallelworks/ui/icons'
import { embedded, SIGN_IN_TO_CHAT, signInClick, signInPlace } from '../signIn'
import {
  Button, Callout, Checkbox, EmptyState, Popover, PopoverClose, SearchInput, SegmentedControl, toast,
} from '@parallelworks/ui'
import { useEffectiveTheme } from '../theme'
import { SlashPalette } from '../components/SlashPalette'
import { ComposerEngineSlot, useAnsweredByPWCode } from '../pwcode/NewChatModel'
import { CHOOSE_MODEL, HELD_NONE_SAY, HELD_SAY, HELD_TITLE, openModelPicker, PwCodeOwnModel, useHeldModelCount, useModelHeld, usePikoListedCount } from '../pwcode/ownModel'
import { takeHanded, onFirstMessage } from '../pwcode/firstMessage'
import { NewChatTargetSlot } from '../pwcode/NewChatTarget'
import { dropLibraryStart, onStart, startOf } from '../pwcode/newChatStart'
import { assistantClosed, closedSaid, LEFT_OUT, NO_LIBRARY, noLibrary, sharedLeftOut } from '../assistantFolders'
import { CHAT_HERE_EVENT } from '../pwcode/chatHere'
import { answersNow, setNewChatEngine, useEngine } from '../chatEngine'
import { MentionPalette } from '../components/MentionPalette'
import { MentionLinks } from '../components/MentionLinks'
import { breakable } from '../components/breakable'
import { NextUp } from '../components/NextUp'
import { VoiceBar, VoiceButton } from '../components/VoiceMode'
import { type Answerer, releaseAnswerer, setAnswerer } from '../voice/answer'
import { endVoiceMode } from '../voice/mode'
import { rememberHash } from '../lastLocation'
import {
  ChatProvider, ChatThread, ChatEmptyState, AttachmentManager, useChat, type ChatLinkProps,
} from '@parallelworks/ui/ai'
import { StudioChatLayout } from '../components/ChatList'
import { ChatsManager } from '../components/ChatsManager'
import { ManageChatsRailItem } from '../components/ManageChatsRailItem'
import { createStudioAdapter, getChatListFilter, KEPT_IN_EVENT, type KeptIn, setChatListFilter, setViewerUsername } from '../adapter'
import { KEPT_MORE_EVENT } from '../chatGone'
import { carryTypedOnMove } from '../chat/carryKept'
import { boxHasFocus, followBoxFocus } from '../chat/focusAfterMove'
import { ChatImageViewer } from '../chatAttachments'
import { type AppConfig, useAppConfig } from '../config'
import { api, fetchModels, forgetModels, unmarkedModelId, type ModelsResponse } from '../api'
import { EFFORT_WORDS, setLabelScope, setPersona } from '../labelScope'
import { LibraryTicks, scopeLabel } from '../components/LibraryScope'
import { useChatScope } from '../chatScope'
import { SteerBridge } from './SteerBridge'
import type { Scope } from '../scope'
import { useLabelVocabulary } from '../labelVocabulary'
import { PersonaIcon } from '../components/PersonaIcon'
import { ConversationScrubber } from '../components/ConversationScrubber'
import { CHAT_MARKDOWN } from '../chatMarkdown'
import { SideViewHost } from '../components/RunPane'
import { PanelToggle } from '../components/StatusPanel'
import { ModelShare } from '../components/ModelShare'
import { ToolApproval } from '../components/ToolApproval'
import { TransferNoteWatcher } from '../components/TransferNoteWatcher'
import { GUFI_TOOL_RENDERERS, gufiToolPresentation } from '../components/GufiCommands'
import { EmptyChatBrand } from '../components/EmptyChatBrand'
import { SaveChatButton } from '../components/SaveChatButton'
import { EngineMarks, EngineNoteReader, PWCodeApprovals, PWCodeEngine, PWCodeGoneNotice, PWCodeModelNotice, PWCodeNotice, PWCodeWatcher, useSession } from '../components/PWCodeEngine'
import { fitControls, watchNotices } from '../chatTop'
import { PWCodeSession } from '../pwcode/PWCodeSession'
import { CarryOnLeave } from '../pwcode/session/carryComposer'
import { forgetSentStartDraft } from '../chat/startDraft'
import { useNames } from '../pwcode/chatNames'
import { BackgroundCommandHint } from '../pwcode/session/BackgroundCommandHint'
import { BACKGROUND_TOOL } from '@parallelworks/piko'

import { type ChatLink, useChatLink } from '../pwcode/useChatLink'
import { CitedPaths } from '../citedPaths'
import { VIEWER_CACHES_CLEARED } from '../viewerCache'
import { prefetchChat } from '../chatRecord'
import { setFrontChat } from '../notices'
import { PIKO_PERMISSION_WORDS } from '../pwcode/permissionWords'
import { chatListPlacement, TOUCH_QUERY, useMediaQuery } from '../phoneLayout'
import { PWCodeToolsNote } from '../pwcode/ToolsNote'
import { leavePage } from '../unsaved'

const PWCODE_TOOL_FOOTERS = { [BACKGROUND_TOOL]: BackgroundCommandHint }

/** The held empty state's button while pw code is not signed in: it goes to
 *  the step over the message box. */
const SIGN_PWCODE_IN = '#sign-pwcode-in'
const MODEL_STORAGE_KEY = 'studio.chat.lastModel'

/** Re-lists the conversation rail when the scope toggle changes, or a chat
 *  was made elsewhere (Continue in Assistant on the Code page), without
 *  remounting the provider and tearing down an open stream. */
function FilterReloader() {
  const { loadConversations } = useChat()
  // A chat's title follows its pw code session's name, wherever that is
  // changed.
  useNames()
  useEffect(() => {
    const on = () => { void loadConversations() }
    window.addEventListener('ade:chat-filter-changed', on)
    window.addEventListener('ade:chats-changed', on)
    return () => {
      window.removeEventListener('ade:chat-filter-changed', on)
      window.removeEventListener('ade:chats-changed', on)
    }
  }, [loadConversations])
  return null
}

/** Reads the open chat again when another message is kept in it
 *  (KEPT_MORE_EVENT), so it shows there, not sent, with Retry: once a
 *  reply being written ends, so the reply goes on as it is; what is typed
 *  in the box stays. */
function KeptReloader() {
  const { activeConversationId, isStreaming, loadConversation } = useChat()
  // Each message kept, numbered, so every one is read for, and the last
  // number read for.
  const [kept, setKept] = useState<{ id: string; n: number } | null>(null)
  const readFor = useRef(0)
  useEffect(() => {
    const on = (e: Event) => {
      const id = (e as CustomEvent<{ conversationId?: string }>).detail?.conversationId
      if (id) setKept(k => ({ id, n: (k?.n ?? 0) + 1 }))
    }
    window.addEventListener(KEPT_MORE_EVENT, on)
    return () => window.removeEventListener(KEPT_MORE_EVENT, on)
  }, [])
  // The provider reads no chat it wrote a reply to until half a second
  // after the reply ends; one read waiting for a reply waits past that.
  const waited = useRef(false)
  useEffect(() => {
    if (!kept || kept.n === readFor.current) return
    if (isStreaming) { waited.current = true; return }
    const later = setTimeout(() => {
      readFor.current = kept.n
      waited.current = false
      if (kept.id === activeConversationId) void loadConversation(kept.id)
    }, waited.current ? 600 : 0)
    return () => clearTimeout(later)
  }, [kept, isStreaming, activeConversationId, loadConversation])
  return null
}

/** Said when the set of models the listing marks locked or unavailable
 *  changes. */
const MARKS_CHANGED = 'ade:model-marks-changed'

/** Has the picker read the model list again when the marks change, so it
 *  says them at once, without drawing the chat again: what is in its box,
 *  an open card, the place read to and a queued message stay. */
function ModelsReloader() {
  const { refreshModels } = useChat()
  useEffect(() => {
    const on = () => { void refreshModels() }
    window.addEventListener(MARKS_CHANGED, on)
    return () => window.removeEventListener(MARKS_CHANGED, on)
  }, [refreshModels])
  return null
}

/**
 * "Retry with" links under a reply the model could not give (an empty
 * reply, or a provider still rate limiting after the server's waits):
 * `#retry-with=<model>&reply-to=<user message id>`. A click selects that
 * model and asks the same question again as a new branch, the way the
 * thread's own retry does. The model is selected first and the question
 * sent once the selection has taken, since the package's send reads the
 * selection it was rendered with.
 */
export function RetryWithModel() {
  const { currentConversation, selectedProvider, setSelectedProvider, sendMessage, isStreaming } = useChat()
  const [pending, setPending] = useState<{ model: string; content: string; attachmentIds?: string[]; parentId?: string } | null>(null)
  useEffect(() => {
    const on = (e: MouseEvent) => {
      const a = (e.target as HTMLElement | null)?.closest?.('a[href^="#retry-with="]') as HTMLAnchorElement | null
      if (!a) return
      e.preventDefault()
      e.stopPropagation()
      const m = /^#retry-with=([^&]+)(?:&reply-to=(.+))?$/.exec(a.getAttribute('href') ?? '')
      if (!m) return
      const msgs = currentConversation?.messages ?? []
      const replyTo = m[2] ? decodeURIComponent(m[2]) : null
      const asked = (replyTo && msgs.find(x => x.id === replyTo && x.role === 'user')) || [...msgs].reverse().find(x => x.role === 'user')
      if (!asked) return
      // The server's link may name a marked model by its marked id.
      const model = unmarkedModelId(decodeURIComponent(m[1]))
      setPending({ model, content: asked.content || '', attachmentIds: asked.attachments?.map(x => x.id), parentId: asked.parentId || undefined })
      setSelectedProvider(model)
    }
    document.addEventListener('click', on, true)
    return () => document.removeEventListener('click', on, true)
  }, [currentConversation, setSelectedProvider])
  useEffect(() => {
    if (!pending || isStreaming || selectedProvider !== pending.model) return
    setPending(null)
    void sendMessage(pending.content, pending.attachmentIds, pending.parentId)
  }, [pending, isStreaming, selectedProvider, sendMessage])
  return null
}

/**
 * A pw code session draws itself, so the chat's provider is not told of the
 * chat that shows one: it went on holding the chat open before it, and the
 * parts that read it (the copied reply, the suggestions, the engine's state,
 * a reply still being written) went on being that chat's. It lets go of
 * that chat before the session is painted; the reply runs on, and its chat
 * shows it when it is opened again. It lets go, too, of a chat whose first
 * message is the session's to run: the provider has it as sent, with a
 * reply of nothing.
 */
export function LeaveOtherChat({ conversationId, sessionShown }: { conversationId: string | null; sessionShown: boolean }) {
  const { currentConversation, clearCurrentConversation, isStreaming } = useChat()
  const other = sessionShown && !!currentConversation && currentConversation.id !== conversationId
  useLayoutEffect(() => { if (other) clearCurrentConversation() }, [other, clearCurrentConversation])
  const own = sessionShown && !isStreaming && !!currentConversation && currentConversation.id === conversationId ? conversationId : null
  useEffect(() => {
    if (!own) return
    const leave = () => { if (takeHanded(own)) clearCurrentConversation() }
    leave()
    return onFirstMessage(leave)
  }, [own, clearCurrentConversation])
  return null
}

/**
 * Selection persistence moved into the chat package (0.4.3+ remembers the
 * chosen model under its own key and validates it against the catalog),
 * which is what the studio's guard did. This carries a choice remembered
 * under the studio's old key across the upgrade, once, and retires the key.
 */
function migrateRememberedModel(): void {
  try {
    const legacy = localStorage.getItem(MODEL_STORAGE_KEY)
    if (legacy && !localStorage.getItem('aiChatSelectedModel')) localStorage.setItem('aiChatSelectedModel', legacy)
    if (legacy) localStorage.removeItem(MODEL_STORAGE_KEY)
  } catch { /* storage unavailable */ }
}

/** The package's last chosen model. One chosen while the listing put a
 *  mark on its id (" [unavailable]") is kept without it, since the picker
 *  lists that model by its own id now. Done before the chat is drawn,
 *  which reads it. */
const KEPT_MODEL_KEY = 'aiChat.model'
function unmarkKeptModel(): void {
  try {
    const kept = JSON.parse(localStorage.getItem(KEPT_MODEL_KEY) ?? 'null') as unknown
    if (typeof kept === 'string' && unmarkedModelId(kept) !== kept) localStorage.setItem(KEPT_MODEL_KEY, JSON.stringify(unmarkedModelId(kept)))
  } catch { /* storage unavailable, or not the package's */ }
}

// The phone layout's breakpoint in styles.css; the conversations list turns
// into the package's drawer at the same width the bottom bar appears.
const PHONE_QUERY = '(max-width: 760px)'

/** How many pw code chats stay drawn, hidden, once left. */
const KEPT_SESSIONS = 3

interface KeptSession { conversationId: string; machine: string; sessionId: string; link: ChatLink }

/**
 * The pw code chats to draw: the open one, when it shows its session, and
 * the ones opened just before it, which stay drawn but hidden (Activity),
 * so a return to one is immediate. A chat set to the Studio
 * leaves the list, and the list empties when the viewer's caches do
 * (viewerCache.ts).
 */
function useKeptSessions(activeId: string | null, pw: ReturnType<typeof useChatLink>): KeptSession[] {
  const [kept, setKept] = useState<KeptSession[]>([])
  const current = activeId && pw.shown && pw.link?.session
    ? { conversationId: activeId, machine: pw.machine, sessionId: pw.link.session, link: pw.link }
    : null
  useEffect(() => {
    if (!activeId) return
    setKept(k => {
      const rest = k.filter(x => x.conversationId !== activeId)
      // Only once its link is read is a chat known to be another kind.
      if (!current) return rest.length === k.length ? k : rest
      const same = k[0]?.conversationId === current.conversationId && k[0].machine === current.machine && k[0].sessionId === current.sessionId && k[0].link === current.link
      return same ? k : [current, ...rest].slice(0, KEPT_SESSIONS)
    })
  }, [activeId, current?.machine, current?.sessionId, current?.link]) // eslint-disable-line react-hooks/exhaustive-deps
  useEffect(() => {
    const clear = () => setKept([])
    window.addEventListener(VIEWER_CACHES_CLEARED, clear)
    return () => window.removeEventListener(VIEWER_CACHES_CLEARED, clear)
  }, [])
  if (!current) return kept.filter(k => k.conversationId !== activeId)
  return [current, ...kept.filter(k => k.conversationId !== current.conversationId)].slice(0, KEPT_SESSIONS)
}

function usePhoneLayout(): boolean {
  const [phone, setPhone] = useState(() => matchMedia(PHONE_QUERY).matches)
  useEffect(() => {
    const mq = matchMedia(PHONE_QUERY)
    const on = () => setPhone(mq.matches)
    mq.addEventListener('change', on)
    return () => mq.removeEventListener('change', on)
  }, [])
  return phone
}

/** Puts text at the end of what the composer holds, the cursor after it. */
function insertInBox(text: string): void {
  const put = (tries: number) => {
    const box = document.querySelector<HTMLTextAreaElement>('.chat-canvas textarea')
    if (!box) { if (tries > 0) setTimeout(() => put(tries - 1), 100); return }
    const setter = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, 'value')?.set
    const next = box.value ? `${box.value.replace(/\s*$/, '')} ${text} ` : `${text} `
    setter?.call(box, next)
    box.dispatchEvent(new Event('input', { bubbles: true }))
    box.focus()
    box.setSelectionRange(next.length, next.length)
  }
  put(20)
}

/** What a new chat says with no model listed. Where people sign in the
 *  Studio runs on a server, so a model on "this computer" is not theirs. */
function noModelsBody(cfg: AppConfig, noCredential: boolean): string {
  if (cfg.signInStopped) return 'The platform no longer accepts your ACTIVATE sign-in. Sign in again under Settings, Accounts. Browsing and search work without it.'
  if (!cfg.signIn) return 'Sign in with ACTIVATE, or add an OpenAI-compatible endpoint such as a model server on this computer, under Settings, Accounts. Browsing, search, and adding material work without one.'
  if (!cfg.signInFirst) return 'Sign in with ACTIVATE, or add an OpenAI-compatible endpoint of your own, under Settings, Accounts. Browsing and search work without one.'
  return noCredential
    ? 'The models here need an account of your own. Sign in under Settings, Accounts. Browsing and search work without it.'
    : 'No model is listed for your account. Settings, Model access says more. Browsing and search work without one.'
}

/** The notice over the thread. A new chat that lists no model for want of
 *  an account says so itself (`saidBelow`), so the notice is not said twice.
 *  A key the endpoint refused, or one it asks for where none was sent,
 *  opens the endpoint's row of Settings, Accounts, where the key is put
 *  right, as piko's install dialog does. */
function CredBanner({ note, row, stopped, saidBelow, onDismiss }: { note: string; row?: 'activate'; stopped?: boolean; saidBelow: boolean; onDismiss: () => void }) {
  const { models } = useChat()
  if (saidBelow && !models.length) return null
  const at = /Put the right key in Settings, Accounts|Type its key in Settings, Accounts/.test(note) ? 'endpoint' : row
  return (
    <div className="cred-banner">
      <Callout
        variant="bar"
        tone="warning"
        live
        action={/Model access/.test(note)
          ? <Button variant="primary" size="sm" onClick={() => { location.hash = '#view=settings:access' }}>Open Model access</Button>
          : <Button variant="primary" size="sm" onClick={() => { location.hash = accountsHref(at) }}>{stopped && at !== 'endpoint' ? SIGN_IN_AGAIN : 'Open Accounts'}</Button>}
        onDismiss={onDismiss}
      >
        {note}
      </Callout>
    </div>
  )
}

/** What a visitor sees at the chat, and the way to sign in: a chat needs
 *  the person it belongs to. saidBelow: a new chat with no models says it in
 *  its own page, with the same button. */
function SignInToChat({ place, saidBelow }: { place: string; saidBelow: boolean }) {
  const { models } = useChat()
  if (saidBelow && !models.length) return null
  return (
    <div className="cred-banner" data-testid="sign-in-to-chat">
      <Callout
        variant="bar"
        tone="info"
        live
        action={place ? <Button variant="primary" size="sm" href={place} reloadDocument onClick={signInClick} {...(embedded() ? { target: '_blank' as const, rel: 'noopener' } : {})}>Sign in</Button> : undefined}
      >
        {place ? SIGN_IN_BODY : `${SIGN_IN_BODY} ${SIGN_IN_ELSEWHERE}`}
      </Callout>
    </div>
  )
}
const SIGN_IN_BODY = 'Sign in to chat. Each chat belongs to the person who started it.'
const SIGN_IN_ELSEWHERE = 'Open this Studio from ACTIVATE to sign in.'

/** What the Scope menu says of a chat that reads no library. */
const NO_LIBRARY_SAID = "No library: the shared library, your only one, is left out of this chat while it follows its folders' permissions (Preview)."

/** active: the chat is the view on screen. Find in the transcript listens
 *  for ⌘F / Ctrl+F on the whole page, so a hidden chat leaves the key to
 *  the view that is showing. */
export function ChatView({ active = true }: { active?: boolean } = {}) {
  useState(unmarkKeptModel)
  // The open conversation lives in the URL, so a refresh (or a shared link)
  // returns to the same session instead of an empty chat.
  const [chosenId, setActiveIdState] = useState<string | null>(() => {
    const m = location.hash.match(/^#chat=([0-9a-f-]{8,})$/i)
    return m ? m[1] : null
  })
  // A visitor who has not signed in opens no chat: a link to one keeps its
  // address, for after the sign-in, and the page asks them to sign in.
  const visitor = !!useAppConfig().signedOut
  const activeId = visitor ? null : chosenId
  const setActiveId = useCallback((id: string | null) => {
    setActiveIdState(id)
    const next = id ? `#chat=${id}` : ''
    if (location.hash !== next) {
      history.replaceState(null, '', `${location.pathname}${location.search}${next}`)
    }
    // Refreshing inside the platform frame reloads this app without its
    // hash, so the open conversation is remembered separately.
    rememberHash(next)
  }, [])
  const [showAttachments, setShowAttachments] = useState(false)
  const [showManage, setShowManage] = useState(false)
  // In a narrow window (a phone, or a desktop window under the phone
  // breakpoint) the conversations list is the package's drawer, opened by
  // the package's own button above the thread, and by the bottom-bar Assistant
  // item; the package closes it on a pick, a tap outside or Escape.
  const phone = usePhoneLayout()
  const touch = useMediaQuery(TOUCH_QUERY)
  const [railOpen, setRailOpen] = useState(false)
  useEffect(() => {
    const t = () => setRailOpen(o => !o)
    window.addEventListener('ade:toggle-chat-rail', t)
    return () => window.removeEventListener('ade:toggle-chat-rail', t)
  }, [])
  useEffect(() => { setRailOpen(false) }, [activeId])
  // The chat in front of the person: its notices are dealt with.
  const front = active && !showAttachments && !showManage ? activeId : null
  useEffect(() => {
    setFrontChat(front)
    return () => setFrontChat(null)
  }, [front])

  const adapter = useMemo(() => createStudioAdapter(), [])
  const [credNote, setCredNote] = useState<string | null>(null)
  // No model is listed since there is no account to list with (null until
  // known): a new chat's own page says so, with the way there.
  const [noCredential, setNoCredential] = useState<boolean | null>(null)
  const [signInAsked, setSignInAsked] = useState(false)
  useEffect(() => {
    const on = () => setSignInAsked(true)
    window.addEventListener(SIGN_IN_TO_CHAT, on)
    return () => window.removeEventListener(SIGN_IN_TO_CHAT, on)
  }, [])
  // The note on screen, readable from handlers defined before render.
  const credNoteRef = useRef<string | null>(null)
  credNoteRef.current = credNote
  const effectiveTheme = useEffectiveTheme()
  // Voice mode (voice/mode.ts) is the open chat's: leaving the chat ends it.
  useEffect(() => () => endVoiceMode(), [])
  const vocab = useLabelVocabulary()
  const [scope, setScope] = useState<Set<string>>(new Set())
  const [chatFilter, setChatFilterState] = useState<'all' | 'mine'>(getChatListFilter())
  const [chatEpoch, setChatEpoch] = useState(0)
  const [multiUser, setMultiUser] = useState(false)
  // Off means the server will not return anyone else's conversations,
  // so the show-all toggle has nothing to show and is hidden.
  const [sharedHistory, setSharedHistory] = useState(true)
  // Personas: a standing stance for the conversation, distinct from
  // skills, which the assistant loads per task. Remembered per browser so
  // a reload keeps the chosen one.
  const [personaList, setPersonaList] = useState<{ name: string; description: string; shared: boolean; icon: string }[]>([])
  const [persona, setPersonaState] = useState<string | null>(() => localStorage.getItem('ade-persona'))
  const [personaOpen, setPersonaOpen] = useState(false)
  const [personaFilter, setPersonaFilter] = useState('')
  useEffect(() => {
    fetch('/api/extensions').then(r => r.json()).then(d => setPersonaList(d.personas ?? [])).catch(() => {})
  }, [])
  useEffect(() => {
    setPersona(persona)
    if (persona) localStorage.setItem('ade-persona', persona)
    else localStorage.removeItem('ade-persona')
  }, [persona])

  // A key added or removed in Settings changes what the chat may list and
  // say: remount the provider so models and the credential notice refetch.
  useEffect(() => {
    const onAccessChange = () => {
      setCredNote(null)
      forgetModels()
      fetchModels({ refresh: true }).then(applyModels).catch(() => { /* the remount below refetches regardless */ })
      setChatEpoch(e => e + 1)
    }
    window.addEventListener('ade:model-access-changed', onAccessChange)
    return () => window.removeEventListener('ade:model-access-changed', onAccessChange)
  }, [])
  // piko's list changed (a key the Studio gave piko put right, in Settings
  // or through the API: pwcode/endpoints.tsx follows the count): the
  // listing, which uses the same key, is read again.
  useEffect(() => {
    const onPiko = () => { forgetModels(); fetchModels({ refresh: true }).then(applyModels).catch(() => {}) }
    window.addEventListener(PIKO_OFFER_EVENT, onPiko)
    return () => window.removeEventListener(PIKO_OFFER_EVENT, onPiko)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  // "Add to chat" from the Library hands a corpus path to the composer, the
  // way an editor drops a file reference into a prompt. The composer belongs
  // to the chat package, so the text goes in through the DOM: React tracks
  // the value on the element, and only the native setter plus an input event
  // makes it notice a change from outside.
  useEffect(() => {
    const onInsert = (e: Event) => {
      const text = (e as CustomEvent<{ text: string }>).detail?.text
      if (text) insertInBox(text)
    }
    window.addEventListener('ade-chat-insert', onInsert)
    return () => window.removeEventListener('ade-chat-insert', onInsert)
  }, [])
  const [scopeFilter, setScopeFilter] = useState('')

  // What the listing says, applied wherever it came from: the banner above
  // the thread, and, when the set of marked models changes, the picker's
  // list read again (ModelsReloader), the first mark included. The chat is
  // not drawn again for it, which would drop what is in the box, open
  // cards and the place read to.
  const marksRef = useRef<string>('')
  const listedRef = useRef(false)
  // A dismissed availability notice stays dismissed for that exact set of
  // marked models. It returns only when the set changes: a model marked or
  // cleared, or a lock turning into an outage. Kept per browser.
  const DISMISS_KEY = 'ade-marks-dismissed'
  const marksNote = useRef<{ text: string; marks: string } | null>(null)
  const dismissedMarks = () => { try { return localStorage.getItem(DISMISS_KEY) ?? '' } catch { return '' } }
  const dismissNote = () => {
    if (marksNote.current && marksNote.current.text === credNoteRef.current) {
      try { localStorage.setItem(DISMISS_KEY, marksNote.current.marks) } catch { /* storage unavailable */ }
    }
    setCredNote(null)
  }
  // The listing's own error, while it is the banner: a later listing that
  // works takes it away (a key put right through the API, say), as no
  // event comes for that.
  const errorNote = useRef<string | null>(null)
  const applyModels = (d: ModelsResponse) => {
    setNoCredential(d.kind === 'credential')
    if (d.error && !(d.models ?? []).length) { errorNote.current = String(d.error); setCredNote(String(d.error)); return }
    if (errorNote.current !== null && errorNote.current === credNoteRef.current) setCredNote(null)
    errorNote.current = null
    const impaired = (d.impaired ?? []) as { id: string; locked: boolean; reason?: string }[]
    const marks = impaired.map(m => `${m.id}:${m.locked ? 'L' : 'U'}`).sort().join(',')
    if (impaired.length) {
      // Say what the provider said. A lock gets the unlock step; anything
      // else is quoted, since guessing a cause misleads (this banner once
      // blamed an 8-hour key lock for a provider that was rejecting the
      // model names themselves).
      const locked = impaired.filter(m => m.locked)
      const reasons = [...new Set(impaired.map(m => m.reason).filter(Boolean))] as string[]
      const n = impaired.length
      const head = `${n} model${n === 1 ? ' is' : 's are'} marked [${locked.length ? 'locked' : 'unavailable'}] because the provider refused a test request`
      const why = locked.length
        ? ': it reports the key is locked. Unlock it, then Re-check under Settings, Model access.'
        : reasons.length ? `: "${reasons[0]}". Re-check under Settings, Model access, once the provider is answering again.` : '. Re-check under Settings, Model access.'
      const text = head + why
      marksNote.current = { text, marks }
      if (dismissedMarks() !== marks) setCredNote(text)
    } else {
      // Nothing marked any more: a later recurrence should be shown again.
      try { localStorage.removeItem(DISMISS_KEY) } catch { /* storage unavailable */ }
      if (marksRef.current && marksNote.current?.text === credNoteRef.current) setCredNote(null)
      marksNote.current = null
    }
    if (listedRef.current && marks !== marksRef.current) window.dispatchEvent(new Event(MARKS_CHANGED))
    listedRef.current = true
    marksRef.current = marks
  }
  // Keep the status fresh without a reload: ask again when the tab comes
  // back into view and every five minutes while it stays there. The
  // server answers from its cache and refreshes behind the answer, so
  // these are cheap.
  useEffect(() => {
    const tick = () => { if (document.visibilityState === 'visible') fetchModels().then(applyModels).catch(() => {}) }
    const onVisible = () => { if (document.visibilityState === 'visible') { forgetModels(); tick() } }
    document.addEventListener('visibilitychange', onVisible)
    const id = window.setInterval(() => { forgetModels(); tick() }, 5 * 60_000)
    return () => { document.removeEventListener('visibilitychange', onVisible); window.clearInterval(id) }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  useEffect(() => {
    migrateRememberedModel()
    // The model picker is the package's and renders labels from the id
    // alone, so a locked provider cannot be marked inside it (upstream
    // issue filed). The warning therefore lives here, above the thread,
    // where it cannot be missed or truncated.
    fetchModels().then(applyModels).catch(() => {})
    fetch('/api/me/model-key').then(r => r.json())
      .then(d => {
        setMultiUser(!!d.authEnabled)
        const shared = d.sharedHistory !== false
        setSharedHistory(shared)
        // A browser that stored 'all' before the setting was turned
        // off would otherwise sit on a scope it can no longer have.
        if (!shared && getChatListFilter() === 'all') {
          setChatListFilter('mine')
          setChatFilterState('mine')
          window.dispatchEvent(new Event('ade:chat-filter-changed'))
        }
      })
      .catch(() => {})
    // Both the no-models state and mid-conversation credential failures
    // surface as a toast with a click path to Settings; the empty state
    // text explains, the toast provides the button.
    const onCredError = (e: Event) => setCredNote(String((e as CustomEvent).detail ?? 'Model credential needed.'))
    window.addEventListener('ade-credential-error', onCredError)
    // Back and forward between conversations. Only the chat's own hashes
    // move it: opening a file (#open=), or another view, leaves the open
    // conversation alone. Taking every other hash as "no conversation"
    // closed the thread whenever a chat attachment or link was opened,
    // which cancelled the reply in progress and dropped the queued
    // messages behind it.
    const onHash = () => {
      const h = location.hash
      const m = h.match(/^#chat=([0-9a-f-]{8,})$/i)
      if (m) setActiveIdState(m[1])
      else if (h === '' || h === '#') setActiveIdState(null)
    }
    window.addEventListener('hashchange', onHash)
    return () => {
      window.removeEventListener('ade-credential-error', onCredError)
      window.removeEventListener('hashchange', onHash)
    }
  }, [])

  const toggleScope = (tag: string) => {
    setScope(s => {
      const next = new Set(s)
      if (next.has(tag)) next.delete(tag)
      else next.add(tag)
      setLabelScope([...next])
      return next
    })
  }

  const visibleVocab = scopeFilter
    ? vocab.filter(v => v.tag.toLowerCase().includes(scopeFilter.toLowerCase()))
    : vocab

  // The package's default link is a real anchor (/chat/<id>) meant for a
  // routed host; without interception it full-page navigates and loses the
  // SPA state, which read as "sessions do not load".
  const openNewChat = useCallback(() => {
    // Not with the words of a first message a chat has kept (chat/startDraft.ts).
    forgetSentStartDraft()
    setActiveId(null); setShowAttachments(false); setShowManage(false)
    // Land the cursor in the composer so typing starts immediately.
    const focus = (tries: number) => {
      const box = document.querySelector<HTMLTextAreaElement>('.chat-canvas textarea')
      if (box) box.focus()
      else if (tries > 0) setTimeout(() => focus(tries - 1), 100)
    }
    setTimeout(() => focus(5), 50)
  }, [setActiveId])
  const startNewChat = useCallback(() => {
    // A new chat asked for here is a plain one.
    dropLibraryStart()
    setNewChatEngine('')
    openNewChat()
  }, [openNewChat])
  // New pw code chat here, in the Library (pwcode/chatHere.ts).
  useEffect(() => {
    const on = (e: Event) => {
      const text = (e as CustomEvent<{ text: string }>).detail?.text
      openNewChat()
      // Once the new chat's own box is drawn in place of the open chat's.
      if (text) setTimeout(() => insertInBox(text), 50)
    }
    window.addEventListener(CHAT_HERE_EVENT, on)
    return () => window.removeEventListener(CHAT_HERE_EVENT, on)
  }, [openNewChat])
  const signInHere = useRef('')
  const LinkComponent = useCallback(function StudioChatLink({ target, className, title, onClick, children }: ChatLinkProps) {
    return (
      <a
        href="#"
        className={className}
        title={title}
        // A chat the pointer rests on is read ahead, so it opens from what
        // is known (chatRecord.ts).
        onPointerEnter={target.kind === 'conversation' ? () => prefetchChat(target.id) : undefined}
        onFocus={target.kind === 'conversation' ? () => prefetchChat(target.id) : undefined}
        onClick={e => {
          e.preventDefault()
          onClick?.(e)
          if (target.kind === 'conversation') { setActiveId(target.id); setShowAttachments(false); setShowManage(false) }
          else if (target.kind === 'newChat') startNewChat()
          else if (target.kind === 'attachments') { setShowAttachments(true); setShowManage(false) }
          else if (target.kind === 'external' && target.href === CHOOSE_MODEL) openModelPicker(canvasRef.current)
          else if (target.kind === 'external' && target.href === SIGN_PWCODE_IN) focusSignIn(canvasRef.current)
          else if (target.kind === 'external' && target.href.startsWith('#')) location.hash = target.href
          // The sign-in comes back to this place, so it takes this tab, once
          // text not saved in the Library is saved or discarded (asked).
          else if (target.kind === 'external' && target.href === signInHere.current && !embedded()) { const to = target.href; void leavePage().then(go => { if (go) location.assign(to) }) }
          else if (target.kind === 'external') window.open(target.href, '_blank', 'noopener')
        }}
      >{breakable(children)}</a>
    )
  }, [startNewChat])
  const cfg = useAppConfig()
  // A chat with a pw code session shows the session itself (pwcode/).
  const pw = useChatLink(activeId)
  const held = useModelHeld()
  // Signed in and only a model missing, with models to choose: the empty
  // state's button opens the picker in the box, not Accounts.
  const heldCount = useHeldModelCount()
  // piko's own count, where its picker has read it: an endpoint set in
  // piko itself is one to choose, whatever the Studio assistant lists.
  const pikoCount = usePikoListedCount()
  // piko answers the open chat: the Studio assistant's listing, and its
  // want of a model, are not this chat's.
  const engineNow = useEngine(activeId)
  const pikoAnswers = !!engineNow.info?.pwcode && answersNow(engineNow) === 'pwcode'
  const pwSignInFirst = useSignInFirst()
  const choose = held && (pikoCount >= 0 ? pikoCount !== 0 : heldCount !== 0)
  const keptSessions = useKeptSessions(activeId, pw)
  // The chat open now, read as a thread goes (session/carryComposer.ts).
  const openRef = useRef(activeId)
  openRef.current = activeId
  // The piko session whose view the open chat shows, whose box is its own.
  const shownSession = useRef<string | undefined>(undefined)
  shownSession.current = pw.shown ? pw.link?.session : undefined
  const openChat = useCallback(() => openRef.current, [])
  // A message sent to a chat the Studio no longer has is kept in a new chat
  // of the person's: that chat is opened, where they are still in the one
  // they sent to, and the list shows it; where it is open already (one
  // sent after another), it is read again, to show this one too.
  useEffect(() => {
    const on = (e: Event) => {
      const kept = (e as CustomEvent<KeptIn>).detail
      if (!kept || !/^[0-9a-f-]{8,}$/i.test(kept.to)) return
      // After the send's failure is settled in the chat left.
      setTimeout(() => {
        if (kept.from && kept.from === openRef.current) {
          // What was typed in its box meanwhile comes along (carryKept.ts),
          // and the focus too, where the box had it.
          carryTypedOnMove(kept, shownSession.current)
          if (boxHasFocus()) followBoxFocus(kept.to)
          setActiveId(kept.to)
        }
        else if (kept.to === openRef.current) window.dispatchEvent(new CustomEvent(KEPT_MORE_EVENT, { detail: { conversationId: kept.to } }))
        window.dispatchEvent(new Event('ade:chats-changed'))
        toast.info(kept.said)
      }, 0)
    }
    window.addEventListener(KEPT_IN_EVENT, on)
    return () => window.removeEventListener(KEPT_IN_EVENT, on)
  }, [setActiveId])
  // The libraries the chat searches are part of its scope, ticked in the
  // same menu as the labels: every library until the user narrows it. The
  // button names the choice when there is more than one library.
  const libraries = useMemo(() => cfg.libraries ?? [], [cfg.libraries])
  // Said above the attachments before one is added, where the viewer's go
  // into the shared library and its folder permissions close them.
  const attachClosed = closedSaid(libraries, 'attachments')
  const hasLibraries = libraries.length > 1
  const [chatScope, setChatScope] = useChatScope(cfg.libraries)
  // Where a message would read a library the assistant does not read now
  // (the shared library while it follows its folders' permissions), the
  // empty chat says so in place of its starters, which would be refused.
  // Where the chat goes on without it, it says that: with no library, for
  // someone whose only library it is, and left out of all libraries.
  const startLibrary = useSyncExternalStore(onStart, () => startOf(null).library?.id)
  const closed = assistantClosed(libraries, chatScope, startLibrary)
  const none = closed ? null : noLibrary(libraries)
  const leftOut = closed ? null : sharedLeftOut(libraries, chatScope)
  const libLabel = none ? NO_LIBRARY : scopeLabel(libraries, chatScope, cfg.signIn)
  const emptyLine = closed ?? none ?? leftOut

  const canvasRef = useRef<HTMLDivElement>(null)
  // The Persona and Scope buttons float over the top right of the thread,
  // where the package puts the end of its find bar (the count, the steps
  // and Close). The bar stops short of them, or, where that leaves it too
  // narrow, sits below them (styles.css, .chat-canvas main search). On a
  // phone the package's own header row already puts the bar below them.
  useEffect(() => {
    const canvas = canvasRef.current
    const controls = canvas?.querySelector<HTMLElement>(':scope > .chat-controls')
    if (!canvas || !controls || typeof ResizeObserver === 'undefined') return
    const phone = matchMedia(PHONE_QUERY)
    // Where the thread is too narrow for the buttons' labels (a narrow
    // window, or the Status panel open), the labels drop to icons, the
    // engine's last, so the row never runs over the conversations list.
    const measure = () => {
      const main = canvas.querySelector('main')?.getBoundingClientRect()
      fitControls(controls, main && !phone.matches ? main.width - 24 : null)
      const c = controls.getBoundingClientRect()
      const beside = main && c.width > 0 && !phone.matches && main.width - c.width - 40 >= 280
      const below = main && c.width > 0 && !phone.matches && !beside
      canvas.style.setProperty('--chat-find-pad', beside ? `${Math.ceil(c.width) + 24}px` : '0px')
      canvas.style.setProperty('--chat-find-top', below ? `${Math.ceil(c.bottom - main.top) + 6}px` : '0px')
    }
    measure()
    const ro = new ResizeObserver(measure)
    ro.observe(controls)
    ro.observe(canvas)
    // A label that changes while hidden (a persona chosen, the engine's
    // model) does not resize the row, so the fit is checked again then.
    const mo = typeof MutationObserver === 'undefined' ? null : new MutationObserver(measure)
    mo?.observe(controls, { subtree: true, childList: true, characterData: true })
    return () => { ro.disconnect(); mo?.disconnect() }
  }, [cfg.loaded, chatEpoch])

  // A notice over the top of the thread (pw code's model, the Studio
  // assistant answering, a missing key) sits over the thread, not the
  // conversations list, and pushes the start of the conversation below it
  // rather than covering it: the band at the top of the thread
  // (styles.css) grows to the notice's foot.
  useEffect(() => {
    const canvas = canvasRef.current
    if (!canvas || typeof ResizeObserver === 'undefined' || typeof MutationObserver === 'undefined') return
    return watchNotices(canvas)
  }, [cfg.loaded, chatEpoch])

  // The empty state freezes its greeting and starter prompts at mount, so
  // wait for the deployment config before mounting the chat tree.
  if (!cfg.loaded) return <div className="chat-wrap"><div className="chat-canvas card" /></div>

  setViewerUsername(cfg.user?.username ?? '')
  const signInFirst = !!cfg.signInFirst && noCredential !== false
  // A kept ACTIVATE sign-in that stopped working: what needs it asks to sign in again.
  const stopped = !!cfg.signInStopped && !held
  // A visitor, or one whose sign-in ended while the page was open.
  const signedOut = !!cfg.signedOut || signInAsked
  const place = signedOut ? signInPlace(cfg) : ''
  signInHere.current = place
  // What a visitor wrote stays in the box, and through the sign-in: sending
  // it goes to the button instead.
  const keepUnsent = (e: React.SyntheticEvent) => {
    // Nor is it sent while pw code where it would go is not signed in.
    if (!signedOut && holdForSignIn(canvasRef.current, e.target)) { e.preventDefault(); e.stopPropagation(); return }
    if (!signedOut || activeId) return
    e.preventDefault()
    e.stopPropagation()
    canvasRef.current?.querySelector<HTMLElement>('[data-testid="sign-in-to-chat"] a')?.focus()
  }

  const changeChatFilter = (next: 'all' | 'mine') => {
    setChatListFilter(next)
    setChatFilterState(next)
    // A list refresh, not a remount: bumping the provider epoch here tore
    // down the open thread and aborted any stream just to refilter the
    // rail. FilterReloader inside the provider re-lists instead.
    window.dispatchEvent(new Event('ade:chat-filter-changed'))
  }

  return (
    <ChatProvider
      key={chatEpoch}
      adapter={adapter}
      drawerOpen={railOpen}
      onDrawerOpenChange={setRailOpen}
      currentUser={cfg.user}
      navigation={{
        toConversation: id => { setActiveId(id); setShowAttachments(false); setShowManage(false) },
        toNewChat: startNewChat,
      }}
      activeConversationId={activeId}
      config={{
        suggestedPrompts: closed || none ? [] : cfg.suggestedPrompts,
        LinkComponent,
        // The model picker's Manage link and the no-model empty state's button.
        extraLinks: { manageProviders: '#view=settings:access', addProvider: signedOut ? place || undefined : held && pwSignInFirst ? SIGN_PWCODE_IN : choose ? CHOOSE_MODEL : accountsHref(held ? undefined : signInFirst || stopped ? 'activate' : 'endpoint') },
        // Same-origin /?embed= image sources render as live viewers (DAGs,
        // 3D models) instead of broken images; the server emits them in
        // chat replies. Formerly a dist patch, now the supported hook.
        markdownComponents: CHAT_MARKDOWN,
        // A call that changes something on the platform waits for the
        // user's answer; the Studio draws the package's approval block with
        // the alternative the server allows beside it.
        // The tools that run GUFI show the commands they ran in their row,
        // and fold with the other finished calls.
        // A pw code session's running Bash step offers moving it to the
        // background (Ctrl+B); the hint draws nothing in other chats.
        slots: { composerUsage: <><ComposerEngineSlot conversationId={activeId} hasSession={!!pw.link?.session} /><ComposerVoice conversationId={activeId} /></>, partRenderers: { approval: ToolApproval }, toolRenderers: GUFI_TOOL_RENDERERS, toolFooters: PWCODE_TOOL_FOOTERS, toolPresentation: gufiToolPresentation },
        strings: {
          effort: EFFORT_WORDS,
          thinking: {
            thoughtFor: (duration: string) => `Worked for ${duration}`,
          },
          permissions: PIKO_PERMISSION_WORDS,
          agentTranscript: {
            // A pw code chat answers a plan under the transcript
            // (pwcode/session/PlanAnswer.tsx); the Studio has no terminal.
            planPending: 'Plan waiting for your answer, below',
            approvalPending: 'Waiting for an answer',
            denyWithFeedback: 'No, and tell the assistant why',
            feedbackPlaceholder: 'Tell the assistant what to do instead…',
          },
          emptyState: {
            ...(emptyLine ? { modernSubtitle: emptyLine } : {}),
            noProvidersTitle: signedOut ? 'Sign in to chat' : stopped ? SIGN_IN_STOPPED : signInFirst && !held ? 'Sign in with ACTIVATE first' : held && pwSignInFirst ? 'Sign piko in first' : held ? HELD_TITLE : 'A model is needed',
            noProvidersBody: signedOut ? (place ? 'Each chat belongs to the person who started it.' : SIGN_IN_ELSEWHERE) : held && pwSignInFirst ? 'The one step it needs is over the message box.' : held ? (choose ? HELD_SAY : HELD_NONE_SAY) : noModelsBody(cfg, noCredential !== false),
            addProvider: signedOut ? 'Sign in' : held && pwSignInFirst ? 'Sign piko in' : choose ? 'Choose a model' : stopped ? SIGN_IN_AGAIN : 'Open Accounts',
          },
          sidebar: {
            manageProviders: 'Model access',
            sharedWithYou: 'Not your chat',
          },
          thread: {
            viewOnly: 'You can read this chat but not add to it',
          },
          input: {
            ...(signedOut ? { placeholder: 'Sign in to chat' } : {}),
            placeholderNoProviders: signedOut ? 'Sign in to chat' : stopped ? 'Sign in again to start chatting' : held && pwSignInFirst ? 'Sign piko in to start chatting' : held ? 'Choose a model to start chatting' : signInFirst ? 'Sign in with ACTIVATE to start chatting' : 'Add a model under Settings, Accounts to start chatting',
          },
        },
      }}
    >
      <div className="chat-wrap">
        <div ref={canvasRef} className={`chat-canvas card${railOpen ? ' rail-open' : ''}`}
          onKeyDownCapture={e => { if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing && e.target instanceof HTMLTextAreaElement) keepUnsent(e) }}
          onClickCapture={e => { if ((e.target as Element).closest?.('button')?.getAttribute('aria-label')?.startsWith('Send message')) keepUnsent(e) }}>
          {signedOut && !showAttachments && !showManage && <SignInToChat place={place} saidBelow={!activeId} />}
          {credNote && !signedOut && !(pikoAnswers && credNote === errorNote.current) && (
            <CredBanner note={credNote} onDismiss={dismissNote} row={signInFirst || stopped ? 'activate' : undefined} stopped={stopped}
              saidBelow={!!noCredential && !held && !activeId && !showAttachments && !showManage} />
          )}
          {!showAttachments && !showManage && !pw.shown && <PWCodeApprovals conversationId={activeId} />}
          {!showAttachments && !showManage && !pw.shown && <ModelNotOffered conversationId={activeId} />}
          {/* The empty chat says it in its line; a chat says it over the thread. */}
          {activeId && leftOut && !showAttachments && !showManage && (
            <div className="cred-banner shared-left-out"><Callout variant="bar" tone="muted" icon={<InfoIcon />}>{LEFT_OUT}</Callout></div>
          )}
          {!showAttachments && !showManage && <PWCodeNotice conversationId={activeId} />}
          {!showAttachments && !showManage && <PWCodeModelNotice conversationId={activeId} />}
          {!showAttachments && !showManage && <PWCodeGoneNotice conversationId={activeId} said={pw.gone} moved={pw.moved} />}
          {!showAttachments && !showManage && <PWCodeSignInNotice conversationId={activeId} />}
          {activeId && !signedOut && pw.shown && <OwnChat conversationId={activeId}><SignInAtOpen key={`${activeId}/${pw.machine}`} conversationId={activeId} machine={pw.machine} /></OwnChat>}
          {!showAttachments && !showManage && !pw.shown && <PWCodeUnsentDetail conversationId={activeId} />}
          {!showAttachments && !showManage && !pw.shown && <OwnChat conversationId={activeId}><PWCodePlatformNotice conversationId={activeId} /><PikoMissingNotice conversationId={activeId} /><EndpointStopNotice conversationId={activeId} /></OwnChat>}
          {!showAttachments && !showManage && <NewChatTargetSlot conversationId={activeId} hasSession={!!pw.link?.session} persona={persona} canvas={canvasRef} />}
          <FilterReloader />
          <ModelsReloader />
          <KeptReloader />
          <TransferNoteWatcher />
          <EngineNoteReader />
          {!pw.shown && <PWCodeWatcher />}
          <LeaveOtherChat conversationId={activeId} sessionShown={pw.shown} />
          <PwCodeOwnModel conversationId={activeId} fresh={pw.known && !pw.link?.session} />
          <RetryWithModel />
          <VoiceChatAnswerer activeId={activeId} enabled={!pw.shown} />
          <ModelShare key={activeId ?? ''} conversationId={activeId} onScreen={active} known={pw.known} sessionShown={pw.shown} />
          <StudioChatLayout
            sidebarMode={chatListPlacement(phone, touch)}
            sidebarTop={({ collapsed }) => (
              <>
                <ManageChatsRailItem
                  active={showManage}
                  collapsed={collapsed}
                  // Like the package's own rows, a pick closes the phone drawer.
                  onSelect={() => { setShowManage(true); setShowAttachments(false); setRailOpen(false) }}
                />
                {/* Above the list it filters, so nothing covers the
                    sidebar's collapse button at its foot; gone on the rail. */}
                {multiUser && sharedHistory && !showAttachments && !collapsed && (
                  <div className="chat-filter" title="Show every conversation on this deployment, or only yours">
                    <SegmentedControl
                      label="Conversations shown"
                      value={chatFilter}
                      onValueChange={changeChatFilter}
                      options={[{ value: 'mine', label: 'My chats' }, { value: 'all', label: 'All chats' }]}
                    />
                  </div>
                )}
              </>
            )}
          >
            {showManage ? (
              <ChatsManager
                activeId={activeId}
                onOpen={id => { setActiveId(id); setShowManage(false) }}
                onActiveDeleted={() => setActiveId(null)}
                onClose={() => setShowManage(false)}
              />
            ) : showAttachments ? (attachClosed
              // Below the chat's Persona and Scope, which float over the
              // top of the canvas, and in line with the panel's title.
              ? <div className="attachments-closed-page"><Callout tone="info" className="attachments-closed">{attachClosed}</Callout><div className="attachments-closed-rest"><AttachmentManager /></div></div>
              : <AttachmentManager />) : activeId ? (<>
              {/* The pw code chats opened last stay drawn, hidden, so going
                  back to one shows it as it was, and its feed picks up
                  after its last event; hidden, nothing of one runs. */}
              {keptSessions.map(k => (
                <Activity key={`${k.conversationId}/${k.machine}/${k.sessionId}`} mode={k.conversationId === activeId ? 'visible' : 'hidden'}>
                  <PWCodeSession conversationId={k.conversationId} machine={k.machine} sessionId={k.sessionId} username={cfg.user?.username ?? ''}
                    notes={<PWCodeToolsNote conversationId={k.conversationId} link={k.link} />} />
                </Activity>
              ))}
              {!(pw.shown && pw.link?.session) && <>
                {/* First, so that as the thread goes its box is still drawn. */}
                <CarryOnLeave key={activeId} conversationId={activeId} open={openChat} />
                <StudioCited conversationId={activeId} scope={chatScope}><ChatThread conversationId={activeId} find={active} /></StudioCited>
              </>}
            </>) : (
              // Read live, so a theme toggle swaps a light and a dark icon.
              <EmptyChatBrand cfg={cfg} dark={effectiveTheme === 'dark'}>
                {/* It picks its starters as it mounts: drawn again as the line comes or goes. */}
                <ChatEmptyState key={closed ? 'closed' : none ? 'none' : leftOut ? 'left-out' : 'open'} />
                <CarryOnLeave conversationId={null} open={openChat} />
              </EmptyChatBrand>
            )}
          </StudioChatLayout>
          {activeId && !showAttachments && !showManage && <ConversationScrubber />}
          <SteerBridge />
          {/* A pw code session's composer has its own command menu, which
              this one would answer Enter for. */}
          {!showAttachments && !showManage && !pw.shown && <SlashPalette canvas={canvasRef} conversationId={activeId} persona={persona} machine={pw.machine} session={pw.link?.session} />}
          {!showAttachments && !showManage && <MentionPalette canvas={canvasRef} />}
          <MentionLinks canvas={canvasRef} libraries={libraries} />
          {!showAttachments && !showManage && <NextUp canvas={canvasRef} />}
          {!showManage && !showAttachments && <VoiceBar canvas={canvasRef} />}
          <div className="chat-controls" hidden={showManage}>
            <Popover
              open={personaOpen}
              onOpenChange={setPersonaOpen}
              title="Persona for this conversation"
              align="end"
              // A long list opens on its filter, which takes focus itself;
              // otherwise focus moves to the panel, which scrolls nothing.
              initialFocus={personaList.length > 8 ? 'none' : 'popup'}
              className="scope-menu persona-menu"
              trigger={
                <button
                  className={`scope-btn ${persona ? 'active' : ''}`}
                  title="The standing persona for this conversation, from the shared library"
                >
                  {persona
                    ? <PersonaIcon icon={personaList.find(p => p.name === persona)?.icon} name={persona} size={16} />
                    : <svg viewBox="0 0 16 16" width="13" height="13" fill="none" stroke="currentColor" strokeWidth="1.4"><circle cx="8" cy="5.5" r="2.8"/><path d="M2.6 14c.6-3 2.8-4.5 5.4-4.5s4.8 1.5 5.4 4.5"/></svg>}
                  <span className="persona-label">{persona ? personaList.find(p => p.name === persona)?.name ?? persona : 'Persona'}</span>
                </button>
              }
            >
              <button className={`persona-row ${!persona ? 'on' : ''}`} onClick={() => { setPersonaState(null); setPersonaOpen(false) }}>
                <span className="persona-name">Default</span>
                <span className="muted">how this workspace normally answers</span>
              </button>
              {personaList.length > 8 && (
                <SearchInput
                  size="sm"
                  label={`Filter ${personaList.length} personas`}
                  value={personaFilter}
                  onValueChange={setPersonaFilter}
                  autoFocus
                />
              )}
              {personaList.length === 0 && (
                <EmptyState variant="bare" title="No personas yet. Add one in the Agents tab and it appears here." />
              )}
              {personaList
                .filter(p => {
                  const q = personaFilter.trim().toLowerCase()
                  return !q || p.name.toLowerCase().includes(q) || (p.description ?? '').toLowerCase().includes(q)
                })
                .map(p => (
                <button key={p.name} className={`persona-row ${persona === p.name ? 'on' : ''}`}
                  onClick={() => { setPersonaState(p.name); setPersonaOpen(false) }}>
                  <span className="persona-name"><PersonaIcon icon={p.icon} name={p.name} size={18} />{p.name}{p.shared && <span className="persona-shared">shared</span>}</span>
                  {p.description && <span className="muted">{p.description}</span>}
                </button>
              ))}
            </Popover>
            {(hasLibraries || vocab.length > 0 || none) && (
            <Popover
              aria-label="Chat scope"
              align="end"
              initialFocus="popup"
              className="scope-menu chat-scope-menu"
              trigger={
                <button
                  className={`scope-btn ${scope.size || (hasLibraries && chatScope !== 'all') ? 'active' : ''}`}
                  title="What the assistant searches in this chat: which libraries, and which labels"
                >
                  <svg viewBox="0 0 16 16" width="13" height="13" fill="none" stroke="currentColor" strokeWidth="1.4"><path d="M1.5 3h13l-5 5.5V13l-3 1.5V8.5z"/></svg>
                  <span className="persona-label">Scope{(hasLibraries || none) && <span className="scope-sub">{libLabel}</span>}</span>
                  {scope.size > 0 && <span className="scope-count">{scope.size}</span>}
                </button>
              }
            >
              {none && (
                <>
                  <div className="scope-menu-head">Libraries</div>
                  <p className="scope-none">{NO_LIBRARY_SAID}</p>
                </>
              )}
              {hasLibraries && (
                <>
                  <div className="scope-menu-head">Libraries</div>
                  <LibraryTicks className="scope-libs" libraries={libraries} value={chatScope} onChange={setChatScope} />
                </>
              )}
              {vocab.length > 0 && (
                <>
                  <div className="scope-menu-head">Labels</div>
                  {vocab.length > 8 && (
                    <SearchInput size="sm" label="Filter labels" value={scopeFilter} onValueChange={setScopeFilter} />
                  )}
                  <div className="scope-list">
                    {visibleVocab.map(v => (
                      <label key={v.tag} className="scope-item">
                        <Checkbox
                          checked={scope.has(v.tag)}
                          onCheckedChange={() => toggleScope(v.tag)}
                        />
                        <span className="scope-tag">{v.tag}</span>
                        <span className="scope-n">{v.count}</span>
                      </label>
                    ))}
                    {visibleVocab.length === 0 && <EmptyState variant="bare" title="No labels match." />}
                  </div>
                </>
              )}
              <div className="scope-menu-foot">
                {vocab.length > 0
                  ? <Button
                      variant="ghost"
                      size="sm"
                      disabled={!scope.size}
                      onClick={() => { setScope(new Set()); setLabelScope([]) }}
                    >Clear labels</Button>
                  : <span />}
                <PopoverClose render={<Button variant="secondary" size="sm" />}>Done</PopoverClose>
              </div>
            </Popover>
            )}
            {!showAttachments && <OwnChat conversationId={activeId}><PWCodeEngine conversationId={activeId} /></OwnChat>}
            <EngineMarks />
            {activeId && !showAttachments && <OwnChat conversationId={activeId}><SaveChatButton conversationId={activeId} /></OwnChat>}
            <PanelToggle className="chat-panel-toggle" />
          </div>
          {/* Managing chats hides the controls above; the panel toggle stays. */}
          {showManage && <div className="chat-controls"><PanelToggle className="chat-panel-toggle" /></div>}
        </div>
        <SideViewHost />
        <ChatImageViewer />
      </div>
    </ChatProvider>
  )
}

/**
 * Voice mode's way into a chat the Studio's assistant answers: the
 * person's words go out as a typed message would, through the chat's own
 * send, and the reply is read from the conversation (voice/answer.ts). A
 * pw code session shown for the chat has its own (PWCodeSession).
 */
function VoiceChatAnswerer({ activeId, enabled }: { activeId: string | null; enabled: boolean }) {
  const { currentConversation, isStreaming, sendMessage, stopStreaming } = useChat()
  const mine = useRef<Answerer | null>(null)
  useEffect(() => {
    if (!enabled) { releaseAnswerer('studio', mine.current); mine.current = null; return }
    const id = activeId ?? currentConversation?.id ?? null
    const own = !!currentConversation && currentConversation.id === id
    mine.current = {
      conversationId: id,
      busy: isStreaming,
      messages: own ? currentConversation.messages ?? [] : [],
      send: text => { void sendMessage(text) },
      stop: stopStreaming,
    }
    setAnswerer('studio', mine.current)
  })
  useEffect(() => () => releaseAnswerer('studio', mine.current), [])
  return null
}

/** What changes the open chat, for the one who may: another person's is
 *  read, where chats are shared, and nothing else. */
export function OwnChat({ conversationId, children }: { conversationId: string | null; children: React.ReactNode }) {
  const { currentConversation, conversations } = useChat()
  const c = currentConversation?.id === conversationId ? currentConversation : conversations.find(x => x.id === conversationId)
  return c?.isOwner === false ? null : <>{children}</>
}

/** The library files the replies of a chat the Studio answers name, as links: in
 *  the libraries it searches first. */
function StudioCited({ conversationId, scope, children }: { conversationId: string; scope: Scope; children: React.ReactNode }) {
  const { currentConversation, isStreaming } = useChat()
  const open = currentConversation?.id === conversationId
  return (
    <CitedPaths key={conversationId} where={open ? { libraries: scope === 'all' ? [] : scope } : null} busy={isStreaming} messages={open ? currentConversation?.messages : undefined}>
      {/* Until this chat is read, the thread holds the one open before it,
          which is not drawn here (styles.css). */}
      <div className="chat-own" data-opening={currentConversation && !open ? '' : undefined}>{children}</div>
    </CitedPaths>
  )
}

/** The voice button, but in a pw code chat on the Studio's piko for
 *  endpoints, or about to start there (endpointDaemonFor): speech goes to a
 *  voice service of its own, and such a chat sends its text nowhere else.
 *  A chat in the account's piko keeps it, on an endpoint or not. */
function ComposerVoice({ conversationId }: { conversationId: string | null }) {
  const pwcode = useAnsweredByPWCode()
  const { model } = useNewChatModel(conversationId)
  const session = useSession(conversationId)
  const next = useEndpointDaemonFor(model)
  return pwcode && (session.session ? !!session.endpoint : next) ? null : <VoiceButton />
}
