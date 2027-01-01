import { useEffect, useState } from 'react'
import { NumberEntry, useUnreadableNumbers } from '../numberEntry'
import {
  ActionMenu, Button, Callout, CopyButton, ExternalLink, Field, Input, Loader, Modal, SegmentedControl, Select, type SelectItem, StatusLabel, Switch, Table,
  useConfirm,
} from '@parallelworks/ui'
import { MoreIcon } from '@parallelworks/ui/icons'
import { api, type IndexSettings, type IndexSettingsInfo, type InstallItem, type MemoryInfo, type ReadersReport } from '../api'
import { useIndexStatus } from '../indexActivity'
import { aiOn, useAppConfig } from '../config'
import { DeleteIndexDialog, IndexControls, IndexJobView, IndexLogButton, IndexScanView, LastBuild, useIndexControls } from './IndexActivity'
import { FolderBrowser, errText, waitForRestart } from './PrimaryFolder'
import { IndexDepthControl } from './IndexDepth'
import { IndexGroup } from './IndexGroup'
import { AllLeaveOut } from './LeaveOut'
import { StudioUnderHome } from './StudioUnderHome'
import { libraryNames } from '../libraryNames'
import { leavePage } from '../unsaved'
import { askTerminalsEnd } from '../terminalsEnd'

const MEANING_SPEED_OPTIONS = [{ value: 'standard', label: 'Standard' }, { value: 'faster', label: 'Faster' }]
const MEANING_SPEED_HELP: Record<IndexSettings['meaningSpeed'], string> = {
  standard: 'Embeds the first 256 tokens of each passage, about 800 characters. The best ranking.',
  faster: 'Embeds the first 128 tokens of each passage, in well under half the time, with slightly lower ranking. Changing it embeds each index again, once, in the background. Libraries built here follow it too.',
}

/** The embedding-model choices: the Studio's own model, the endpoint's
 *  models, and a stored one the endpoint no longer offers. */
function embedItems(current: string | undefined, models: string[]): SelectItem<string>[] {
  const items: SelectItem<string>[] = [{ value: '', label: 'The Studio\'s own model (MiniLM, offline)' }]
  for (const m of models) items.push({ value: m, label: m })
  if (current && !models.includes(current)) items.push({ value: current, label: `${current} (no longer offered)` })
  return items
}

/** What the embedding-model picker's note says for each source. */
function embedHelp(source: string | undefined, count: number): string {
  if (source === 'stored') return `One of the ${count} model${count === 1 ? '' : 's'} offered by the endpoint set up under Embedding model. Built libraries follow this choice.`
  if (source === 'env') return `One of the ${count} model${count === 1 ? '' : 's'} in the Studio's environment. Set up an endpoint under Embedding model to choose from it here.`
  return 'The Studio\'s own model, unless you set up an embedding endpoint under Embedding model.'
}

/**
 * Settings, Indexing: how the main folder's index is built and where it is
 * kept, in two parts for two tabs. IndexBuildSettings (Building)
 * holds the threads every phase uses, the main folder's depth (names, text,
 * OCR, meaning on documents or on all files), how documents are read (the
 * PDF fallback, LibreOffice for older Office files, image descriptions when
 * AI features are on), the speed of search by meaning, and the readers this
 * computer has. IndexStorageSettings (Storage and logs) holds where the index
 * is kept. Each setting saves as it changes; a new depth or speed is applied
 * by the sync, over the files already indexed (indexing.ts), and the readers
 * apply to files read from then on. The vision model is chosen under AI
 * features; this says which one describes images.
 */

const PDF_READERS: SelectItem<IndexSettings['pdfReader']>[] = [
  { value: 'auto', label: 'pdftotext where installed, then pypdf' },
  { value: 'pdftotext', label: 'pdftotext only' },
  { value: 'pypdf', label: 'pypdf only' },
]

