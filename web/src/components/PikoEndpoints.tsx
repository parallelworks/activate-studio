import { useCallback, useEffect, useState } from 'react'
import { Button, Callout, Input } from '@parallelworks/ui'
import { type ContextSize, parseSize, shortSaid, sizeSaid, suggestedSize, tokensSaid } from '../pwcode/contextSizes'
import { useEndpointModels } from '../pwcode/endpoints'
import { PIKO_OFFER_EVENT, type PikoOffer } from '../pwcode/pikoOffer'

/** An entry of piko's list (GET /api/piko/endpoints), never its key. */
interface Entry {
  name: string
  host: string
  models?: string[]
  ours?: boolean
  sizes?: Record<string, ContextSize>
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

/**
 * Settings, piko: the endpoints of piko's list under "Models and sign-ins",
 * with each model's context size and who set it. Where the endpoint gives
 * none, it says so and what piko uses then; for an entry the Studio made, a
 * field sets one, with the size published for the model's family offered
 * as a press. An entry made in a terminal shows what the person set in
 * piko's file, and the Studio changes nothing in it.
 */
export function PikoEndpoints(_props: { offer: PikoOffer }) {
  const [entries, setEntries] = useState<Entry[] | null>(null)
  const { models } = useEndpointModels()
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
        for (const m of models) if (m.endpoint === e.name) ids.add(m.model)
        return <EntrySizes key={e.name} entry={e} ids={[...ids].sort()} onSaved={setEntries} />
      })}
    </div>
  )
}

function EntrySizes({ entry, ids, onSaved }: { entry: Entry; ids: string[]; onSaved: (list: Entry[]) => void }) {
  const [said, setSaid] = useState('')
  return (
    <section className="piko-entry" data-testid="piko-entry" data-entry={entry.name}>
      <h3>{entry.name} <span className="muted">at <code>{entry.host}</code>{entry.ours ? ', given to piko by the Studio' : ', made in a terminal'}</span></h3>
      {ids.length === 0
        ? <p className="muted">Its models are not read yet.</p>
        : (
          <ul className="piko-sizes">
            {ids.map(id => (
              <ModelSize key={id} entry={entry} model={id} size={entry.sizes?.[id]}
                onSaved={list => { onSaved(list); setSaid(NEW_CHAT_HAS_IT) }} />
            ))}
          </ul>
        )}
      {said && <p className="muted" role="status" data-testid="piko-size-saved">{said}</p>}
      {!entry.ours && ids.some(id => !entry.sizes?.[id]) && <p className="muted">{SET_IN_FILE}</p>}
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

  return (
    <li data-testid="piko-size" data-model={model}>
      <code>{model}</code>: <span data-testid="piko-size-said">{sizeSaid(size)}</span>
      {entry.ours && !open && (
        <>
          {' '}<Button size="sm" variant="secondary" onClick={() => { setOpen(true); setText(size ? String(size.tokens) : '') }}>Set size</Button>
          {!size && suggestion && (
            <>{' '}<Button size="sm" variant="secondary" disabled={busy} data-testid="piko-size-suggested" onClick={() => void save(suggestion.tokens)}>
              Use {shortSaid(suggestion.tokens)}, published for {suggestion.family}
            </Button></>
          )}
          {size?.by === 'you' && <>{' '}<Button size="sm" variant="secondary" disabled={busy} onClick={() => void save(0)}>Clear</Button></>}
        </>
      )}
      {open && (
        <form className="piko-size-form" onSubmit={ev => { ev.preventDefault(); if (typed) void save(typed) }}>
          <Input label={`Context size of ${model}, in tokens`} mono inputMode="numeric" autoComplete="off" value={text} autoFocus
            onChange={ev => setText(ev.target.value)} placeholder="1000000"
            hint={typed ? tokensSaid(typed) : 'A number, or 128k or 1M.'} />
          <Button size="sm" type="submit" disabled={busy || !typed}>Save</Button>
          {' '}<Button size="sm" variant="secondary" type="button" onClick={() => { setOpen(false); setError('') }}>Cancel</Button>
        </form>
      )}
      {error && <Callout tone="error">{error}</Callout>}
    </li>
  )
}
