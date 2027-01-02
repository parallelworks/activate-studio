import { ReactElement, useEffect, useMemo, useRef, useState, type ComponentProps } from 'react'
import { Button, Disclosure } from '@parallelworks/ui'
import { Streamdown, defaultComponents } from 'streamdown'
import { markdownRehypePlugins } from '../ownOriginImages'
import { api, IndexStatus, onAbout, onWhatsNew } from '../api'
import { aiOn, useAppConfig } from '../config'
import { transfersPresent } from '../transferApi'
import { WhatsNew } from '../components/WhatsNew'
import { About } from '../components/About'
import { SectionStrip } from '../components/SectionStrip'
import { checklistUser } from '../components/GettingStarted'
import { fetchChecklist, setShownFor, type Checklist } from '../gettingStarted'

const SECTION_ICONS: Record<string, ReactElement> = {
  chat: <svg viewBox="0 0 16 16" width="18" height="18" fill="none" stroke="currentColor" strokeWidth="1.4"><path d="M14 10.5a1.5 1.5 0 0 1-1.5 1.5H5l-3 3V3.5A1.5 1.5 0 0 1 3.5 2h9A1.5 1.5 0 0 1 14 3.5v7z"/></svg>,
  library: <svg viewBox="0 0 16 16" width="18" height="18" fill="none" stroke="currentColor" strokeWidth="1.4"><path d="M1.5 3.5A1 1 0 0 1 2.5 2.5h3l1.5 2h6a1 1 0 0 1 1 1v7a1 1 0 0 1-1 1h-11a1 1 0 0 1-1-1v-9z"/></svg>,
  transfers: <svg viewBox="0 0 16 16" width="18" height="18" fill="none" stroke="currentColor" strokeWidth="1.4"><path d="M2 5h10.5M10 2.5 12.5 5 10 7.5"/><path d="M14 11H3.5M6 8.5 3.5 11 6 13.5"/></svg>,
  search: <svg viewBox="0 0 16 16" width="18" height="18" fill="none" stroke="currentColor" strokeWidth="1.4"><circle cx="7" cy="7" r="4.5"/><path d="m10.5 10.5 3.5 3.5"/></svg>,
  query: <svg viewBox="0 0 16 16" width="18" height="18" fill="none" stroke="currentColor" strokeWidth="1.4"><ellipse cx="8" cy="3.5" rx="5.5" ry="2"/><path d="M2.5 3.5v9c0 1.1 2.5 2 5.5 2s5.5-.9 5.5-2v-9"/><path d="M2.5 8c0 1.1 2.5 2 5.5 2s5.5-.9 5.5-2"/></svg>,
  adding: <svg viewBox="0 0 16 16" width="18" height="18" fill="none" stroke="currentColor" strokeWidth="1.4"><path d="M8 10V2.5"/><path d="m5 5.5 3-3 3 3"/><path d="M2.5 10.5v2a1 1 0 0 0 1 1h9a1 1 0 0 0 1-1v-2"/></svg>,
  index: <svg viewBox="0 0 16 16" width="18" height="18" fill="none" stroke="currentColor" strokeWidth="1.4"><rect x="2" y="2" width="5" height="5" rx="1"/><rect x="9" y="2" width="5" height="5" rx="1"/><rect x="2" y="9" width="5" height="5" rx="1"/><rect x="9" y="9" width="5" height="5" rx="1"/></svg>,
  label: <svg viewBox="0 0 16 16" width="18" height="18" fill="none" stroke="currentColor" strokeWidth="1.4"><path d="M2 2h5.2L14 8.8a1 1 0 0 1 0 1.4L10.2 14a1 1 0 0 1-1.4 0L2 7.2V2z"/><circle cx="5.2" cy="5.2" r="1" fill="currentColor" stroke="none"/></svg>,
  history: <svg viewBox="0 0 16 16" width="18" height="18" fill="none" stroke="currentColor" strokeWidth="1.4"><circle cx="8" cy="8" r="6.5"/><path d="M8 4.4V8l2.6 1.6"/></svg>,
  stats: <svg viewBox="0 0 16 16" width="18" height="18" fill="none" stroke="currentColor" strokeWidth="1.4"><path d="M2 13.5h12"/><path d="M3.5 13.5V8"/><path d="M7 13.5V4.5"/><path d="M10.5 13.5V6.5"/><path d="M14 13.5V2.5"/></svg>,
  workflow: <svg viewBox="0 0 16 16" width="18" height="18" fill="none" stroke="currentColor" strokeWidth="1.4"><circle cx="3.5" cy="4" r="1.8"/><circle cx="12.5" cy="4" r="1.8"/><circle cx="8" cy="12" r="1.8"/><path d="M5.3 4h5.4M4.5 5.6l2.6 4.8M11.5 5.6l-2.6 4.8"/></svg>,
  agent: <svg viewBox="0 0 16 16" width="18" height="18" fill="none" stroke="currentColor" strokeWidth="1.4"><circle cx="8" cy="5" r="2.5"/><path d="M3 14c0-2.8 2.2-4.5 5-4.5s5 1.7 5 4.5"/></svg>,
  tools: <svg viewBox="0 0 16 16" width="18" height="18" fill="none" stroke="currentColor" strokeWidth="1.4"><path d="M6 4 2 8l4 4M10 4l4 4-4 4"/></svg>,
  around: <svg viewBox="0 0 16 16" width="18" height="18" fill="none" stroke="currentColor" strokeWidth="1.4"><circle cx="8" cy="8" r="6.5"/><path d="M8 1.5v3M8 11.5v3M1.5 8h3M11.5 8h3"/></svg>,
}

