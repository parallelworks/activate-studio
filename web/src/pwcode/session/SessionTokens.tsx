import { Meter, Popover } from '@parallelworks/ui'
import { contextShare, tokenCount, type SessionTokens } from './sessionTokens'
import './SessionTokens.css'

/** The header line of the status panel's Tokens card. */
export function tokensSummary(t: SessionTokens): string {
  const share = contextShare(t.context)
  return share !== null ? `${share}% of context` : `${tokenCount(t.total.input + t.total.output)} tokens`
}

/** The session's tokens: the context in use against the model's window, and
 *  input and output for the session, its main conversation and each
 *  subagent. Drawn in the status panel and in the phone's chip. */
export function SessionTokensBody({ tokens: t }: { tokens: SessionTokens }) {
  const c = t.context
  const share = contextShare(c)
  return (
    <div className="pwcode-tokens" data-testid="pwcode-tokens">
      {c && c.limit ? (
        <Meter className="pwcode-tokens-meter" size="sm" label="Context" value={c.used} max={c.limit}
          warnAt={c.limit * 0.7} errorAt={c.limit * 0.9}
          valueText={() => `${c.usedText} of ${c.limitText} (${share}%)`}
          getAriaValueText={() => `${c.usedText} of ${c.limitText} tokens, ${share}%`} />
      ) : c ? (
        <p className="pwcode-tokens-line"><span>Context</span><span className="pwcode-tokens-num">{c.usedText}</span></p>
      ) : (
        <p className="pwcode-tokens-note">The context in use shows after the session's next reply.</p>
      )}
      <table className="pwcode-tokens-table">
        <thead>
          <tr><th scope="col"><span className="sr-only">Who</span></th><th scope="col">Input</th><th scope="col">Output</th></tr>
        </thead>
        <tbody>
          <tr className="pwcode-tokens-total">
            <th scope="row">Session</th><td>{tokenCount(t.total.input)}</td><td>{tokenCount(t.total.output)}</td>
          </tr>
          {t.subagents.length > 0 && (
            <>
              <tr className="pwcode-tokens-part">
                <th scope="row">Main conversation</th><td>{tokenCount(t.main.input)}</td><td>{tokenCount(t.main.output)}</td>
              </tr>
              {t.subagents.map(s => (
                <tr key={s.id} className="pwcode-tokens-part">
                  <th scope="row" title={s.context ? `${s.name}: ${tokenCount(s.context)} tokens of context` : s.name}>{s.name}</th>
                  <td>{tokenCount(s.input)}</td><td>{tokenCount(s.output)}</td>
                </tr>
              ))}
            </>
          )}
        </tbody>
      </table>
    </div>
  )
}

/** On a phone, where there is no status panel: a chip over the message box
 *  with the context in use, or the session's tokens, that opens the same
 *  counts. */
export function SessionTokensChip({ tokens }: { tokens: SessionTokens }) {
  const share = contextShare(tokens.context)
  const label = share !== null ? `${share}% ctx` : `${compact(tokens.total.input + tokens.total.output)} tokens`
  return (
    <Popover align="end" title="Tokens" className="pwcode-tokens-popover" trigger={
      <button type="button" className="pwcode-ctx-chip pwcode-tokens-chip" data-testid="pwcode-tokens-chip" aria-label={`Tokens: ${tokensSummary(tokens)}`}>
        <span className="pwcode-ctx-text">{label}</span>
      </button>
    }>
      <SessionTokensBody tokens={tokens} />
    </Popover>
  )
}

/** As the terminal writes a count: 1.2K, 3.4M. */
function compact(v: number): string {
  if (v >= 1_000_000) return `${(v / 1_000_000).toFixed(1)}M`
  if (v >= 1_000) return `${(v / 1_000).toFixed(1)}K`
  return String(v)
}
