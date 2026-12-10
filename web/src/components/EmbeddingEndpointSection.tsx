import { useEffect, useState } from 'react'
import { Button, Callout, Checkbox, ConfirmModal, Field, Input, Loader } from '@parallelworks/ui'
import { api, type EmbedEndpoint } from '../api'
import { IndexGroup } from './IndexGroup'
import { errText } from './PrimaryFolder'

/**
 * Settings, Indexing, Embedding model: the OpenAI-compatible endpoint
 * search by meaning embeds with, and the models a library may choose.
 *
 * It is the embedding counterpart of Settings, Accounts' model endpoint,
 * but one for the whole Studio: the index's meaning pass runs in the
 * background, without a person, so the endpoint is stored on the server,
 * with its key sealed beside the model keys. The key never comes back to
 * this page; only its last four characters do.
 *
 * An endpoint set here replaces STUDIO_EMBED_ENDPOINT,
 * STUDIO_EMBED_API_KEY and STUDIO_EMBED_MODELS. With none, they work as
 * before.
 */
export function EmbeddingEndpointSection() {
  const [summary, setSummary] = useState<EmbedEndpoint | null>(null)
  const [baseUrl, setBaseUrl] = useState('')
  const [key, setKey] = useState('')
  const [offered, setOffered] = useState<string[]>([])
  const [available, setAvailable] = useState<string[] | null>(null)
  const [typed, setTyped] = useState('')
  const [limit, setLimit] = useState('')
  const [busy, setBusy] = useState<string | null>(null)
  const [confirming, setConfirming] = useState(false)
  const [error, setError] = useState('')
  const [note, setNote] = useState('')
  const [loaded, setLoaded] = useState(false)

  const load = async () => {
    try {
      const s = await api.embedEndpoint()
      setSummary(s)
      if (!loaded) {
        setBaseUrl(s.baseUrl ?? '')
        setOffered(s.models ?? [])
        setLimit(s.maxChars ? String(s.maxChars) : '')
        setLoaded(true)
      }
      setError('')
    } catch (e) {
      setError(errText(e))
    }
  }
  useEffect(() => { void load() }, []) // eslint-disable-line react-hooks/exhaustive-deps

  const sameBase = !!summary && summary.baseUrl === baseUrl.trim().replace(/\/+$/, '')
  const stored = summary?.source === 'stored'
  const env = summary?.source === 'env'

  const fetchModels = async () => {
    setBusy('models'); setError(''); setNote('')
    try {
      const r = await api.embedEndpointModels({ baseUrl: baseUrl.trim(), key: key || undefined })
      setAvailable(r.models)
      // Offer everything the endpoint lists until the person narrows it.
      setOffered(prev => prev.length ? prev : r.models)
      setNote(`${r.models.length} model${r.models.length === 1 ? '' : 's'} listed. Choose the ones a library may use.`)
    } catch (e) { setError(errText(e)) } finally { setBusy(null) }
  }

  const save = async () => {
    setError(''); setNote('')
    const chars = limit.trim() === '' ? 0 : Number(limit.trim())
    if (limit.trim() !== '' && (!Number.isInteger(chars) || chars < 16)) {
      setError('The input limit is a whole number of characters, 16 or more, or empty.')
      return
    }
    setBusy('save')
    try {
      const s = await api.saveEmbedEndpoint({ baseUrl: baseUrl.trim(), key: key || undefined, models: offered, maxChars: chars || undefined })
      setSummary(s)
      setKey('')
      setNote('Saved. A library whose model or input window changed is re-embedded at its next sync.')
    } catch (e) { setError(errText(e)) } finally { setBusy(null) }
  }

  const remove = async () => {
    setBusy('remove'); setError(''); setNote('')
    try {
      const s = await api.clearEmbedEndpoint()
      setSummary(s)
      setBaseUrl('')
      setKey('')
      setOffered([])
      setAvailable(null)
      setLimit('')
      setNote('Removed. Libraries go back to the Studio\'s own model, and the vectors of the removed model are cleared.')
    } catch (e) { setError(errText(e)) } finally { setBusy(null) }
  }

  const test = async () => {
    setBusy('test'); setError(''); setNote('')
    try {
      const r = await api.testEmbedEndpoint({ baseUrl: baseUrl.trim(), key: key || undefined, model: offered[0] })
      let n = `Connected: ${r.model} answered a short string with ${r.dims} dimensions.`
      n += r.inputLimit
        ? ` The server reports a ${r.inputLimit.tokens}-token input limit, so passages are cut at ${r.inputLimit.chars} characters.`
        : ' The server reports no input limit, so the limit below (or 800 characters) applies.'
      setNote(n)
    } catch (e) { setError(errText(e)) } finally { setBusy(null) }
  }

  const addTyped = () => {
    const m = typed.trim()
    if (!m) return
    setOffered(prev => prev.includes(m) ? prev : [...prev, m])
    setTyped('')
  }
  const toggle = (m: string, on: boolean) =>
    setOffered(prev => on ? (prev.includes(m) ? prev : [...prev, m]) : prev.filter(x => x !== m))

  if (!summary) {
    return (
      <>
        <h1>Embedding model</h1>
        {error ? <Callout tone="error">{error}</Callout> : <Loader inline size={16} label="Loading…" />}
      </>
    )
  }

  const choices = Array.from(new Set([...(available ?? []), ...offered]))
  const canSave = !!baseUrl.trim() && offered.length > 0 && !busy

  return (
    <>
      <h1>Embedding model</h1>
      <p className="muted view-sub">
        Search by meaning embeds each passage with a model. The Studio has its own small model; you can also use an
        OpenAI-compatible embeddings endpoint, such as OpenRouter or a model server on this computer. The endpoint and
        its key are kept on the server, sealed, and are never shown on this page.
      </p>

      {stored && (
        <Callout tone="success" title={`Endpoint: ${summary.baseUrl}`}
          action={<Button variant="danger" size="sm" loading={busy === 'remove'} disabled={!!busy} onClick={() => setConfirming(true)}>Remove</Button>}>
          <p className="key-note">
            Its key is saved{summary.last4 ? ` (ending ${summary.last4})` : ''}. It serves {summary.models.length} model
            {summary.models.length === 1 ? '' : 's'} for the libraries here
            {summary.maxChars ? `, and passages are cut at ${summary.maxChars} characters unless the server reports a limit` : ''}.
          </p>
        </Callout>
      )}
      {env && (
        <Callout tone="info" title={`Endpoint from the Studio's environment: ${summary.baseUrl}`}>
          <p className="key-note">
            STUDIO_EMBED_ENDPOINT, STUDIO_EMBED_API_KEY and STUDIO_EMBED_MODELS set it. Saving an endpoint here replaces
            them; removing it puts them back in force.
          </p>
        </Callout>
      )}
      {summary.source === 'none' && (
        <Callout tone="default" title="No embedding endpoint: search by meaning uses the Studio's own model">
          <p className="key-note">Add one below to choose a model from an OpenAI-compatible endpoint instead.</p>
        </Callout>
      )}

      <div className="ix-cards">
        <IndexGroup title="Endpoint" help="The API root, as OpenAI clients take it: /embeddings and /models are appended. The key is stored sealed and never sent back to this page.">
          <div className="key-row">
            <div className="grow">
              <Input aria-label="Embedding endpoint base URL" value={baseUrl} autoComplete="off" spellCheck={false}
                placeholder="Base URL, such as https://openrouter.ai/api/v1"
                onChange={e => { setBaseUrl(e.target.value); setAvailable(null) }} />
            </div>
          </div>
          <div className="key-row">
            <div className="grow">
              <Input type="password" aria-label="Embedding endpoint key" value={key} autoComplete="off"
                placeholder={sameBase && summary.hasKey ? 'Stored; type a new key to replace it' : 'API key'}
                onChange={e => setKey(e.target.value)} />
            </div>
            <Button variant="secondary" loading={busy === 'models'} disabled={!baseUrl.trim() || !!busy} onClick={() => void fetchModels()}>Fetch models</Button>
          </div>
          <p className="muted key-note">
            A server on this computer needs no key. The key is kept the way the model keys are: sealed with the
            server's secret, never in a library's settings.
          </p>

          <Field label="Input limit (characters)" description="Leave it empty and the Studio finds the limit: the one the model's server reports, or else it starts at 800 characters and cuts smaller each time the server refuses a passage as too long. Set it only to start somewhere else; a limit the server reports wins over it.">
            <div className="key-row">
              <div className="grow">
                <Input aria-label="Input limit in characters" inputMode="numeric" value={limit} autoComplete="off"
                  placeholder="800" onChange={e => setLimit(e.target.value.replace(/[^0-9]/g, ''))} />
              </div>
            </div>
          </Field>

          <Field label="Models a library may use" description="Each is embedded for search, so listing one costs a query embedding per search, not wrong hits.">
            <div className="embed-model-list">
              {choices.length === 0 && <p className="muted">Fetch the endpoint's models, or type a model name below.</p>}
              {choices.map(m => (
                <label key={m} className="key-persist">
                  <Checkbox checked={offered.includes(m)} onCheckedChange={v => toggle(m, !!v)} />
                  <code>{m}</code>
                </label>
              ))}
            </div>
            <div className="key-row">
              <div className="grow">
                <Input aria-label="Model name" value={typed} placeholder="Model name, such as baai/bge-base-en-v1.5"
                  onChange={e => setTyped(e.target.value)} onKeyDown={e => { if (e.key === 'Enter') addTyped() }} />
              </div>
              <Button variant="secondary" disabled={!typed.trim()} onClick={addTyped}>Add</Button>
            </div>
          </Field>

          <div className="key-row access-actions">
            <Button variant="primary" loading={busy === 'save'} disabled={!canSave} onClick={() => void save()}>Save endpoint</Button>
            <Button variant="secondary" loading={busy === 'test'} disabled={!baseUrl.trim() || !!busy} onClick={() => void test()}>Test</Button>
            {stored && <Button variant="danger" loading={busy === 'remove'} disabled={!!busy} onClick={() => setConfirming(true)}>Remove</Button>}
          </div>
          <p className="muted key-note">
            Saving an endpoint replaces the environment variables above for every embedding the Studio makes. Removing
            it, or a model a library uses, sends that library back to the Studio's own model; its next sync clears the
            vectors nothing can match.
          </p>
          {note && <Callout tone="success" live>{note}</Callout>}
          {error && <Callout tone="error" live>{error}</Callout>}
        </IndexGroup>
      </div>
      <ConfirmModal
        open={confirming}
        onClose={() => setConfirming(false)}
        title="Remove the embedding endpoint?"
        description="Libraries go back to the Studio's own model, and their endpoint vectors are cleared or replaced on their next sync."
        confirmLabel={busy === 'remove' ? 'Removing…' : 'Remove'}
        destructive
        onConfirm={() => { setConfirming(false); void remove() }}
      />
    </>
  )
}
