import { useCallback, useEffect, useRef, useState, type ReactNode } from 'react'
import { Button, buttonClasses, IconButton, toast } from '@parallelworks/ui'
import { CheckIcon, ChevronDownIcon, ChevronRightIcon, CloseIcon } from '@parallelworks/ui/icons'
import { setLibrary, type PublicLibrary } from '../api'
import { accountsHref } from '../accounts'
import { reloadAppConfig, useAppConfig } from '../config'
import { setNewChatEngine } from '../chatEngine'
import { chatHere, CHAT_HERE_EVENT } from '../pwcode/chatHere'
import { offered, usePikoOffer } from '../pwcode/pikoOffer'
import { PikoNextStep, pikoOfferText } from './PikoSetup'
import {
  fetchChecklist, libraryForChat, libraryForFiles, progress, requestLibraryAction, setShownFor, shownFor, SHOWN_EVENT,
  type Checklist, type ChecklistStep, type Shown, type StepId,
} from '../gettingStarted'

/** How often the steps are read again while the card shows. */
const EVERY_MS = 20_000

/** How often, at most, the library list is read again for a library
 *  recorded but not yet listed. */
const LIBS_EVERY_MS = 15_000

/** The help page the card links to. */
export const GETTING_STARTED_HELP = '#view=help:getting-started'

const TITLES: Record<StepId, string> = {
  signin: 'Sign in with ACTIVATE',
  data: 'Move your data',
  index: 'Add a library',
  pwcode: 'Use piko',
}

/** Whose checklist this browser shows: the person signed in to this
 *  Studio; "visitor" for someone not signed in yet, whose first step is
 *  to sign in; "single" on a Studio of one. */
export function checklistUser(cfg: { signIn?: boolean; signedOut?: boolean; user?: { id: string } }): string {
  if (!cfg.signIn) return 'single'
  const id = cfg.user?.id ?? ''
  return !cfg.signedOut && id && id !== 'user' ? id : 'visitor'
}

/**
 * The getting-started checklist, at the foot of the page: four steps in
 * order, each with one button to where it is done. The server finds each
 * step done; nothing here ticks one. It folds to one line, closes until
 * Help brings it back, and goes once every step that counts is done. It is
 * a part of the page, never over it, so it covers no message box or form.
 */