function iconFor(title: string): ReactElement | null {
  const key = Object.keys(SECTION_ICONS).find(k => title.toLowerCase().includes(k))
  return key ? SECTION_ICONS[key] : null
}

interface Section { title: string; body: string; group: string | null }

/** Split the help markdown: the intro is everything before the first
 *  heading, each `## Title` is a page, and a `# Group` heading groups the
 *  pages after it in the rail. A guide without `#` headings is one flat
 *  list, so a deployment's own HELP_FILE keeps working. */
export function parseHelp(md: string): { intro: string; sections: Section[] } {
  const intro: string[] = []
  const sections: Section[] = []
  let group: string | null = null
  let current: Section | null = null
  for (const line of md.split('\n')) {
    const g = /^# (.+)$/.exec(line)
    const h = /^## (.+)$/.exec(line)
    if (g) { group = g[1].trim(); current = null; continue }
    if (h) { current = { title: h[1].trim(), body: '', group }; sections.push(current); continue }
    if (current) current.body += line + '\n'
    else if (group === null) intro.push(line)
  }
  for (const sec of sections) sec.body = sec.body.trim()
  return { intro: intro.join('\n').trim(), sections }
}

/** The guide marks text about Assistant as
 *  `<!-- ai -->…<!-- /ai -->` (an HTML comment, so it reads as plain text on
 *  GitHub). With AI features on the marks go; with them off the marked text
 *  goes too, and a list item left empty by that goes with it. */
export function aiGuideText(md: string, aiEnabled: boolean): string {
  if (aiEnabled) return md.replace(/<!-- \/?ai -->/g, '')
  return md
    .replace(/<!-- ai -->[\s\S]*?<!-- \/ai -->/g, '')
    .split('\n').filter(l => !/^\s*(\d+\.|[-*])\s*$/.test(l)).join('\n')
    .replace(/[ \t]+$/gm, '')
}

function ago(iso: string | null): string {
  if (!iso) return 'pending'
  const s = Math.max(0, (Date.now() - Date.parse(iso)) / 1000)
  if (s < 90) return `${Math.round(s)} seconds ago`
  if (s < 5400) return `${Math.round(s / 60)} minutes ago`
  return `${Math.round(s / 3600)} hours ago`
}

/** The change log's page, which is not part of the guide's markdown. */
const WHATS_NEW = "What's new"
const WHATS_NEW_SLUG = 'whats-new'
const WHATS_NEW_ICON = <svg viewBox="0 0 16 16" width="18" height="18" fill="none" stroke="currentColor" strokeWidth="1.4"><path d="M8 1.8 9.6 6.4 14.2 8 9.6 9.6 8 14.2 6.4 9.6 1.8 8 6.4 6.4z"/></svg>

