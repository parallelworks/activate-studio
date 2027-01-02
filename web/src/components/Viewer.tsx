import { ReactElement, Suspense, lazy, useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Button, Callout, ConfirmModal, EmptyState, IconButton, Loader, TabPanel, Tabs } from '@parallelworks/ui'
import { RefreshIcon, ZoomInIcon, ZoomOutIcon } from '@parallelworks/ui/icons'
import { Streamdown } from 'streamdown'
import { markdownRehypePlugins } from '../ownOriginImages'
import { statusOf } from '../requestErrors'
import { api, FOLLOW_MS, itemOf, statPath, withLibrary, FileContent, type FileStat, type SourceFolder, type OfficeBlock, type OfficeOutline, type TextSaved } from '../api'
import { AUTO_REQUEST } from '../ownRequest'
import { useWatch } from '../live'
import { saveChecked } from '../libraryDownload'
import { forgetHash } from '../lastLocation'
import { TagMenu } from './TagMenu'
const ModelViewer = lazy(() => import('./ModelViewer').then(m => ({ default: m.ModelViewer })))
import { DataTree } from './DataTree'
import { DagViewer } from './DagViewer'
import { PdfJsPages } from './PdfJsPages'
import { pageWidth, stepZoom, useSettled, ZOOM_MAX, ZOOM_MIN, ZoomView, type ZoomControl, type Zooming } from './ZoomView'
import { CsvTable, DELIMITED_SUFFIXES, detectDelimiter } from './CsvTable'
import { TableEditor, type OpenTable } from './TableEditor'
import { TaskMarkdown, type TaskAt } from './TaskMarkdown'
import { MathMarkdown } from './MathMarkdown'
import { readCsv, tooLargeForTable } from '../csvDoc'
import { toggleTask } from '../markdownTasks'
import { GRID_SUFFIXES, SheetWorkbook } from './SheetWorkbook'
import { LockedButton } from './LockedButton'
import { mainWritable, useAppConfig } from '../config'
import { copyItemLink, copyLinkLabel } from '../itemLinks'
import { loadCodeEditor, TextEditor, type OpenText } from './TextEditor'
import { TextNote } from './TextNote'
import { indexText, watchDeleted } from '../transfers'
import { TEXT_MAX, TEXT_TOO_LARGE, TextConflict, toEdit } from '../textFiles'
import { useShownPath } from '../libraryPath'
import { PartBoundary } from './PartBoundary'
import { PagesRead } from './PagesRead'
import { openLibraryRow } from './OmittedLine'

const OFFICE_SUFFIXES = ['.docx', '.pptx', '.xlsx', '.doc', '.ppt', '.xls', '.odt', '.odp', '.ods']
/** Office files the server reads without LibreOffice (officePreview.ts). */
const OUTLINE_SUFFIXES = ['.pptx', '.docx', '.xlsx', '.odp', '.odt', '.ods']
const SLIDE_SUFFIXES = ['.pptx', '.ppt', '.odp']
const SHEET_SUFFIXES = ['.xlsx', '.xls', '.ods']
type Tab = 'preview' | 'indexed' | 'source' | 'workflow'

const JSON_SUFFIXES = ['.json', '.jsonl', '.geojson', '.ipynb']
const YAML_SUFFIXES = ['.yaml', '.yml']

const PDF_PAGE_CAP = 150

/** What a look at the open file found: it is not there any more, it was
 *  rewritten (the viewer has taken the new version), or it is as it was. */
export type FileCheck = 'missing' | 'changed' | 'same'

/** What an Office file's Preview tab is called: what it shows. */
function officeLabel(suffix: string): string {
  return SLIDE_SUFFIXES.includes(suffix) ? 'Slides' : SHEET_SUFFIXES.includes(suffix) ? 'Sheets' : 'Document'
}

/** Why a file's pages are not shown, where the server says it in a sentence
 *  for the person; null for a message of a program, or none. */
const pagesWhy = (why: string | null) => (why && /^(This|The) [^\n]*\.$/.test(why) ? why : null)

/**
 * PDFs and Office files preview as server-rendered page images; the
 * browser's own PDF viewer is unavailable in the platform's sandboxed
 * session iframe, so an <iframe src=...pdf> shows nothing there. Page images
 * need LibreOffice (for Office files) and poppler; where they cannot be
 * made, an Office file shows its outline read from the file, and a PDF its
 * extracted text. A page image that fails to load is treated the same way,
 * so the tab never shows broken images. `onUnavailable` says there is
 * nothing to preview at all, and the viewer opens the indexed text instead.
 *
 * A file can be rewritten, renamed or deleted while its pages are on
 * screen, and a page asked for after that fails too. So before any
 * fallback the viewer looks at the file again (`recheck`): a file that is
 * gone gets the viewer's message, a rewritten one starts this preview
 * over, and only a file that is as it was falls back. A page past the end
 * of a file that still reads the same gets the page count read again.
 */
