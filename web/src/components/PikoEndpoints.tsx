import { useCallback, useEffect, useMemo, useState } from 'react'
import { Button, Callout, Input } from '@parallelworks/ui'
import { type ContextSize, parseSize, setByHand, shortSaid, sizeCell, suggestedSize, tokensSaid, whoSaid } from '../pwcode/contextSizes'
import { useEndpointModels } from '../pwcode/endpoints'
import { PIKO_OFFER_EVENT, type PikoOffer } from '../pwcode/pikoOffer'
import { useNewChatModel } from '../pwcode/useNewChatModel'

/** An entry of piko's list (GET /api/piko/endpoints), never its key. */
interface Entry {
  name: string
  host: string
  models?: string[]
  ours?: boolean
  sizes?: Record<string, ContextSize>
  /** Every model the entry's modelOverrides names in piko's file. */
  overrides?: string[]
}

/** Said under a size the person set: piko reads a model's size as a chat
 *  starts on it (its session's model metadata), so one open now keeps the
 *  size it began with. */
export const NEW_CHAT_HAS_IT = 'Saved. A new chat on this model has it; a chat open now keeps the size it started with.'

/** Where a size goes for an entry made in a terminal. */
export const SET_IN_FILE = "Set a model's size in piko's file, inference-servers.json: under this entry's modelOverrides, the model's id, then contextWindow."

async function readEntries(): Promise<Entry[] | null> {
  try {
    const r = await fetch('/api/piko/endpoints', { cache: 'no-store' })
    if (!r.ok) return null
    const d = (await r.json()) as { endpoints?: Entry[] }
    return d.endpoints ?? []
  } catch { return null }
}

/** An entry with more models than this shows the ones set by hand and the
 *  chat's own first, up to this many, with a filter and "Show all". */
export const MANY_MODELS = 10

/**
 * Settings, piko: the endpoints of piko's list under "Models and sign-ins",
 * each model a row with its context size and who set it. Where the endpoint
 * gives none, it says so and what piko uses then; for an entry the Studio
 * made, a field sets one, with the size published for the model's family
 * offered as a press. An entry made in a terminal shows what the person set
 * in piko's file, and the Studio changes nothing in it.
 */
export function PikoEndpoints(_props: { offer: PikoOffer }) {
  const [entries, setEntries] = useState<Entry[] | null>(null)
  const { models, entries: notes } = useEndpointModels()
  const chatModel = useNewChatModel(null).model
  const reload = useCallback(() => { void readEntries().then(setEntries) }, [])
  useEffect(() => {
    reload()
    window.addEventListener(PIKO_OFFER_EVENT, reload)
    return () => window.removeEventListener(PIKO_OFFER_EVENT, reload)
  }, [reload])
  if (!entries?.length) return null
  return (
    <div className="piko-endpoints" data-testid="piko-endpoints">
      {entries.map(e => {
        const ids = new Set<string>([...(e.models ?? []), ...Object.keys(e.sizes ?? {})])
        const listed = new Set<string>(e.models ?? [])
        for (const m of models) if (m.endpoint === e.name) { ids.add(m.model); listed.add(m.model) }
        // Said only where the endpoint's list is known: fixed in the entry,
        // or read from it just now.
        const known = !!e.models?.length || !!notes?.some(n => n.endpoint === e.name && n.read)
        const unlisted = known ? (e.overrides ?? []).filter(id => !listed.has(id)) : []
        return <EntrySizes key={e.name} entry={e} ids={[...ids].sort()} unlisted={unlisted} chatModel={chatModel} onSaved={setEntries} />
      })}
    </div>
  )
}