/** The indexing settings as the server has them, read once per part shown. */
function useIndexSettingsInfo() {
  const [info, setInfo] = useState<IndexSettingsInfo | null>(null)
  const [error, setError] = useState('')
  const load = () => api.indexSettings().then(i => {
    // A server without these routes (an older one) answers something else.
    if (!i?.settings || !i.readers || !i.location) throw new Error('This server does not offer indexing settings.')
    setInfo(i); setError('')
  }).catch(e => setError(errText(e)))
  useEffect(() => { void load() }, [])
  return { info, setInfo, error, setError, load }
}

export function IndexBuildSettings({ visionModel = '', deploymentCred = null }: {
  /** The vision model chosen under AI features, as the General form has it. */
  visionModel?: string
  /** Whether the deployment has a credential of its own for background calls. */
  deploymentCred?: boolean | null
}) {
  const { info, setInfo, error, setError } = useIndexSettingsInfo()
  // Image descriptions need a model, so they show only with AI features on,
  // as the app has it now: switching AI features on shows them at once.
  const cfg = useAppConfig()
  const [saving, setSaving] = useState<string | null>(null)
  const [threads, setThreads] = useState<number | null>(null)
  // Threads holding text it can't read: kept as typed, and Save waits.
  const unreadable = useUnreadableNumbers()
  const status = useIndexStatus()
  const controls = useIndexControls()
  // The threads box starts from what was read, once; a save keeps what was typed.
  const loaded = info !== null
  useEffect(() => { if (info) setThreads(info.settings.threads) }, [loaded]) // eslint-disable-line react-hooks/exhaustive-deps

  const save = async (patch: Partial<IndexSettings>, key: string) => {
    if (!info) return
    setSaving(key)
    setError('')
    try {
      const r = await api.saveIndexSettings(patch)
      setInfo({ ...info, settings: r.settings, threads: r.threads, readers: r.readers })
    } catch (e) { setError(errText(e)) } finally { setSaving(null) }
  }

  if (!info) {
    return (
      <>
        <h2 className="ix-h2">How the index is built</h2>
        {error ? <Callout tone="error">{error}</Callout> : <Loader inline size={16} label="Loading…" />}
      </>
    )
  }
  const vision = visionModel || info.ai?.visionModel || ''
  const s = info.settings
  const reader = (name: string) => info.readers.extractors.find(x => x.name === name)
  const soffice = reader('LibreOffice')
  const tesseract = reader('tesseract')
  const running = !!status?.running
  // On a shared Studio the main folder is read only for everyone but its
  // administrators, and so is how it is indexed: the settings show, unchanged.
  // The main library by its name, as the switcher and every other page call it.
  const main = libraryNames(cfg).main
  const locked = cfg.libraries?.find(l => l.primary)?.readOnlyWhy
    ? `On a Studio with sign-in, ${main} is indexed as its administrators set it.`
    : null

  return (
    <>
      <p className="muted view-sub">
        Index of {main}. Each setting here saves as you change it. The readers apply to files read from
        then on; Update index reads everything again.
      </p>
      {error && <Callout tone="error">{error}</Callout>}
      {info.unread && <Callout tone="warning">{info.unread}</Callout>}
      {locked && <Callout tone="info">{locked}</Callout>}

      <div className="ix-cards">
        <IndexGroup title="How the index is built" help="The run going on now, or how the last one went, and the workers each phase uses."
          actions={(
            <>
              <IndexControls part="primary" canDelete={info.single} canBuild={info.single} folder={info.location.folder} />
              {/* Delete index, as on the main folder's card: behind More, and it asks first. */}
              {info.single && (
                <ActionMenu label={`More actions for the index of ${main}`} align="end"
                  items={[{ label: 'Delete index', description: 'The files in the folder are not touched', destructive: true,
                    disabled: !status?.indexed || running, disabledReason: !status?.indexed ? 'There is no index to delete.' : 'Wait for indexing to finish, or stop it.',
                    onClick: () => controls.setConfirming(true) }]}>
                  <MoreIcon />
                </ActionMenu>
              )}
            </>
          )}>
          <section className="ix-section" aria-label="Now">
            {status?.job
              ? <IndexJobView job={status.job} onStop={() => void controls.stop()} stopping={controls.busy === 'stop'} />
              : status?.scan ? <IndexScanView scan={status.scan} />
              : <><LastBuild status={status} /><div className="ix-actions"><IndexLogButton /></div></>}
            <DeleteIndexDialog controls={controls} folder={info.location.folder} />
          </section>
          <Field label="Threads"
            description={`Each phase runs this many workers at once. Empty uses one per processor core: ${info.cpus} here.`}>
            <div className="ix-threads">
            <div className="ix-inline">
              <NumberEntry min={1} max={256} placeholder={String(info.cpus)} aria-label="Threads" disabled={!!locked} entry={unreadable} name="Threads" value={threads ?? undefined} set={setThreads} />
              <Button variant="secondary" loading={saving === 'threads'} disabled={!!locked || threads === s.threads || unreadable.names.size > 0}
                onClick={() => void save({ threads }, 'threads')}>Save</Button>
            </div>
            {unreadable.names.size > 0 && <div role="status"><StatusLabel variant="error">Threads is not a number as typed.</StatusLabel></div>}
            </div>
          </Field>
          <MemoryLimitField />
        </IndexGroup>

        <IndexGroup title="What is read from files" help={`How deep ${main} is indexed, and how documents, images and meaning are read.`}>
          <div>
            <IndexDepthControl label={`Index depth of ${main}`} value={s.depth} ocr={tesseract?.available ?? null}
              disabled={!!locked || (saving !== null && saving !== 'depth')} onChange={v => void save({ depth: v }, 'depth')} />
            <p className="ix-note">
              A new depth is applied in the background at once, to the files already indexed (with the background sync paused,
              at Sync now). Search by name works as soon as the names are in; text and meaning follow. Each other library has
              its own depth, under <a href="#view=settings:libraries">Libraries</a>.
            </p>
          </div>
          <Field label="PDFs downmark cannot read"
            description={['pdftotext', 'pypdf'].map(n => `${n}: ${reader(n)?.note.replace(/^./, c => c.toLowerCase()) ?? 'unknown'}`).join(' ')}>
            <Select items={PDF_READERS} value={s.pdfReader} disabled={!!locked || !s.documents || saving !== null}
              onValueChange={v => v && void save({ pdfReader: v }, 'pdfReader')} />
          </Field>
          <label className="ix-switch">
            <Switch checked={s.legacyOffice} disabled={!!locked || !s.documents || saving !== null} onCheckedChange={v => void save({ legacyOffice: v }, 'legacyOffice')} />
            <span>
              <span className="ix-switch-label">LibreOffice, for previews and for Office files the built-in readers cannot read</span>
              <span className="muted">{soffice?.note}</span>
            </span>
          </label>
          {(cfg.loaded ? aiOn(cfg) : !!info.ai?.enabled) && (
            <div>
              <label className="ix-switch">
                <Switch checked={s.imageDescriptions} disabled={!!locked || !s.ocr || saving !== null} onCheckedChange={v => void save({ imageDescriptions: v }, 'imageDescriptions')} />
                <span>
                  <span className="ix-switch-label">Describe images with a vision model</span>
                  <span className="muted">At Text + OCR and deeper, each image is sent to the model below, once; the description is searchable.</span>
                </span>
              </label>
              <p className="ix-note ix-indent">
                {vision ? <>Images are described by <code>{vision}</code>, chosen under <a href="#view=settings:ai">AI features</a>.</>
                  : <>No vision model is chosen; choose one under <a href="#view=settings:ai">AI features</a>.</>}
                {vision && deploymentCred === false && ' Descriptions are made during background indexing, with no user present, so they need the deployment credential or the pw CLI login on this computer; there is neither, so images are read by OCR and name only.'}
              </p>
            </div>
          )}
          <Field group label="Speed of search by meaning" className="meaning-level"
            description={MEANING_SPEED_HELP[s.meaningSpeed]}>
            <SegmentedControl options={MEANING_SPEED_OPTIONS} value={s.meaningSpeed} disabled={!!locked || saving !== null || s.meaning === 'off'}
              onValueChange={v => { if (v) void save({ meaningSpeed: v as IndexSettings['meaningSpeed'] }, 'meaningSpeed') }} />
          </Field>
          {info.embed?.preview && (
            <Field label="Embedding model" description={embedHelp(info.embed.source, info.embed.models.length)}>
              <Select items={embedItems(s.embedModel, info.embed.models)} value={s.embedModel ?? ''}
                disabled={!!locked || saving !== null || s.meaning === 'off'}
                onValueChange={v => { if (v !== null) void save({ embedModel: v }, 'embedModel') }} />
            </Field>
          )}
        </IndexGroup>

        <AllLeaveOut main={main} locked={locked} />

        <IndexGroup title="What this computer can read" help="The reader for each kind of file, and the command that installs one this computer lacks.">
          <Table density="compact" wrapperClassName="ix-formats">
            <Table.Header>Files</Table.Header>
            <Table.Header>Read by</Table.Header>
            <Table.Header>Note</Table.Header>
            {info.readers.formats.map(f => (
              <tr key={f.formats}>
                <Table.Item>{f.formats}</Table.Item>
                <Table.Item>{f.readers.length ? f.readers.join(', ') : <span className="lib-no">name only</span>}</Table.Item>
                <Table.Item wrap className="muted">{f.note}</Table.Item>
              </tr>
            ))}
          </Table>
          <ReaderInstalls readers={info.readers} single={info.single} running={running}
            onReaders={r => setInfo(i => (i ? { ...i, readers: r } : i))} onBuild={() => void controls.build()} />
        </IndexGroup>
      </div>
    </>
  )
}