/** Who builds the Studio, its version and license; not part of the guide's
 *  markdown either. */
const ABOUT = 'About'
const ABOUT_SLUG = 'about'
const ABOUT_ICON = <svg viewBox="0 0 16 16" width="18" height="18" fill="none" stroke="currentColor" strokeWidth="1.4"><circle cx="8" cy="8" r="6.5"/><path d="M8 7.2v4"/><circle cx="8" cy="4.9" r="0.3" fill="currentColor"/></svg>

/** Assistant's page was Chat, and its address stays: notes in kept chats and
 *  people's own links name it. */
const ASSISTANT = 'Assistant'
const ASSISTANT_SLUG = 'chat'

export const slugOf = (t: string) => (t === WHATS_NEW ? WHATS_NEW_SLUG : t === ABOUT ? ABOUT_SLUG : t === ASSISTANT ? ASSISTANT_SLUG : t.toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-+|-+$/g, ''))

/** What answers a chat, once a part of Assistant's page. */
export const CHOOSE_HELP_PAGE = 'Choose what answers: piko or the Studio'

/** Addresses of pages the guide had before it was written again, each
 *  leading to the page that holds what it said: the checklist, chats and
 *  links people keep open them. A page by the old name, where there is
 *  one, comes first. */
export const OLD_HELP_PAGES: Record<string, string> = {
  assistant: ASSISTANT_SLUG,
  'adding-material': 'library',
  stats: 'stats-and-history',
  history: 'stats-and-history',
  'setup-and-the-sidebar': 'your-first-day-on-your-own-computer',
  'signing-in': 'your-first-day-on-a-studio-you-sign-in-to',
  'model-access': 'accounts',
  'working-offline': 'getting-around',
  'networks-that-inspect-https-and-proxies': 'getting-around',
  'using-it-from-other-tools': 'code',
  'the-index': 'indexing',
}

/** A chat's note on what answered it links "About switching" to Assistant's
 *  address with note=engine (server-go chat engineNoteMark), kept chats
 *  too; that part is a page of its own now. */
const pageAsked = (slug: string) =>
  slug === ASSISTANT_SLUG && /^#view=help:chat\?(?:.*&)?note=engine(?:&|$)/.test(location.hash) ? slugOf(CHOOSE_HELP_PAGE) : slug

/** The guide's pages about pages AI features off removes. */
// The pages a chat needs; what answers it and piko's own were part of Assistant's.
export const AI_HELP_PAGES = [ASSISTANT, CHOOSE_HELP_PAGE, 'A piko chat', 'What piko may do', 'Sign piko in on a machine', 'What a chat can search and change', 'The chat list', 'Ask for files and reports', 'When piko does not answer', 'Agents']
/** The guide's page about the Transfers page, shown where the server has it. */
export const TRANSFERS_HELP_PAGE = 'Transfers'

/** A link from one page of the guide to another: [Search](#view=help:search). */
export const HELP_PAGE_LINK = /^#view=help:([a-z0-9-]+)$/

const DefaultLink = defaultComponents.a!

