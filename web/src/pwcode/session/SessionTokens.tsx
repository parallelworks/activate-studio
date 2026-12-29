import { type PwCodeContextUsage, useContextGauge } from '@parallelworks/piko'
import { Meter, Popover } from '@parallelworks/ui'
import { contextShare, tokenCount, type SessionTokens } from './tokenCounts'
import './SessionTokens.css'

/** The header line of the status panel's Tokens card. */
export function tokensSummary(t: SessionTokens): string {
  const share = contextShare(t.context)
  return share !== null ? `${share}% of context` : `${tokenCount(t.total.input + t.total.output)} tokens`
}

/** The session's tokens: the context in use against the model's window, and
 *  input and output for the session, its main conversation and each
 *  subagent. Drawn in the status panel, and on a phone from the chat's menu. */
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

/** Under the message box, how full the conversation is, once it matters:
 *  from piko's own warning level, which counts from where it compacts the
 *  conversation, else, where piko does not report that, from 70% of the
 *  model's window. Nothing before. It opens the counts. */
export function ContextFull({ usage, tokens }: { usage: PwCodeContextUsage | undefined; tokens: SessionTokens }) {
  const gauge = useContextGauge(usage)
  const share = contextShare(tokens.context)
  const full = gauge ? gauge.percent : share !== null && share >= 70 ? `${share}%` : null
  if (!full) return null
  return (
    <Popover align="end" title="Tokens" className="pwcode-tokens-popover" trigger={
      <button type="button" className="chat-line-item chat-line-full" data-testid="pwcode-context-full"
        title={gauge?.compacts ?? 'How much of what the model can hold this conversation uses.'}>
        {full} full
      </button>
    }>
      <SessionTokensBody tokens={tokens} />
    </Popover>
  )
}