export function IndexStorageSettings() {
  const { info, error, load } = useIndexSettingsInfo()
  const [moving, setMoving] = useState(false)
  const [moveNote, setMoveNote] = useState('')
  const [restarting, setRestarting] = useState(false)
  const status = useIndexStatus()
  const main = libraryNames(useAppConfig()).main

  const move = async (path: string) => {
    setMoveNote('')
    // The move restarts the Studio and reloads the page: text not saved in
    // the Library is asked about first, and keeping it moves nothing.
    if (!(await leavePage())) return
    if (!(await askTerminalsEnd('Moving the index', 'Move'))) return
    try {
      const before = await fetch('/api/version').then(r => r.json()).then((v: { startedAt?: string }) => v.startedAt ?? '').catch(() => '')
      const r = await api.moveIndex(path)
      if (r.restarting) {
        setRestarting(true)
        const back = await waitForRestart(before, 1000, () => true)
        setRestarting(false)
        if (back) { location.reload(); return }
        setMoveNote('The Studio did not come back after the move. Open it again from the app.')
      } else {
        setMoveNote(r.note ?? '')
        setMoving(false)
        await load()
      }
    } catch (e) { setMoveNote(errText(e)) }
  }

  if (!info) {
    return (
      <>
        <h2 className="ix-h2">Where the index is kept</h2>
        {error ? <Callout tone="error">{error}</Callout> : <Loader inline size={16} label="Loading…" />}
      </>
    )
  }
  const running = !!status?.running

  return (
    <>
      <IndexGroup title="Where the index is kept" help={`The index of ${main} and its caches, on this computer.`}>
        <div className="ix-where">
          <p className="ix-path"><code>{info.location.current}</code><CopyButton text={info.location.current} label="the index folder" size="xs" /></p>
          <p className="ix-note">
            Separate from the folder being indexed ({info.location.folder}), whose files are never written to by indexing.
            {info.location.current !== info.location.default && ` The default is ${info.location.default}.`}
          </p>
        </div>
        {info.location.cloudHome && <StudioUnderHome note={info.location.cloudHome} />}
        {info.location.canChange ? (
          <div className="ix-actions">
            <Button variant="secondary" disabled={running} onClick={() => { setMoveNote(''); setMoving(true) }}>Choose another place…</Button>
            {info.location.current !== info.location.default && (
              <Button variant="ghost" disabled={running} onClick={() => void move('')}>Back to the default</Button>
            )}
            {running && <span className="muted">Wait for indexing to finish, or stop it, to move the index.</span>}
          </div>
        ) : <p className="ix-note">Set STUDIO_INDEX_DIR in the Studio&apos;s environment to keep it elsewhere.</p>}
        {moveNote && !moving && <Callout tone="info">{moveNote}</Callout>}
      </IndexGroup>


      <Modal open={moving} onClose={() => { if (!restarting) setMoving(false) }} dismissible={!restarting} size="lg"
        title="Keep the index somewhere else"
        description="The index and its caches move to the folder you choose, and the Studio restarts there. Not inside the folder being indexed."
        footer={<Button variant="secondary" disabled={restarting} onClick={() => setMoving(false)}>Close</Button>}>
        {restarting
          ? <Loader inline size={16} label="Moving the index and restarting…" />
          : (
            <>
              <FolderBrowser start={info.location.current} pickLabel="Keep the index here" onPick={p => void move(p)} />
              {moveNote && <Callout tone="error">{moveNote}</Callout>}
            </>
          )}
      </Modal>
    </>
  )
}