function PagedPreview({ path, version, office, noOutline, markdown, recheck, onUnavailable, zooming }: {
  path: string
  version?: number
  office: boolean
  /** No outline in place of the pages (a workbook: its grid is that). */
  noOutline?: boolean
  markdown: boolean
  recheck: () => Promise<FileCheck>
  onUnavailable: (why: string) => void
  zooming: Zooming
}) {
  const [pages, setPages] = useState<number | null>(null)
  // Counts the times the page count was read again, so the pages are
  // asked for anew.
  const [recount, setRecount] = useState(0)
  const counting = useRef(false)
  const [error, setError] = useState<string | null>(null)
  const [stage, setStage] = useState<'pages' | 'pdfjs' | 'outline' | 'text'>('pages')
  const [fallbackText, setFallbackText] = useState<string | null>(null)
  const outline = OUTLINE_SUFFIXES.includes(suffixOf(path)) && !noOutline
  // Several page images can fail at once; the first one decides.
  const failed = useRef(false)

  useEffect(() => {
    failed.current = false
    setPages(null)
    setError(null)
    setStage('pages')
    setFallbackText(null)
    fetch(withLibrary(`/api/kb/pdf-info?path=${encodeURIComponent(path)}`))
      .then(r => (r.ok ? r.json() : r.json().then((d: { error?: string }) => Promise.reject(new Error(d.error ?? `${r.status}`)))))
      .then(d => setPages(d.pages))
      .catch(e => fail(String((e as Error).message ?? e)))
  }, [path])

  // Page images cannot be had: the outline for an Office file the server
  // reads; for a PDF its pages drawn here by pdf.js, then its extracted
  // text; else nothing to preview. Not for a file that has gone or been
  // rewritten, which the viewer handles.
  const fail = (why: string) => {
    if (failed.current) return
    failed.current = true
    void recheck().then(state => {
      if (state === 'same') fallBack(why)
      else failed.current = false
    })
  }
  const fallBack = (why: string) => {
    setError(why)
    if (office) {
      if (outline) setStage('outline')
      else onUnavailable(why)
      return
    }
    setStage('pdfjs')
  }
  // A page image did not load. Once at a time: several fail together.
  const pageFailed = () => {
    if (failed.current || counting.current) return
    counting.current = true
    const why = 'a page could not be rendered'
    void (async () => {
      try {
        if (await recheck() !== 'same') return
        // The page's own look, after a page image failed to load.
        const r = await fetch(withLibrary(`/api/kb/pdf-info?path=${encodeURIComponent(path)}`), { headers: AUTO_REQUEST })
        const d = r.ok ? await r.json() as { pages?: number } : null
        if (typeof d?.pages === 'number' && d.pages !== pages) {
          // The file has another number of pages now: show those.
          setPages(d.pages)
          setRecount(n => n + 1)
          return
        }
        failed.current = true
        fallBack(why)
      } catch {
        failed.current = true
        fallBack(why)
      } finally {
        counting.current = false
      }
    })()
  }
  const showText = (why: string) => {
    setError(why)
    setStage('text')
    fetch(withLibrary(`/api/kb/file?path=${encodeURIComponent(path)}`)).then(r => (r.ok ? r.json() : null))
      .then(f => { if (f?.content?.trim()) setFallbackText(f.content); else onUnavailable(why) })
      .catch(() => onUnavailable(why))
  }

  if (stage === 'pdfjs') return <PdfJsPages url={api.rawUrl(path, version)} cap={PDF_PAGE_CAP} zooming={zooming} onFail={why => showText(error ? `${error}; ${why}` : why)} />
  if (stage === 'outline') return <OfficeOutlineView path={path} why={pagesWhy(error)} onFail={why => onUnavailable(pagesWhy(error) || why || error || '')} />
  if (stage === 'text') {
    if (fallbackText == null) return <div className="muted pad"><Loader inline size={16} label="Reading the text…" /></div>
    return (
      <div className="pad">
        <p className="muted">Page images cannot be made here ({error}), so this is the document's extracted text.</p>
        {markdown
          ? <div className="md-body"><Streamdown rehypePlugins={markdownRehypePlugins}>{fallbackText}</Streamdown></div>
          : <pre className="extracted-fallback">{fallbackText}</pre>}
      </div>
    )
  }
  if (pages === null) return <div className="muted pad"><Loader inline size={16} label="Rendering preview…" /></div>
  const shown = Math.min(pages, PDF_PAGE_CAP)
  return (
    <ZoomView zooming={zooming} label="Pages">
      {fit => (
        <ServerPages
          width={pageWidth(fit, zooming.zoom)} zoomed={zooming.zoom > 1}
          url={n => api.pdfPageUrl(path, n, version) + (recount ? `&r=${recount}` : '')}
          recount={recount} shown={shown} pages={pages} onError={pageFailed}
        />
      )}
    </ZoomView>
  )
}

/** The resolutions the server draws a page at (kb.PageDPIs). */
const PAGE_DPIS = [130, 200, 300, 400]

/** The resolution to ask for a page shown `width` CSS pixels wide: the
 *  first, unless zoomed in, and then the one that gives the screen a pixel
 *  for each of its own (a letter page is 8.5 inches wide). */
export function pageDpi(width: number, zoomed: boolean, ratio = window.devicePixelRatio || 1): number {
  if (!zoomed || !width) return PAGE_DPIS[0]
  const want = (width * Math.min(ratio, 3)) / 8.5
  return PAGE_DPIS.find(d => want <= d) ?? PAGE_DPIS[PAGE_DPIS.length - 1]
}

/** The server's page images, each `width` wide. Zoomed in, they are asked
 *  for again finer once the zoom settles; a finer image once shown is kept
 *  for the rest of the file, so zooming back out asks for nothing. */
function ServerPages({ width, zoomed, url, recount, shown, pages, onError }: {
  width: number
  zoomed: boolean
  url: (n: number) => string
  recount: number
  shown: number
  pages: number
  onError: () => void
}) {
  const settled = useSettled(width)
  const [dpi, setDpi] = useState(PAGE_DPIS[0])
  useEffect(() => { setDpi(d => Math.max(d, pageDpi(settled, zoomed))) }, [settled, zoomed])
  return (
    <div className="pdf-pages">
      {Array.from({ length: shown }, (_, i) => (
        <PageImage
          key={`${recount}:${i}`}
          src={url(i + 1) + (dpi !== PAGE_DPIS[0] ? `&dpi=${dpi}` : '')}
          alt={`page ${i + 1}`}
          width={width}
          onError={onError}
        />
      ))}
      {pages > shown && (
        <p className="muted pad">Showing the first {shown} of {pages} pages; use Download for the full document.</p>
      )}
    </div>
  )
}

/** One page image. A page not loaded yet takes a new address at once; one
 *  on screen keeps its image until the new one has loaded, so a finer
 *  drawing replaces it without the page going blank, and a finer one that
 *  fails leaves the page as it was. */
function PageImage({ src, alt, width, onError }: { src: string; alt: string; width: number; onError: () => void }) {
  const [shown, setShown] = useState(src)
  const loaded = useRef(false)
  useEffect(() => {
    if (src === shown) return
    if (!loaded.current) { setShown(src); return }
    const img = new Image()
    img.onload = () => setShown(src)
    img.src = src
    return () => { img.onload = null }
  }, [src, shown])
  return (
    <img
      data-zoom-item
      className="pdf-page-img"
      src={shown}
      alt={alt}
      loading="lazy"
      style={width ? { width, maxWidth: 'none' } : undefined}
      onLoad={() => { loaded.current = true }}
      onError={onError}
    />
  )
}

function OfficeBlocks({ path, blocks }: { path: string; blocks: OfficeBlock[] }) {
  return (
    <>
      {blocks.map((b, i) => {
        if (b.t === 'h') {
          const H = (`h${Math.min(6, b.level + 2)}`) as 'h3'
          return <H key={i} className="office-h">{b.text}</H>
        }
        if (b.t === 'p') {
          return (
            <p key={i} className={b.list ? 'office-p office-li' : 'office-p'} style={b.level ? { marginLeft: `${b.level * 1.25}rem` } : undefined}>
              {b.text}
            </p>
          )
        }
        if (b.t === 'table') return <OfficeTable key={i} rows={b.rows} />
        return <img key={i} className="office-img" src={api.officeMediaUrl(path, b.media)} alt="" loading="lazy" onError={e => { e.currentTarget.hidden = true }} />
      })}
    </>
  )
}

function OfficeTable({ rows }: { rows: string[][] }) {
  if (!rows.length) return null
  return (
    <div className="office-table-wrap">
      <table className="office-table">
        <tbody>
          {rows.map((r, i) => <tr key={i}>{r.map((c, j) => <td key={j}>{c}</td>)}</tr>)}
        </tbody>
      </table>
    </div>
  )
}

/** An Office file's slides, paragraphs, tables and sheets, read from the
 *  file itself where its pages are not rendered. */