/** `shown`: whether Help is the page on screen; it stays mounted. */
export function HelpView({ shown = true }: { shown?: boolean } = {}) {
  const cfg = useAppConfig()
  const [md, setMd] = useState<string>('')
  const [stats, setStats] = useState<{ files?: number; dirs?: number; totalBytes?: number } | null>(null)
  const [idx, setIdx] = useState<IndexStatus | null>(null)
  const [active, setActive] = useState<string>('Overview')
  const [pendingSlug, setPendingSlug] = useState<string | null>(() => { const slug = location.hash.match(/^#view=help:([a-z0-9-]+)/)?.[1]; return slug ? pageAsked(slug) : null })

  const goSection = (title: string) => {
    setActive(title)
    history.replaceState(null, '', `${location.pathname}${location.search}#view=help:${slugOf(title)}`)
  }

  // A link to another page of the guide opens it here and adds to the
  // history, so Back returns to the page it was followed from (the app
  // routes #view= links the same way); any other link goes as Streamdown
  // sends it, through its question first. A click in the rail replaces the
  // address instead.
  const components = useMemo(() => ({
    a: (props: ComponentProps<typeof DefaultLink>) => {
      const slug = typeof props.href === 'string' ? props.href.match(HELP_PAGE_LINK)?.[1] : undefined
      if (!slug) return <DefaultLink {...props} />
      return (
        <a href={props.href} className="help-page-link wrap-anywhere font-medium text-primary underline" onClick={e => {
          e.preventDefault()
          location.hash = `view=help:${slug}`
        }}>{props.children}</a>
      )
    },
  }), [])

  // Each page opens at its top.
  const contentRef = useRef<HTMLElement>(null)
  useEffect(() => { contentRef.current?.scrollTo?.({ top: 0 }) }, [active])

  useEffect(() => {
    fetch('/api/help').then(r => r.text()).then(setMd).catch(() => setMd('Help content unavailable.'))
    api.stats().then(setStats).catch(() => {})
    api.indexStatus().then(setIdx).catch(() => {})
  }, [])

  // With AI features off, the guide's Assistant, piko and Agents pages describe pages
  // that are not there, so they leave the rail with them.
  const aiEnabled = aiOn(cfg)
  const parsed = parseHelp(aiGuideText(md, aiEnabled))
  const intro = parsed.intro
  // Transfers likewise, on a server without the transfers API.
  const [hasTransfers, setHasTransfers] = useState(true)
  useEffect(() => { void transfersPresent().then(setHasTransfers) }, [])
  const sections = parsed.sections.filter(s => (aiEnabled || !AI_HELP_PAGES.includes(s.title)) && (hasTransfers || s.title !== TRANSFERS_HELP_PAGE))

  // A link to a page of Help (#view=help:<page>) after this view is up, and
  // What's new asked for from the footer or Settings.
  useEffect(() => {
    const onSection = (e: Event) => {
      const d = (e as CustomEvent).detail as { view?: string; section?: string }
      if (d?.view === 'help' && d.section) setPendingSlug(pageAsked(d.section))
    }
    window.addEventListener('ade-view-section', onSection)
    // Back and Forward between pages, and a link followed, show the page of the address.
    const onHash = () => { const slug = location.hash.match(/^#view=help:([a-z0-9-]+)/)?.[1]; if (slug) setPendingSlug(pageAsked(slug)) }
    window.addEventListener('hashchange', onHash)
    const off = onWhatsNew(() => setActive(WHATS_NEW))
    const offAbout = onAbout(() => setActive(ABOUT))
    return () => { window.removeEventListener('ade-view-section', onSection); window.removeEventListener('hashchange', onHash); off(); offAbout() }
  }, [])

  // Restore the section from the hash once the markdown has arrived. What's
  // new and About do not wait for it.
  useEffect(() => {
    if (!pendingSlug) return
    if (pendingSlug === WHATS_NEW_SLUG) { setActive(WHATS_NEW); setPendingSlug(null); return }
    if (pendingSlug === ABOUT_SLUG) { setActive(ABOUT); setPendingSlug(null); return }
    if (!sections.length) return
    if (pendingSlug === 'overview') { setActive('Overview'); setPendingSlug(null); return }
    const hit = sections.find(s => slugOf(s.title) === pendingSlug) ?? sections.find(s => slugOf(s.title) === OLD_HELP_PAGES[pendingSlug])
    if (hit) setActive(hit.title)
    setPendingSlug(null)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [md, pendingSlug])

  const current = (active === 'Overview' || active === WHATS_NEW || active === ABOUT ? null : sections.find(s => s.title === active)) ?? null
  // The rail's groups, in order. Only the group being read starts open, so
  // the guide opens as a few headings, not a wall of pages.
  const groups = sections.reduce<{ name: string | null; items: Section[] }[]>((acc, sec) => {
    const last = acc[acc.length - 1]
    if (last && last.name === sec.group) last.items.push(sec); else acc.push({ name: sec.group, items: [sec] })
    return acc
  }, [])
  // A header click is remembered for this visit; otherwise a group is open
  // when it holds the page being read, or is the first group on Overview.
  const [chosen, setChosen] = useState<Record<string, boolean>>({})
  const isOpen = (name: string, items: Section[], i: number) =>
    chosen[name] ?? (items.some(x => x.title === active) || (active === 'Overview' && i === 0))

  return (
    <div className="help-view">
      <div className="help-docs card">
        <SectionStrip active={active} shown={shown} label="User guide">
          <div className="help-nav-head">
            {cfg.iconUrl ? <img className="help-nav-icon" src={cfg.iconUrl} alt="" /> : null}
            <span>User guide</span>
          </div>
          <button className={active === 'Overview' ? 'active' : ''} onClick={() => goSection('Overview')}>Overview</button>
          <button className={active === WHATS_NEW ? 'active' : ''} onClick={() => goSection(WHATS_NEW)}>{WHATS_NEW_ICON} <span>{WHATS_NEW}</span></button>
          {groups.map((g, i) => {
            const pages = g.items.map(s => (
              <button key={s.title} className={active === s.title ? 'active' : ''} onClick={() => goSection(s.title)}>
                {iconFor(s.title)} <span>{s.title}</span>
              </button>
            ))
            if (!g.name) return <div key={`flat-${i}`}>{pages}</div>
            return (
              <Disclosure key={g.name} className="help-nav-group" summaryClassName="help-group-toggle" panelClassName="help-nav-group-pages"
                summary={<span>{g.name}</span>} open={isOpen(g.name, g.items, i)} onOpenChange={next => setChosen(c => ({ ...c, [g.name!]: next }))}>
                {pages}
              </Disclosure>
            )
          })}
          <button className={`help-nav-about${active === ABOUT ? ' active' : ''}`} onClick={() => goSection(ABOUT)}>{ABOUT_ICON} <span>{ABOUT}</span></button>
        </SectionStrip>
        <article className="help-content" ref={contentRef}>
          {active === WHATS_NEW ? (
            <WhatsNew />
          ) : active === ABOUT ? (
            <About />
          ) : current === null ? (
            <>
              <h1>{cfg.appName}</h1>
              <div className="md-body"><Streamdown rehypePlugins={markdownRehypePlugins} components={components}>{intro}</Streamdown></div>
              <p className="muted help-hint">Each section in the left rail covers one part of the application.{aiEnabled && ' The assistant reads this same guide, so asking it "how do I…" works too.'}</p>
            </>
          ) : (
            <>
              <h1>{current.title}</h1>
              <div className="md-body"><Streamdown rehypePlugins={markdownRehypePlugins} components={components}>{current.body}</Streamdown></div>
              {current.title === GETTING_STARTED_PAGE && <ShowChecklist />}
              {current.title.toLowerCase().includes('index') && (
                <div className="help-stats">
                  <div><span className="stat-num">{stats?.files?.toLocaleString() ?? '…'}</span><span className="stat-label">files indexed</span></div>
                  <div><span className="stat-num">{stats?.dirs?.toLocaleString() ?? '…'}</span><span className="stat-label">directories</span></div>
                  <div><span className="stat-num">{stats?.totalBytes ? `${(stats.totalBytes / 1e9).toFixed(1)} GB` : '…'}</span><span className="stat-label">corpus size</span></div>
                  <div><span className="stat-num">{ago(idx?.lastSweepAt ?? null)}</span><span className="stat-label">last sync</span></div>
                </div>
              )}
            </>
          )}
        </article>
      </div>
    </div>
  )
}

/** The guide's page about the checklist, which brings the card back. */
export const GETTING_STARTED_PAGE = 'Getting started'

/** Shows the getting-started checklist again, open, or says that every
 *  step is done, when it is. */
function ShowChecklist() {
  const cfg = useAppConfig()
  const [list, setList] = useState<Checklist | null>(null)
  useEffect(() => { fetchChecklist().then(setList, () => {}) }, [])
  if (list?.finished) return <p className="muted getting-started-all-done">Every step that applies here is done.</p>
  return (
    <p>
      <Button variant="secondary" onClick={() => setShownFor(checklistUser(cfg), 'open')}>Show the checklist</Button>
    </p>
  )
}