/**
 * Under the readers table: one line per tool this machine lacks, with what
 * it adds and the command that installs it here, to copy and run in a
 * terminal (the Studio never installs anything itself). Check again reads
 * the report afresh; a tool found since is used from the next index update,
 * which can be started at once.
 */
export function ReaderInstalls({ readers, single, running, onReaders, onBuild }: {
  readers: ReadersReport
  single: boolean
  running: boolean
  onReaders: (r: ReadersReport) => void
  onBuild: () => void
}) {
  const [checking, setChecking] = useState(false)
  const [found, setFound] = useState<string[]>([])
  const [error, setError] = useState('')
  const items = readers.install?.items ?? []
  const check = async () => {
    setChecking(true)
    setError('')
    try {
      const before = new Set(items.map(i => i.name))
      const next = await api.extractors(true)
      const still = new Set((next.install?.items ?? []).map(i => i.name))
      setFound([...before].filter(n => !still.has(n)))
      onReaders(next)
    } catch (e) { setError(errText(e)) } finally { setChecking(false) }
  }
  return (
    <div className="ix-installs">
      {items.map(item => <InstallLine key={item.name} item={item} />)}
      {found.length > 0 && (
        <Callout tone="success" className="ix-found"
          action={single && !running ? <Button variant="primary" size="sm" onClick={onBuild}>Update the index now</Button> : undefined}>
          Found {found.join(' and ')}. The next index update uses {found.length > 1 ? 'them' : 'it'}.
        </Callout>
      )}
      {error && <p className="ix-note ix-warn" role="alert">{error}</p>}
      <div className="ix-actions">
        <Button variant="secondary" size="sm" loading={checking} onClick={() => void check()}>Check again</Button>
        {items.length > 0 && <span className="muted ix-note">After installing, Check again.</span>}
      </div>
    </div>
  )
}