function OfficeOutlineView({ path, why, onFail }: { path: string; why: string | null; onFail: (why: string) => void }) {
  const [outline, setOutline] = useState<OfficeOutline | null>(null)
  useEffect(() => {
    setOutline(null)
    api.officePreview(path)
      .then(o => {
        const empty = o.kind === 'slides' ? !o.slides.length : o.kind === 'sheets' ? !o.sheets.length : !o.blocks.length
        if (empty) onFail('')
        else setOutline(o)
      })
      .catch(e => onFail(String((e as Error).message ?? e)))
  }, [path])
  if (!outline) return <div className="muted pad"><Loader inline size={16} label="Reading the file…" /></div>
  return (
    <div className="viewer-body office-outline">
      <p className="muted office-note">The text and pictures in the file, without its layout. {why ?? 'A rendering of its pages needs LibreOffice.'}</p>
      {outline.kind === 'slides' && outline.slides.map(sl => (
        <section key={sl.n} className="office-slide" aria-label={`Slide ${sl.n}`}>
          <div className="office-slide-n">Slide {sl.n}</div>
          {sl.title && <h3 className="office-slide-title">{sl.title}</h3>}
          <OfficeBlocks path={path} blocks={sl.blocks} />
        </section>
      ))}
      {outline.kind === 'document' && <OfficeBlocks path={path} blocks={outline.blocks} />}
      {outline.kind === 'sheets' && outline.sheets.map(sh => (
        <section key={sh.name} className="office-sheet">
          <h3 className="office-h">{sh.name}</h3>
          <OfficeTable rows={sh.rows} />
          {sh.truncated && <p className="muted">The first 200 rows and 30 columns; use Download for the whole sheet.</p>}
        </section>
      ))}
      {outline.truncated && <p className="muted">Part of the file is shown; use Download for all of it.</p>}
    </div>
  )
}

function suffixOf(p: string): string {
  const i = p.lastIndexOf('.')
  return i >= 0 ? p.slice(i).toLowerCase() : ''
}

/**
 * Scroll a range into the middle of whatever scrolls it. scrollIntoView
 * on the range's element would land on the top of a long <pre>, not on
 * the match inside it, so the scroll is computed from the range's own
 * rectangle against the nearest scrolling ancestor.
 */
function scrollRangeIntoView(range: Range): void {
  const rect = range.getBoundingClientRect()
  let el: HTMLElement | null = range.startContainer.parentElement
  while (el) {
    const st = getComputedStyle(el)
    if (/(auto|scroll)/.test(st.overflowY) && el.scrollHeight > el.clientHeight) {
      const box = el.getBoundingClientRect()
      el.scrollTop += rect.top - box.top - el.clientHeight / 2 + rect.height / 2
      return
    }
    el = el.parentElement
  }
  window.scrollBy({ top: rect.top - window.innerHeight / 2 })
}