function EntrySizes({ entry, ids, unlisted, chatModel, onSaved }: { entry: Entry; ids: string[]; unlisted: string[]; chatModel: string; onSaved: (list: Entry[]) => void }) {
  const [said, setSaid] = useState('')
  const [filter, setFilter] = useState('')
  const [all, setAll] = useState(false)
  const many = ids.length > MANY_MODELS
  // Set by hand, and the model a new chat goes to, come first.
  const ordered = useMemo(() => {
    const first = (id: string) => setByHand(entry.sizes?.[id]) || chatModel === `inference-server/${entry.name}/${id}`
    return [...ids.filter(first), ...ids.filter(id => !first(id))]
  }, [ids, entry, chatModel])
  const wanted = filter.trim().toLowerCase()
  const shown = !many ? ids : wanted ? ordered.filter(id => id.toLowerCase().includes(wanted)) : all ? ordered : ordered.slice(0, MANY_MODELS)
  return (
    <section className="piko-entry" data-testid="piko-entry" data-entry={entry.name}>
      <h3>{entry.name} <span className="muted">at <code>{entry.host}</code>{entry.ours ? ', given to piko by the Studio' : ', made in a terminal'}</span></h3>
      {many && (
        <div className="piko-sizes-find">
          <Input label={`Find a model of ${entry.name}`} value={filter} onChange={ev => setFilter(ev.target.value)} autoComplete="off" placeholder="Model name" />
          <span className="muted" data-testid="piko-sizes-count">{wanted ? `${shown.length} of ${ids.length} models` : all ? `All ${ids.length} models` : `${shown.length} of ${ids.length} models`}</span>
          {!wanted && (
            <Button size="sm" variant="secondary" onClick={() => setAll(a => !a)}>{all ? 'Show fewer' : `Show all ${ids.length}`}</Button>
          )}
        </div>
      )}
      {ids.length === 0
        ? <p className="muted">Its models are not read yet.</p>
        : (
          <table className="piko-sizes">
            <thead>
              <tr><th scope="col">Model</th><th scope="col">Context size</th><th scope="col">Set by</th><th scope="col"><span className="sr-only">Change</span></th></tr>
            </thead>
            <tbody>
              {shown.map(id => (
                <ModelSize key={id} entry={entry} model={id} size={entry.sizes?.[id]}
                  onSaved={list => { onSaved(list); setSaid(NEW_CHAT_HAS_IT) }} />
              ))}
            </tbody>
          </table>
        )}
      {said && <p className="muted" role="status" data-testid="piko-size-saved">{said}</p>}
      {!entry.ours && ids.some(id => !entry.sizes?.[id]) && <p className="muted">{SET_IN_FILE}</p>}
      {unlisted.map(id => (
        <p key={id} className="muted" data-testid="piko-override-unlisted">piko's file has settings for <code>{id}</code>, which this endpoint does not list.</p>
      ))}
    </section>
  )
}

function ModelSize({ entry, model, size, onSaved }: { entry: Entry; model: string; size: ContextSize | undefined; onSaved: (list: Entry[]) => void }) {
  const [open, setOpen] = useState(false)
  const [text, setText] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const suggestion = suggestedSize(model)

  const save = async (tokens: number) => {
    setBusy(true)
    setError('')
    try {
      const r = await fetch(`/api/piko/endpoints/${encodeURIComponent(entry.name)}/sizes`, {
        method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ model, tokens }),
      })
      const d = await r.json().catch(() => ({})) as { endpoints?: Entry[]; error?: string }
      if (!r.ok) { setError(d.error || `The size was not saved (${r.status}).`); return }
      setOpen(false)
      setText('')
      onSaved(d.endpoints ?? [])
    } catch {
      setError('The Studio did not answer; the size was not saved.')
    } finally { setBusy(false) }
  }
  const typed = parseSize(text)
  const cell = sizeCell(size)
  const who = whoSaid(size)

  return (
    <>
      <tr data-testid="piko-size" data-model={model}>
        <td className="piko-size-model"><code>{model}</code></td>
        <td className="piko-size-tokens" data-label="Context size" data-testid="piko-size-tokens">
          {cell.said}{cell.note && <span className="muted">, {cell.note}</span>}
        </td>
        <td data-label="Set by" data-testid="piko-size-by" className={who ? 'piko-size-by' : 'piko-size-by piko-size-nobody'}>{who}</td>
        <td className="piko-size-change">
          {entry.ours && !open && (
            <>
              <Button size="sm" variant="secondary" aria-label={`Set size of ${model}`} onClick={() => { setOpen(true); setText(size ? String(size.tokens) : '') }}>Set size</Button>
              {!size && suggestion && (
                <Button size="sm" variant="secondary" disabled={busy} data-testid="piko-size-suggested" title={`The size published for ${suggestion.family}; your endpoint may serve it with less.`}
                  onClick={() => void save(suggestion.tokens)}>
                  Use {suggestion.family}&apos;s {shortSaid(suggestion.tokens)}
                </Button>
              )}
              {size?.by === 'you' && <Button size="sm" variant="secondary" disabled={busy} aria-label={`Clear size of ${model}`} onClick={() => void save(0)}>Clear</Button>}
            </>
          )}
        </td>
      </tr>
      {(open || error) && (
        <tr className="piko-size-more">
          <td colSpan={4}>
            {open && (
              <form className="piko-size-form" onSubmit={ev => { ev.preventDefault(); if (typed) void save(typed) }}>
                <Input label={`Context size of ${model}, in tokens`} mono inputMode="numeric" autoComplete="off" value={text} autoFocus
                  onChange={ev => setText(ev.target.value)} placeholder="1000000"
                  hint={typed ? tokensSaid(typed) : 'A number, or 128k or 1M.'} />
                <Button size="sm" type="submit" disabled={busy || !typed}>Save</Button>
                <Button size="sm" variant="secondary" type="button" onClick={() => { setOpen(false); setError('') }}>Cancel</Button>
              </form>
            )}
            {error && <Callout tone="error">{error}</Callout>}
          </td>
        </tr>
      )}
    </>
  )
}