export function GettingStarted() {
  const cfg = useAppConfig()
  const user = checklistUser(cfg)
  // piko where it cannot answer yet: its step says the one next step.
  const piko = usePikoOffer()
  const [list, setList] = useState<Checklist | null>(null)
  const [shown, setShown] = useState<Shown>(() => shownFor(user))
  const framed = typeof window !== 'undefined' && (window.parent !== window || new URLSearchParams(location.search).has('embed'))

  useEffect(() => { setShown(shownFor(user)) }, [user])
  useEffect(() => {
    const on = (e: Event) => {
      const d = (e as CustomEvent<{ user: string; shown: Shown }>).detail
      if (d?.user === user) setShown(d.shown)
    }
    window.addEventListener(SHOWN_EVENT, on)
    return () => window.removeEventListener(SHOWN_EVENT, on)
  }, [user])

  // A step done changes what the page knows of the person's libraries (My
  // library added, a file in it), which the buttons choose from: the
  // configuration is read again then, once.
  const doneBefore = useRef<string | null>(null)
  const load = useCallback(() => {
    fetchChecklist().then(c => {
      setList(c)
      const done = c ? c.steps.filter(s => s.state === 'done').map(s => s.id).join() : ''
      if (doneBefore.current !== null && done !== doneBefore.current) reloadAppConfig()
      doneBefore.current = done
    }, () => {})
  }, [])
  // Read when it shows, on returning to the page or moving in it, after a
  // sign-in, and every little while, so a step done anywhere ticks itself.
  const active = !framed && shown !== 'closed'
  useEffect(() => {
    if (!active) return
    load()
    const every = window.setInterval(() => { if (document.visibilityState === 'visible') load() }, EVERY_MS)
    const on = () => load()
    window.addEventListener('hashchange', on)
    window.addEventListener('focus', on)
    window.addEventListener('ade:config-changed', on)
    window.addEventListener('ade:model-access-changed', on)
    return () => {
      window.clearInterval(every)
      window.removeEventListener('hashchange', on)
      window.removeEventListener('focus', on)
      window.removeEventListener('ade:config-changed', on)
      window.removeEventListener('ade:model-access-changed', on)
    }
  }, [active, load])

  // A library is recorded before it is built and listed: until the page's
  // list has one of the person's, the list is read again, at most every
  // 15 seconds (a reading of the list reads the steps again too).
  const libsNow = cfg.libraries
  const lastLibsRead = useRef(0)
  useEffect(() => {
    if (!list || list.finished || list.single) return
    const indexed = list.steps.some(s => s.id === 'index' && s.state === 'done')
    const theirs = (libsNow ?? []).some(l => l.space || l.mine || l.fromBucket || l.sharedFrom)
    if (indexed && !theirs && Date.now() - lastLibsRead.current > LIBS_EVERY_MS) {
      lastLibsRead.current = Date.now()
      reloadAppConfig()
    }
  }, [list, libsNow])

  if (!active || !list || list.finished) return null
  const { done, of } = progress(list)
  const libs = cfg.libraries ?? []
  const fold = () => { setShownFor(user, shown === 'folded' ? 'open' : 'folded') }
  const close = () => {
    setShownFor(user, 'closed')
    toast.success('Closed. Help, Getting started shows it again.')
  }

  const filesLib = libraryForFiles(libs)
  const chatLib = libraryForChat(libs, list.single)
  const signedOutHere = cfg.signIn && !!cfg.signedOut

  // A library added a moment ago may not be in the page's list yet: a
  // button reads the list fresh before it chooses.
  const fresh = async (): Promise<PublicLibrary[]> => {
    try {
      const r = await fetch('/api/config', { cache: 'no-store' })
      const d = r.ok ? await r.json() as { libraries?: PublicLibrary[] } : null
      return Array.isArray(d?.libraries) ? d.libraries : libs
    } catch { return libs }
  }
  const goLibrary = async (action: 'add-files' | 'add-library') => {
    const lib = action === 'add-files' ? libraryForFiles(await fresh())?.id : null
    if (lib) setLibrary(lib)
    location.hash = '#view=library'
    // Once the Library is the page in view.
    window.setTimeout(() => requestLibraryAction(action), 60)
  }
  const pwChat = async () => {
    const now = await fresh()
    const at = libraryForChat(now, list.single)
    if (at) { await chatHere({ library: at.id, path: '' }, now); return }
    setNewChatEngine('pwcode')
    location.hash = '#view=chat'
    window.dispatchEvent(new CustomEvent(CHAT_HERE_EVENT, { detail: { text: '' } }))
  }

  const text = (s: ChecklistStep): ReactNode => {
    switch (s.id) {
      case 'signin':
        return list.single
          ? "Optional here. It adds ACTIVATE's models, clusters and buckets."
          : 'The Studio then reaches your clusters, buckets and piko as you.'
      case 'data':
        return <>Add files to {filesLib ? <strong>{filesLib.label}</strong> : 'a library'}, or bring them from a cluster with{' '}
          <a href="#view=transfers:new">Transfers</a>.</>
      case 'index':
        return list.single
          ? 'Index another folder, on this computer or a cluster, or an ACTIVATE bucket, so it is searched with the rest.'
          : 'Index a folder on a cluster or host, or an ACTIVATE bucket, so it is searched with the rest.'
      case 'pwcode':
        if (offered(piko)) return pikoOfferText(piko)
        return chatLib ? <>Start a chat that piko answers, in <strong>{chatLib.label}</strong>.</> : 'Start a chat that piko answers.'
    }
  }
  const action = (s: ChecklistStep): ReactNode => {
    if (s.state !== 'todo') return null
    const waits = !!s.why
    switch (s.id) {
      case 'signin':
        return signedOutHere && cfg.signInUrl
          ? <a className={buttonClasses({ variant: 'secondary', size: 'sm' })} href={cfg.signInUrl}>Sign in</a>
          : <Button size="sm" variant="secondary" onClick={() => { location.hash = accountsHref('activate') }}>Sign in</Button>
      case 'data':
        return <Button size="sm" variant="secondary" disabled={waits || !filesLib} onClick={() => void goLibrary('add-files')}>Upload files</Button>
      case 'index':
        return <Button size="sm" variant="secondary" disabled={waits} onClick={() => void goLibrary('add-library')}>Add a library</Button>
      case 'pwcode':
        if (offered(piko)) return <PikoNextStep offer={piko} />
        return <Button size="sm" variant="secondary" disabled={waits} onClick={() => void pwChat()}>New piko chat</Button>
    }
  }

  return (
    <section className={`getting-started${shown === 'folded' ? ' folded' : ''}`} aria-label="Getting started">
      <div className="getting-started-head">
        <button type="button" className="getting-started-toggle" aria-expanded={shown !== 'folded'} onClick={fold}>
          {shown === 'folded' ? <ChevronRightIcon aria-hidden="true" /> : <ChevronDownIcon aria-hidden="true" />}
          <strong>Getting started</strong>
          <span className="muted">{done} of {of} done</span>
        </button>
        <a className="getting-started-help" href={GETTING_STARTED_HELP}>Help</a>
        <IconButton size="sm" icon={<CloseIcon />} label="Close the checklist" onClick={close} />
      </div>
      {shown !== 'folded' && (
        <ol className="getting-started-steps">
          {list.steps.map((s, i) => (
            <li key={s.id} className={`getting-started-step ${s.state}`} data-step={s.id}>
              <span className="getting-started-mark" aria-hidden="true">{s.state === 'done' ? <CheckIcon /> : s.state === 'unavailable' ? '–' : i + 1}</span>
              <div className="getting-started-body">
                <div className="getting-started-title">
                  {TITLES[s.id]}
                  <span className="sr-only">: {s.state === 'done' ? 'done' : s.state === 'unavailable' ? 'not available' : 'to do'}</span>
                </div>
                {s.state === 'unavailable'
                  ? <div className="muted">Not available: {s.why}</div>
                  : s.state === 'todo' && (
                    <div className="muted">{text(s)}{s.why && <> <em>{s.why}</em></>}</div>
                  )}
              </div>
              <div className="getting-started-action">{action(s)}</div>
            </li>
          ))}
        </ol>
      )}
    </section>
  )
}