/** The words a find string is really asking for: quotes and fts5 operators dropped. */
export function findTerms(text: string): string[] {
  return text.split(/\s+/)
    .map(t => t.replace(/^["'(]+|["')]+$/g, ''))
    .filter(t => t.length >= 2 && !/^(AND|OR|NOT|NEAR)$/i.test(t))
}

/** The text Find highlights for its terms, any of them, ignoring case. A
 *  term's letters and digits must appear in order, and punctuation between
 *  them matches any punctuation or space, as search reads words: a search
 *  for NIST_SP811 matched "NIST SP811", and Find highlights it there. A
 *  term with fewer than two such parts is matched as typed. */
export function findPattern(terms: string[]): RegExp {
  const esc = (t: string) => t.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
  return new RegExp(terms.map(t => {
    const parts = t.split(/[^\p{L}\p{N}]+/u).filter(Boolean)
    return parts.length >= 2 ? parts.map(esc).join('[^\\p{L}\\p{N}]+') : esc(t)
  }).join('|'), 'giu')
}

/** Why the Indexed text tab is empty: the library is indexing, the file
 *  changed after its last pass, or it was indexed and has no text. */
/** The background sync's interval in words; it runs a minute apart at
 *  the least. */
function syncEvery(sec: number): string {
  const min = Math.round(Math.max(sec, 60) / 60)
  if (min < 2) return 'minute'
  if (min < 120) return `${min} minutes`
  const h = Math.round(min / 60)
  return h < 48 ? `${h} hours` : `${Math.round(h / 24)} days`
}

/** What brings the index up to date at once; null where it is Sync now and
 *  the viewer may not (the main library is read only for them). */
const catchUpNow = (c: 'sync' | 'rebuild', canSync: boolean) => c === 'rebuild' ? 'Rebuild in Settings, Indexing, Libraries'
  : canSync ? 'Sync now at the bottom of the navigation' : null

const shortDate = (d: Date) => d.toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' })

/** The line above indexed text that is older than the file, or null. */
function staleIndexedText(file: FileContent, canSync: boolean): string | null {
  const ix = file.index
  if (!ix || ix.state === 'unindexed') return null
  const changed = `This text is from before the file changed on ${shortDate(new Date(file.mtime * 1000))}.`
  if (ix.state === 'indexing') return `${changed} The library is indexing now; the new text appears here when that ends.`
  if ('catchUp' in ix) {
    const now = catchUpNow(ix.catchUp, canSync)
    if (!(ix.syncEvery > 0)) return `${changed} The background sync is paused, so ${now ?? 'an administrator\'s sync'} updates it.`
    return `${changed} It updates at the next background sync (every ${syncEvery(ix.syncEvery)})${now ? `, or at once with ${now}` : ''}.`
  }
  const at = new Date(ix.indexedAt)
  return `${changed} The library's last index pass was${Number.isNaN(at.getTime()) ? ' before that' : ` on ${shortDate(at)}`}; rebuild the library to update it.`
}

/** What the Indexed text tab shows: the text the index holds (a library
 *  on another system is read from its index), or the text read from the
 *  file to index it, which the index may not hold. */
export function indexedTextNote(file: Pick<FileContent, 'textFrom'>): string {
  return file.textFrom === 'read'
    ? 'This is the text read from the file to index it, not the original file. If search does not find it, the index log says why.'
    : 'This is the text representation stored in the search index, not the original file.'
}

function noIndexedText(file: FileContent, isImage: boolean, canSync: boolean): string {
  const ix = file.index
  if (ix?.state === 'indexing') return 'Not indexed yet. The library is indexing now; its text appears here when that ends.'
  if (ix?.state === 'unindexed') {
    return `This library has no index yet. ${ix.catchUp === 'sync' ? (canSync ? 'Build index in Settings, Indexing, Building' : 'An administrator\'s build of it') : catchUpNow(ix.catchUp, canSync)} adds its text.`
  }
  if (ix?.state === 'newer' && 'catchUp' in ix) {
    const now = catchUpNow(ix.catchUp, canSync)
    if (!(ix.syncEvery > 0)) return `Added or changed since the library's last index pass. The background sync is paused, so ${now ?? 'an administrator\'s sync'} adds its text.`
    return `Added or changed since the library's last index pass. The background sync, every ${syncEvery(ix.syncEvery)}, adds its text${now ? `; ${now} adds it at once` : ''}.`
  }
  if (ix?.state === 'newer') {
    const at = new Date(ix.indexedAt)
    const when = Number.isNaN(at.getTime()) ? '' : ` on ${at.toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' })}`
    return `Added or changed after the library's last index pass${when}. Rebuild the library to add its text.`
  }
  return `No text is stored in the index for this file${isImage ? ' yet; the next index pass adds OCR text and a description' : ''}.`
}

/** Indexed text longer than this (UTF-16 units) is shown as plain text:
 *  formatting a long manual's text as Markdown holds the page for seconds
 *  in WebKit (the Linux and macOS windows), about a second in Chromium. */
export const MARKDOWN_FORMAT_MAX = 60_000

/** Each file's zoom while the Studio is open, so a file opened again
 *  shows as it was left. */
const zoomByPath = new Map<string, number>()

/** An image at the pane's width, or its own when narrower, times the zoom. */
function ZoomImage({ src, alt, fit, zoom, onError }: { src: string; alt: string; fit: number; zoom: number; onError: () => void }) {
  const [natural, setNatural] = useState(0)
  const base = natural && fit ? Math.min(natural, fit) : 0
  return (
    <img
      data-zoom-item
      src={src}
      alt={alt}
      style={base ? { width: Math.round(base * zoom), maxWidth: 'none' } : { maxWidth: '100%' }}
      onLoad={e => setNatural(e.currentTarget.naturalWidth)}
      onError={onError}
    />
  )
}

export function Viewer({ path, find, onDeleted, onOpen, startEditing, readOnly, labelsLocked, onCopyWithTransfers }: {
  path: string | null
  /** Text to land on and highlight, typically the search query that led here. */
  find?: string
  onDeleted: (path: string) => void
  /** Opens another file here; text files are edited where it is given. */
  onOpen?: (path: string) => void
  /** Copies the file with Transfers, offered where it is too large to download. */
  onCopyWithTransfers?: (() => void) | undefined
  /** A file just made, which opens in the editor, once for each value. */
  startEditing?: { path: string } | null
  /** Why the file cannot be deleted here, for a file in a read-only
   *  library; Delete is then disabled and says so. */
  readOnly?: string | null
  /** Why labels cannot be set on this file (the main library on a shared
   *  Studio), or null. */
  labelsLocked?: string | null
}) {
  // In All libraries a path starts with its library's id: shown by name.
  const shown = useShownPath()
  const [file, setFile] = useState<FileContent | null>(null)
  const [error, setError] = useState<string | null>(null)
  // The file is not there (404), as against one that cannot be read.
  const [missing, setMissing] = useState(false)
  // A library whose folder is not known: its card, where the reader may
  // name it (Originals via), is linked under the reason.
  const [sourceFolder, setSourceFolder] = useState<SourceFolder | null>(null)
  // The file was open and is no longer there: moved, renamed or deleted
  // by something else (the assistant, another window, the file system).
  const [gone, setGone] = useState(false)
  // When the file was last read again at the time it already had (Reload,
  // or a rewrite within the same second): the previews' addresses carry
  // it in place of that time, so they are not taken from the browser's
  // cache.
  const [fresh, setFresh] = useState<{ mtime: number; at: number } | null>(null)
  const [reloading, setReloading] = useState(false)
  // A change made to the file while it is open in the editor, which the
  // editor says (a count, so each one is news).
  const [outside, setOutside] = useState(0)
  const cfg = useAppConfig()
  const { linkBase } = cfg
  const canSync = mainWritable(cfg)
  const [tab, setTab] = useState<Tab>('preview')
  // Zoom for a PDF's or Office file's pages, or an image (ZoomView). The
  // buttons show while such a preview is on screen.
  const [zoom, setZoomState] = useState(() => (path && zoomByPath.get(path)) || 1)
  const [zoomShown, setZoomShown] = useState(false)
  const zoomControl = useRef<ZoomControl | null>(null)
  useEffect(() => { setZoomState((path && zoomByPath.get(path)) || 1) }, [path])
  const setZoom = useCallback((z: number) => {
    if (path) zoomByPath.set(path, z)
    setZoomState(z)
  }, [path])
  const zooming = useMemo<Zooming>(() => ({ zoom, onZoom: setZoom, control: zoomControl, onShown: setZoomShown }), [zoom, setZoom])
  // The header's height, for the tab row that stays under it: in a narrow
  // pane the buttons wrap onto a second line, and a fixed offset left the
  // tabs under the header.
  const headSize = useRef<ResizeObserver | null>(null)
  const headRef = useCallback((el: HTMLDivElement | null) => {
    headSize.current?.disconnect()
    headSize.current = null
    if (!el) return
    const set = () => el.parentElement?.style.setProperty('--viewer-head-h', `${el.offsetHeight}px`)
    set()
    if (typeof ResizeObserver === 'undefined') return
    headSize.current = new ResizeObserver(set)
    headSize.current.observe(el)
  }, [])
  // Set when the file has no preview to show (no page images and nothing
  // read from it): the Preview tab goes and the indexed text says why.
  const [previewGone, setPreviewGone] = useState<string | null>(null)
  // A workbook shows as a grid; Print view is LibreOffice's pages of it.
  // gridFailed holds why the grid could not read the file, which then
  // shows its print view.
  const [sheetPrint, setSheetPrint] = useState(false)
  const [gridFailed, setGridFailed] = useState('')
  const [printGone, setPrintGone] = useState('')
  const [confirming, setConfirming] = useState(false)
  const [downloading, setDownloading] = useState(false)
  const [tags, setTags] = useState<{ own: string[]; inherited: string[] }>({ own: [], inherited: [] })
  // Find in this file. Matches are painted with the CSS Custom Highlight
  // API rather than by wrapping text in <mark>, because the rendered
  // Markdown and the text bodies are React's DOM and rewriting their text
  // nodes underneath React breaks the next update.
  const bodyRef = useRef<HTMLDivElement>(null)
  const [findText, setFindText] = useState('')
  const [findOpen, setFindOpen] = useState(false)
  const [hitCount, setHitCount] = useState(0)
  const [hitIdx, setHitIdx] = useState(0)

  // Opened from a search result: seed the find bar with the query and
  // land on the tab that actually holds the matched text. A PDF or office
  // file previews as page images, which cannot be searched, so those open
  // on the indexed text, which is exactly what the search matched.
  useEffect(() => {
    if (!file || !path || file.path !== path) return
    setFindText(find ?? '')
    setFindOpen(!!find)
    setHitIdx(0)
    if (find) {
      const sfx = suffixOf(file.path)
      const paged = sfx === '.pdf' || OFFICE_SUFFIXES.includes(sfx) || file.kind === 'image'
      if (paged && file.content != null) setTab('indexed')
    }
  }, [find, path, file?.path])

  useEffect(() => {
    const root = bodyRef.current
    const H = (globalThis as unknown as { Highlight?: new (...r: Range[]) => unknown }).Highlight
    const reg = (globalThis as unknown as { CSS?: { highlights?: Map<string, unknown> } }).CSS?.highlights
    if (!root || !H || !reg) return
    reg.delete('find-hit'); reg.delete('find-current')
    const terms = findTerms(findText)
    if (!terms.length) { setHitCount(0); return }
    const re = findPattern(terms)
    const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT)
    const ranges: Range[] = []
    for (let n = walker.nextNode(); n; n = walker.nextNode()) {
      const text = (n as Text).data
      re.lastIndex = 0
      let m: RegExpExecArray | null
      while ((m = re.exec(text))) {
        const r = document.createRange()
        r.setStart(n, m.index); r.setEnd(n, m.index + m[0].length)
        ranges.push(r)
        if (!m[0].length) re.lastIndex++
      }
    }
    setHitCount(ranges.length)
    if (!ranges.length) return
    const i = Math.min(hitIdx, ranges.length - 1)
    reg.set('find-hit', new H(...ranges))
    reg.set('find-current', new H(ranges[i]))
    scrollRangeIntoView(ranges[i])
    return () => { reg.delete('find-hit'); reg.delete('find-current') }
  }, [findText, hitIdx, tab, findOpen, file?.content])

  useEffect(() => {
    if (!path) return
    const load = (auto = false) => api.tagsFor(path, auto).then(setTags).catch(() => setTags({ own: [], inherited: [] }))
    load()
    // Read again after a change of labels anywhere: the page's own read.
    const again = () => { void load(true) }
    window.addEventListener('ade-tags-changed', again)
    return () => window.removeEventListener('ade-tags-changed', again)
  }, [path])

  // The file in an editor: its text, or a CSV or TSV file as a table;
  // and why it could not be opened there.
  const [editing, setEditing] = useState<({ kind: 'text' } & OpenText) | ({ kind: 'table' } & OpenTable) | null>(null)
  const [opening, setOpening] = useState(false)
  const [editError, setEditError] = useState('')
  const edit = useCallback(async (p: string, as: 'text' | 'table' = 'text') => {
    if (as === 'text') void loadCodeEditor().catch(() => {})
    setOpening(true)
    setEditError('')
    try {
      const t = await api.textFile(p)
      if (open.current.path !== p) return
      if (as === 'table') {
        // One too large for the grid to edit is edited as text (the
        // table says so).
        const doc = readCsv(t.content, detectDelimiter(t.content, suffixOf(p)))
        if (!tooLargeForTable(doc)) { setEditing({ kind: 'table', path: p, version: t.version, content: t.content, doc }); return }
        void loadCodeEditor().catch(() => {})
      }
      const text = toEdit(t.content)
      if (text) setEditing({ kind: 'text', path: p, version: t.version, ...text })
      else setEditError('The lines of this file end in more than one way (CRLF and LF), which the editor could not keep. Download it to change it.')
    } catch (e) {
      if (open.current.path === p) setEditError(String((e as Error).message ?? e))
    } finally {
      if (open.current.path === p) setOpening(false)
    }
  }, [])
  const started = useRef<{ path: string } | null>(null)
  // A task list box being saved, and why one could not be.
  const ticking = useRef(false)
  const [tickBusy, setTickBusy] = useState(false)
  const [tickError, setTickError] = useState('')
  useEffect(() => {
    if (!startEditing || started.current === startEditing || startEditing.path !== path || file?.path !== path) return
    started.current = startEditing
    if (file.kind === 'text' && file.source === 'raw') void edit(path, DELIMITED_SUFFIXES.includes(suffixOf(path)) ? 'table' : 'text')
  }, [startEditing, path, file, edit])

  useEffect(() => {
    setEditing(null)
    setOpening(false)
    setEditError('')
    setTickError('')
    setFile(null)
    setError(null)
    setSourceFolder(null)
    setConfirming(false)
    setPreviewGone(null)
    setSheetPrint(false)
    setGridFailed('')
    setPrintGone('')
    setGone(false)
    setFresh(null)
    setOutside(0)
    if (!path) return
    setMissing(false)
    api.file(path).then(f => {
      setFile(f)
      // Text files ARE their own preview; office docs open on the rendered
      // original; anything else opens on whatever it has.
      setTab('preview')
    }).catch(e => {
      setError(String(e))
      setMissing((e as { status?: number })?.status === 404)
      setSourceFolder((e as { sourceFolder?: SourceFolder })?.sourceFolder ?? null)
      // A file that cannot be opened should not keep reopening: drop it from
      // the remembered location so the next visit lands on the library.
      forgetHash()
      if (location.hash.startsWith('#open=')) {
        history.replaceState(null, '', location.pathname + location.search + '#view=library')
      }
    })
  }, [path])

  // Looks at the open file again, on a sign that it may have changed: the
  // library changed, the window came back, or part of the preview failed
  // to load. A file that is gone is said to be, once, and nothing asks
  // for it again; a rewritten one is shown as it is now. `anew` shows it as
  // it is whatever its size and time say (the time is in whole seconds).
  // Such a look is the page's own (AUTO_REQUEST): it tries no computer
  // that refused the sign-in. `person` marks one a person asked for
  // (Reload, an edit closed), which may.
  const inEditor = useRef(false)
  inEditor.current = editing !== null
  const open = useRef<{ path: string | null; file: FileContent | null; gone: boolean }>({ path, file, gone })
  open.current = { path, file, gone }
  const checking = useRef<{ path: string; result: Promise<FileCheck> } | null>(null)
  const recheck = useCallback((anew = false, person = false): Promise<FileCheck> => {
    const { path: p, file: was, gone: isGone } = open.current
    // Not under an edit, whose save looks for itself.
    if (inEditor.current) return Promise.resolve('same')
    if (isGone) return Promise.resolve('missing')
    if (!p || !was || was.path !== p) return Promise.resolve('same')
    if (!anew && checking.current?.path === p) return checking.current.result
    const result = api.file(p, !person).then((f): FileCheck => {
      if (open.current.path !== p) return 'same'
      if (!anew && f.mtime === was.mtime && f.size === was.size) return 'same'
      setFile(f)
      if (f.mtime === was.mtime) setFresh({ mtime: f.mtime, at: Date.now() })
      setPreviewGone(null)
      return 'changed'
    }).catch((e): FileCheck => {
      if (open.current.path !== p || (e as { status?: number })?.status !== 404) return 'same'
      setGone(true)
      forgetHash()
      if (location.hash.startsWith('#open=')) {
        history.replaceState(null, '', location.pathname + location.search + '#view=library')
      }
      return 'missing'
    }).finally(() => { if (checking.current?.result === result) checking.current = null })
    checking.current = { path: p, result }
    return result
  }, [])
  // The open file is followed (live.ts): its size and time are read at
  // once when the Studio writes to a library, by anyone, and every
  // FOLLOW_MS while the page shows, for a change made on disk or by a
  // sync. When they change it is shown as it is now; under an edit the
  // editor says so and keeps what was typed.
  const lastStat = useRef<(FileStat & { path: string }) | null>(null)
  useWatch<FileStat>(path ? statPath(path) : '', FOLLOW_MS, !!path && !!file && file.path === path && !gone, s => {
    const was = open.current.file
    if (!path || !was || was.path !== path || s?.type !== 'file') return
    const before = lastStat.current?.path === path ? lastStat.current : null
    lastStat.current = { ...s, path }
    const moved = before
      ? s.mtime !== before.mtime || s.size !== before.size || s.ns !== before.ns
      : s.mtime !== was.mtime || s.size !== was.size
    if (!moved) return
    if (inEditor.current) setOutside(n => n + 1)
    else void recheck(true)
  }, e => {
    // Gone: said once, not at each look.
    if (e.status !== 404 || !path || (lastStat.current?.path === path && lastStat.current.size < 0)) return
    lastStat.current = { path, type: 'file', size: -1, mtime: -1 }
    if (inEditor.current) setOutside(n => n + 1)
    else void recheck()
  })
  const reload = () => {
    setReloading(true)
    void recheck(true, true).finally(() => setReloading(false))
  }
  useEffect(() => {
    const look = () => { void recheck() }
    window.addEventListener('ade-kb-changed', look)
    window.addEventListener('focus', look)
    return () => {
      window.removeEventListener('ade-kb-changed', look)
      window.removeEventListener('focus', look)
    }
  }, [recheck])

  if (!path) {
    return (
      <div className="viewer empty">
        <EmptyState
          variant="bare"
          title="Nothing open"
          description="Pick a file from the tree, drop new material on the Add button, or find something in Search."
        />
      </div>
    )
  }
  if (editing && editing.path === path) {
    const done = {
      onClose: () => { inEditor.current = false; setEditing(null); void recheck(true, true) },
      onSaved: async (r: TextSaved) => {
        void indexText(path, { reindexing: r.reindexing })
        // The view the editor gives way to is of the file as saved.
        const f = await api.file(path).catch(() => null)
        if (f && open.current.path === path) setFile(f)
      },
      onCopied: (r: TextSaved) => { void indexText(r.path, { created: true, reindexing: r.reindexing }); onOpen?.(r.path) },
    }
    if (editing.kind === 'table') return <TableEditor key={`${path}:table`} open={editing} outside={outside} {...done} onAsText={() => void edit(path, 'text')} />
    return (
      <TextEditor
        key={`${path}:text`}
        open={editing}
        outside={outside}
        {...done}
        other={DELIMITED_SUFFIXES.includes(suffixOf(path)) ? { label: 'Edit as table', title: 'Edit this file as a table', open: () => void edit(path, 'table') } : undefined}
      />
    )
  }
  // A folder opened by link (the chat's "Open the N files written") is
  // shown in the tree; the viewer says so rather than failing.
  if (error && /is a directory/i.test(error)) {
    return (
      <div className="viewer empty">
        <EmptyState
          variant="bare"
          title={shown(path)}
          description="A folder. Its files are listed in the tree; pick one to open it."
        />
      </div>
    )
  }
  if (error) {
    return (
      <div className="viewer">
        <Callout tone="error" title="Cannot open this file" className="viewer-callout">
          <p className="viewer-callout-path">{shown(path)}</p>
          <p>{error}</p>
          {missing && <p>It may have been moved, renamed, or deleted since this link was made.</p>}
          {sourceFolder?.set && (
            <p>
              {/* A button: the app takes clicks on #view= links before a handler here would run. */}
              <Button variant="secondary" size="sm" title="Settings, Indexing, Libraries" onClick={() => openLibraryRow(sourceFolder.library)}>Open the library's card</Button>
            </p>
          )}
        </Callout>
      </div>
    )
  }
  if (gone) {
    return (
      <div className="viewer">
        <Callout tone="warning" title="This file was moved or deleted" className="viewer-callout">
          <p className="viewer-callout-path">{shown(path)}</p>
          <p>It is no longer in the library under this name.</p>
        </Callout>
      </div>
    )
  }
  if (!file) return <div className="viewer"><div className="muted pad"><Loader inline size={16} label={`Loading ${shown(path)}…`} /></div></div>

  const suffix = suffixOf(path)
  const isMarkdown = suffix === '.md'
  const isHtml = /\.html?$/i.test(path)
  const isImage = file.kind === 'image'
  const isModel = file.kind === 'model'
  const isPdf = suffix === '.pdf'
  const isOffice = OFFICE_SUFFIXES.includes(suffix)
  const isGrid = GRID_SUFFIXES.includes(suffix) && !sheetPrint && !gridFailed
  const isText = file.kind === 'text'
  const isJson = JSON_SUFFIXES.includes(suffix)
  const isYaml = YAML_SUFFIXES.includes(suffix)
  const isStructured = (isJson || isYaml) && isText
  const isDelimited = DELIMITED_SUFFIXES.includes(suffix) && isText && file.content != null
  // A YAML file with a jobs map is a platform workflow, and the DAG is the
  // reading of it people actually want. The heuristic only decides whether
  // the tab appears; the server's parse is the authority on the content.
  const isWorkflowYaml = isYaml && isText && /^jobs:/m.test(file?.content ?? '')
  // Whether extracted text is Markdown is the server's to know: the same
  // PDF is downmark Markdown on a host with the native binary and
  // pdftotext's column-aligned text without it, and rendering that as
  // Markdown turns its columns into code blocks and reflows its rows.
  const extractedMarkdown = file.source === 'extracted' && file.format === 'markdown'

  // The version the previews' addresses carry (see fresh).
  const version = fresh?.mtime === file.mtime ? fresh.at : file.mtime
  const editLocked = readOnly ?? (file.size > TEXT_MAX ? `${TEXT_TOO_LARGE} Download it to change it.` : null)
  const canEdit = !!onOpen && isText && file.source === 'raw'
  // A Markdown file's task list boxes are ticked where it may be edited.
  const canTick = canEdit && !editLocked

  /** A task list box ticked or unticked: that one line of the file changes,
   *  saved as an edit is, over the version shown. */
  const tickTask = async (at: TaskAt, done: boolean): Promise<boolean> => {
    if (ticking.current) return false
    ticking.current = true
    setTickBusy(true)
    setTickError('')
    const changed = 'This file changed after it was shown, so nothing was saved. It is shown as it is now.'
    const bare = (t: string) => t.startsWith('\ufeff') ? t.slice(1) : t
    try {
      const t = await api.textFile(path)
      const was = bare(file.content ?? '')
      const now = bare(t.content)
      if (file.truncated ? !now.startsWith(was) : now !== was) {
        await recheck(true, true)
        setTickError(changed)
        return false
      }
      const next = toggleTask(t.content, at.line, at.column, done)
      if (next === null) { setTickError('That box is not in the file as it was shown, so nothing was saved.'); return false }
      const r = await api.saveText(path, next, t.version)
      void indexText(path, { reindexing: r.reindexing })
      const f = await api.file(path).catch(() => null)
      if (f && open.current.path === path) setFile(f)
      return true
    } catch (e) {
      if (e instanceof TextConflict) {
        await recheck(true, true)
        setTickError(changed)
      } else setTickError(String((e as Error).message ?? e))
      return false
    } finally {
      ticking.current = false
      setTickBusy(false)
    }
  }

  // A failed delete replaces the view with the error, as a failed open does.
  const doDelete = async () => {
    try {
      const r = await api.deleteFile(path)
      onDeleted(path)
      if (r.job && typeof r.job.id === 'number') void watchDeleted(path, r.job)
    } catch (e) {
      // Gone already: an earlier Delete, answered too late for, took it.
      if (statusOf(e) === 404) { onDeleted(path); return }
      setError(String((e as Error).message ?? e))
    }
  }

  const stale = file.content == null ? null : staleIndexedText(file, canSync)
  const indexedView = file.content == null
    ? <>
        {isOffice && pagesWhy(previewGone) && <p className="muted pad preview-gone-note">{pagesWhy(previewGone)}</p>}
        <p className="muted pad">{noIndexedText(file, isImage, canSync)}</p>
      </>
    : (
      <div className="viewer-body">
        {previewGone !== null && isOffice && (
          <p className="muted preview-gone-note">{pagesWhy(previewGone) ? `${pagesWhy(previewGone)} This is its indexed text.` : 'A preview of this file needs LibreOffice, so this is its indexed text.'}</p>
        )}
        {stale && <p className="muted index-stale" role="status">{stale}</p>}
        <Callout tone="warning" size="sm" className="index-note">{indexedTextNote(file)}</Callout>
        {file.pagesNotRead && <p className="muted pages-not-read" role="status">{file.pagesNotRead.said}</p>}
        {/\.pdf$/i.test(file.path) && <PagesRead key={path} path={path} onEnded={() => void recheck(true)} />}
        {(isMarkdown || extractedMarkdown) && file.content.length <= MARKDOWN_FORMAT_MAX
          ? <div className="md-body"><MathMarkdown key={file.content}>{file.content}</MathMarkdown></div>
          : <pre className="text-body">{file.content}</pre>}
        {file.truncated && <p className="muted">Preview truncated; use Download for the full file.</p>}
      </div>
    )

  const sourceView = (
    <div className="viewer-body">
      <pre className="text-body">{file.content ?? ''}</pre>
      {file.truncated && <p className="muted">Truncated; use Download for the full file.</p>}
    </div>
  )

  const treeView = <DataTree text={file.content ?? ''} format={isYaml ? 'yaml' : 'json'} />

  const previewView = isStructured ? treeView : isDelimited ? (
    <CsvTable text={file.content ?? ''} suffix={suffix} truncated={file.truncated} editable={canEdit && !editLocked} />
  ) : isHtml ? (
    // Keyed by the file's version, so a page rewritten in place is read again.
    <iframe
      key={`${path}@${version}@${file.size}`}
      sandbox="allow-scripts allow-modals"
      src={withLibrary(`/api/kb/html?path=${encodeURIComponent(path)}&v=${version}`)}
      title={shown(path)}
      className="html-preview-frame"
    />
  ) : isModel ? (
    <PartBoundary><Suspense fallback={<div className="muted pad"><Loader inline size={16} label="Loading the 3D viewer…" /></div>}><ModelViewer key={`${path}@${version}`} path={path} /></Suspense></PartBoundary>
  ) : isImage ? (
    <ZoomView zooming={zooming} label="Image" className="image-zoom">
      {fit => <ZoomImage src={api.rawUrl(path, version)} alt={path} fit={fit} zoom={zoom} onError={() => { void recheck() }} />}
    </ZoomView>
  ) : isGrid ? (
    <SheetWorkbook
      key={`${path}@${version}@${file.size}`}
      path={path}
      version={version}
      onFail={why => { void recheck().then(state => { if (state === 'same') setGridFailed(why || 'The workbook could not be read.') }) }}
      tools={printGone
        ? <span className="muted sg-note" role="status">{printGone}</span>
        : <Button variant="secondary" size="sm" onClick={() => setSheetPrint(true)} title="The workbook as LibreOffice prints it, page by page, with its charts">Print view</Button>}
    />
  ) : isPdf || isOffice ? (
    // Keyed by the file and its version: kept across files, the first
    // render of the next one used the last one's page count, asked for
    // pages it does not have, and their errors sent it to the fallback;
    // a file rewritten in place starts over with its new pages.
    <>
    {GRID_SUFFIXES.includes(suffix) && (
      <div className="sheet-print-bar">
        <span className="muted">{gridFailed ? `The grid could not read this workbook (${gridFailed}), so this is its print view.` : 'Print view: the workbook as LibreOffice prints it.'}</span>
        {!gridFailed && <Button variant="secondary" size="sm" onClick={() => setSheetPrint(false)}>Grid</Button>}
      </div>
    )}
    <PagedPreview
      key={`${path}@${version}@${file.size}`}
      path={path}
      version={version}
      office={isOffice}
      noOutline={GRID_SUFFIXES.includes(suffix) && !gridFailed}
      markdown={extractedMarkdown}
      recheck={recheck}
      zooming={zooming}
      onUnavailable={why => {
        // A workbook's print view needs LibreOffice: without it, back to
        // the grid, which does not.
        if (GRID_SUFFIXES.includes(suffix) && !gridFailed) { setSheetPrint(false); setPrintGone(why || 'Print view needs LibreOffice, which this Studio does not have.'); return }
        void recheck().then(state => { if (state === 'same') { setPreviewGone(why); setTab('indexed') } })
      }}
    />
    </>
  ) : isText ? (
    <div className="viewer-body">
      {/* Streamdown keeps a heading whose place in the text is as it was, whatever it says now. */}
      {isMarkdown && tickError && <Callout tone="error" size="sm" className="md-task-error" onDismiss={() => setTickError('')}>{tickError}</Callout>}
      {isMarkdown
        ? <div className="md-body">{canTick
          ? <TaskMarkdown key={file.content} text={file.content ?? ''} busy={tickBusy} onTick={tickTask} />
          : <MathMarkdown key={file.content}>{file.content ?? ''}</MathMarkdown>}</div>
        : <pre className="text-body">{file.content ?? ''}</pre>}
      {file.truncated && <p className="muted">Preview truncated; use Download for the full file.</p>}
    </div>
  ) : (
    <p className="muted pad">No inline preview for this file type; use Download.</p>
  )

  // A file's tabs are the representations it actually has: a rendered
  // preview where one exists, the bytes as written, and the text the
  // index holds for formats whose text is extracted rather than read.
  const previewLabel = isStructured ? 'Tree' : isDelimited ? 'Table' : isMarkdown ? 'Rendered' : isHtml ? 'Page' : isPdf ? 'Pages' : isOffice ? officeLabel(suffix) : 'Preview'
  const views: { key: Tab; label: string; node: ReactElement }[] = []
  if (isWorkflowYaml) {
    // First, so a workflow file opens on its DAG rather than on the tree.
    views.push({ key: 'workflow', label: 'Workflow', node: <div className="workflow-tab-body"><DagViewer path={path} inLibrary /></div> })
  }
  const hasRendered = isStructured || isDelimited || isMarkdown || isHtml || isImage || ((isPdf || isOffice) && previewGone === null) || isModel
  if (hasRendered) views.push({ key: 'preview', label: previewLabel, node: previewView })
  if (isText) views.push({ key: 'source', label: hasRendered ? 'Source' : 'Text', node: sourceView })
  if (!isText && (isImage || isPdf || isOffice || isModel)) {
    views.push({ key: 'indexed', label: 'Indexed text', node: indexedView })
  }
  const active = views.some(v => v.key === tab) ? tab : (views[0]?.key ?? 'preview')
  // A CSV or TSV file is edited as a table from its Table tab, as text from Source.
  const asTable = isDelimited && active === 'preview'

  return (
    <div className="viewer">
      <div className="viewer-head" ref={headRef}>
        <span className="viewer-path">
          {shown(file.path)}
          {(tags.own.length > 0 || tags.inherited.length > 0) && (
            <span className="viewer-tags">
              {tags.own.map(t => <span key={t} className="tag-pill on small">{t}</span>)}
              {tags.inherited.map(t => <span key={t} className="tag-pill inherited small" title="inherited from a parent directory">{t}</span>)}
            </span>
          )}
        </span>
        <span className="viewer-meta">
          <span>{new Date(file.mtime * 1000).toISOString().slice(0, 10)}</span>
          <IconButton variant="secondary" size="sm" icon={<RefreshIcon />} label="Reload" className={reloading ? "viewer-reloading" : undefined} aria-busy={reloading} disabled={reloading} onClick={reload} />
          {zoomShown && (
            <span className="zoom-controls" role="group" aria-label="Zoom">
              <IconButton variant="secondary" size="sm" icon={<ZoomOutIcon />} label="Zoom out" disabled={zoom <= ZOOM_MIN + 0.001} onClick={() => zoomControl.current?.zoomTo(stepZoom(zoom, -1))} />
              <Button variant="ghost" size="sm" className="zoom-level" onClick={() => zoomControl.current?.zoomTo(1)} title="Fit to the width of the pane">{Math.round(zoom * 100)}%</Button>
              <IconButton variant="secondary" size="sm" icon={<ZoomInIcon />} label="Zoom in" disabled={zoom >= ZOOM_MAX - 0.001} onClick={() => zoomControl.current?.zoomTo(stepZoom(zoom, 1))} />
            </span>
          )}
          {canEdit && (editLocked
            ? <LockedButton reason={editLocked}>Edit</LockedButton>
            : asTable
              ? <Button variant="secondary" size="sm" loading={opening} onClick={() => void edit(path, 'table')} title="Edit this table. Edit as text is in the editor.">Edit</Button>
              : <Button variant="secondary" size="sm" loading={opening} onClick={() => void edit(path)} title="Edit this file's text">Edit</Button>)}
          <Button variant="secondary" size="sm" onClick={() => setFindOpen(o => !o)} title="Find text in this file">Find</Button>
          <Button variant="secondary" size="sm" title={`${copyLinkLabel(linkBase)}. It opens only for people who can open the file.`} onClick={() => void copyItemLink(itemOf(file.path), linkBase)}>Copy link</Button>
          {labelsLocked
            ? <LockedButton reason={labelsLocked}>Labels</LockedButton>
            : (
              <TagMenu
                paths={[file.path]}
                trigger={<Button variant="secondary" size="sm">Labels</Button>}
                align="end"
              />
            )}
          {isHtml && (
            // Opens the page in a tab of its own, which opens the print
            // dialog (Save as PDF among its destinations).
            <Button variant="secondary" size="sm" href={withLibrary(`/api/kb/html?path=${encodeURIComponent(path)}&print=1`)} target="_blank" rel="noopener" reloadDocument title="Open the page in a new tab and print it, or save it as a PDF">Print</Button>
          )}
          <Button variant="primary" size="sm" loading={downloading} onClick={() => {
            setDownloading(true)
            void saveChecked(api.downloadUrl(file.path), file.path.split('/').pop() || 'download', { copyWithTransfers: onCopyWithTransfers })
              .finally(() => setDownloading(false))
          }}>Download</Button>
          {readOnly
            ? (
              <LockedButton reason={readOnly} variant="outline">Delete</LockedButton>
            )
            : <Button variant="outline" size="sm" onClick={() => setConfirming(true)}>Delete</Button>}
          <ConfirmModal
            open={confirming}
            onClose={() => setConfirming(false)}
            title="Delete this file?"
            description={shown(file.path)}
            confirmLabel="Delete"
            destructive
            onConfirm={doDelete}
          />
        </span>
      </div>
      <TextNote path={path} />
      {editError && <Callout tone="error" size="sm" title="This file cannot be edited here" className="text-editor-error" onDismiss={() => setEditError('')}>{editError}</Callout>}
      {/* The find bar and the body sit inside the tabs, so the shown view is
          the tab's panel. A file with one view shows no tab row. */}
      <Tabs
        label="File views"
        items={views.map(v => ({ value: v.key, label: v.label }))}
        value={active}
        onValueChange={setTab}
        className="file-tabs"
      >
        {(findOpen || findText) && (
          <div className="find-bar">
            <input
              value={findText}
              autoFocus
              placeholder="Find in this file"
              onChange={e => { setFindText(e.target.value); setHitIdx(0) }}
              onKeyDown={e => {
                if (e.key === 'Enter' && hitCount) setHitIdx(i => e.shiftKey ? (i - 1 + hitCount) % hitCount : (i + 1) % hitCount)
                if (e.key === 'Escape') { setFindOpen(false); setFindText('') }
              }}
            />
            <span className="find-count muted">
              {hitCount
                ? `${Math.min(hitIdx, hitCount - 1) + 1} of ${hitCount}`
                : (isGrid || isDelimited) && active === 'preview'
                  ? findText ? 'Use Filter rows in the grid to find rows holding text' : ''
                  : (isPdf || isOffice || isImage) && active === 'preview' && file.content != null
                  ? <>Pages are images; <Button variant="ghost" size="sm" onClick={() => setTab('indexed')}>show matches in the indexed text</Button></>
                  : findText ? 'No matches' : ''}
            </span>
            <Button variant="secondary" size="sm" disabled={!hitCount} onClick={() => setHitIdx(i => (i - 1 + hitCount) % hitCount)}>Previous</Button>
            <Button variant="secondary" size="sm" disabled={!hitCount} onClick={() => setHitIdx(i => (i + 1) % hitCount)}>Next</Button>
            <Button variant="secondary" size="sm" onClick={() => { setFindOpen(false); setFindText('') }}>Close</Button>
          </div>
        )}
        <div ref={bodyRef} className="viewer-find-scope">
          <TabPanel value={active}>{views.find(v => v.key === active)?.node ?? previewView}</TabPanel>
        </div>
      </Tabs>
    </div>
  )
}