function InstallLine({ item }: { item: InstallItem }) {
  return (
    <div className="ix-install">
      <span>{item.adds}</span>
      {item.command ? (
        <span className="ix-install-cmd">
          <code>{item.command}</code>
          <CopyButton text={item.command} label={`the ${item.name} install command`} />
        </span>
      ) : item.link ? (
        <span className="muted">Install <ExternalLink href={item.link}>Homebrew</ExternalLink> first, then install {item.name} with it.</span>
      ) : (
        <span className="muted">Install {item.name} with this computer&apos;s package manager.</span>
      )}
    </div>
  )
}


function sizeText(n: number): string {
  if (n >= 1 << 30) return `${(n / (1 << 30)).toFixed(1)} GiB`
  return `${Math.round(n / (1 << 20))} MiB`
}

const MEMORY_SOURCE: Record<MemoryInfo['limit']['source'], string> = {
  default: 'the default', deployment: 'the deployment', app: 'this setting',
}

/** The Studio's memory limit: everything it starts is kept under it, the
 *  indexing passes stopped first. Administrators change it at once. */
// The Studio's own setting, not the library's: a read-only library does not
// keep its administrators from it.
function MemoryLimitField() {
  const [info, setInfo] = useState<MemoryInfo | null>(null)
  const [value, setValue] = useState('')
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const { confirm, dialog } = useConfirm()
  useEffect(() => {
    let live = true
    const load = () => api.memory().then(i => { if (live) setInfo(i) }).catch(() => {})
    void load()
    const t = setInterval(() => void load(), 5000)
    return () => { live = false; clearInterval(t) }
  }, [])
  useEffect(() => { if (info?.limit && value === '') setValue(info.limit.source === 'app' ? info.limit.of : '') }, [info?.limit.of]) // eslint-disable-line react-hooks/exhaustive-deps
  // A server without the route (an older one) answers something else.
  if (!info?.limit) return null
  const l = info.limit
  const save = async (v: string) => {
    setSaving(true); setError('')
    try { const i = await api.setMemoryLimit(v); setInfo(i); setValue(i.limit.source === 'app' ? i.limit.of : '') } catch (e) { setError(errText(e)) } finally { setSaving(false) }
  }
  const now = l.limit > 0
    ? `${sizeText(l.limit)}${l.of.trim().endsWith('%') && l.total > 0 ? ` (${l.of.trim()} of ${sizeText(l.total)})` : ''}, from ${MEMORY_SOURCE[l.source]}`
    : `None, from ${MEMORY_SOURCE[l.source]}`
  // A server from before canChange lets anyone who sees the field try.
  const mayChange = info.canChange !== false
  const disabled = l.locked || !mayChange
  const last = info.stops?.[0]
  const off = ['off', 'none', '0', 'unlimited'].includes(value.trim().toLowerCase())
  const submit = () => {
    if (!off) { void save(value); return }
    void confirm({
      title: 'Turn the memory limit off?',
      description: 'Nothing then keeps the Studio and what it starts from taking the memory this computer has left, which on a shared node is everyone\'s.',
      confirmLabel: 'Turn it off',
      onConfirm: () => save(value),
    })
  }
  return (
    <Field label="Memory limit"
      description={`The most memory the Studio and everything it starts may hold: a share (50%) or an amount (6G${info.floor ? `, at least ${sizeText(info.floor)}` : ''}), off for none. Empty uses the deployment's. Near it, indexing is slowed or stopped first, then other work. Now: ${now}.`}>
      <div className="ix-inline">
        <Input aria-label="Memory limit" value={value} placeholder={l.source === 'app' ? '' : l.of} disabled={disabled} autoComplete="off"
          onChange={e => setValue(e.target.value)} />
        <Button variant="secondary" aria-label="Save memory limit" loading={saving} disabled={disabled || value.trim() === (l.source === 'app' ? l.of : '')}
          onClick={submit}>Save</Button>
      </div>
      {l.locked && <p className="ix-note">The deployment fixes this limit.</p>}
      {!l.locked && !mayChange && <p className="ix-note">Only an administrator of this Studio can change it.</p>}
      {l.error && <Callout tone="error" size="sm">{l.error}</Callout>}
      {error && <Callout tone="error" size="sm">{error}</Callout>}
      {l.limit > 0 && info.governed && (
        <p className="ix-note">
          The Studio holds {sizeText(info.used.studio)} of it now, the server {sizeText(info.used.server)}.
          {info.used.computerLow && ' This computer is close to running out of memory.'}
          {last && ` Last stopped: ${last.name} (${last.class}, ${sizeText(last.rss)}) at ${new Date(last.at).toLocaleTimeString()}${(info.stops?.length ?? 0) > 1 ? `, ${info.stops.length} in the last hour` : ''}.`}
        </p>
      )}
      {l.limit > 0 && !info.governed && <p className="ix-note">Here only the indexing passes keep to it.</p>}
      {dialog}
    </Field>
  )
}
