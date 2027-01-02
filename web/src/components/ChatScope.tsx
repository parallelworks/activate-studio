import { useState } from 'react'
import { Button, Checkbox, EmptyState, Popover, PopoverClose, SearchInput } from '@parallelworks/ui'
import { FilterIcon } from '@parallelworks/ui/icons'
import type { PublicLibrary } from '../api'
import type { Scope } from '../scope'
import { plural } from '../plural'
import { apartOf, LibraryTicks, scopeLabel, withWhere } from './LibraryScope'

/** What the Scope menu says of a chat that reads no library. */
const NO_LIBRARY_SAID = "No library: the shared library, your only one, is left out of this chat while it follows its folders' permissions (Preview)."

/** What a chat searches: its libraries, and the labels it is held to. */
export interface ChatScopeState {
  libraries: PublicLibrary[]
  value: Scope
  onChange: (s: Scope) => void
  signIn?: boolean
  /** The chat reads no library at all. */
  none: boolean
  vocab: { tag: string; count: number }[]
  labels: ReadonlySet<string>
  onLabel: (tag: string) => void
  onClearLabels: () => void
}

/** Whether there is anything to choose. */
export const scopeOffers = (s: ChatScopeState): boolean => s.libraries.length > 1 || s.vocab.length > 0 || s.none

/** Whether the person chose less than everything. */
export const scopeNarrowed = (s: ChatScopeState): boolean => s.labels.size > 0 || (s.libraries.length > 1 && s.value !== 'all')

/** The choice in words: "all libraries", "Wing data, 2 labels". */
export function scopeWords(s: ChatScopeState): string {
  const where = s.none ? 'no library'
    : s.libraries.length > 1 && s.value === 'all' ? 'all libraries'
      : scopeLabel(s.libraries, s.libraries.length > 1 ? s.value : s.libraries.map(l => l.id), s.signIn)
  // One of two alike is named as its row is.
  const one = !s.none && s.value !== 'all' && s.value.length === 1 ? s.libraries.find(l => l.id === s.value[0]) : undefined
  const said = one ? withWhere(where, one, apartOf(s.libraries, s.signIn).get(one.id)) : where
  return s.labels.size ? `${said}, ${plural(s.labels.size, 'label')}` : said
}

/** The libraries a chat searches, ticked, and the labels it is held to. */
export function ChatScopeMenu({ scope: s }: { scope: ChatScopeState }) {
  const [filter, setFilter] = useState('')
  const shown = filter ? s.vocab.filter(v => v.tag.toLowerCase().includes(filter.toLowerCase())) : s.vocab
  return (
    <>
      {(s.none || s.libraries.length > 1) && <div className="scope-menu-head">Libraries</div>}
      {s.none && <p className="scope-none">{NO_LIBRARY_SAID}</p>}
      {s.libraries.length > 1 && <LibraryTicks className="scope-libs" apart libraries={s.libraries} value={s.value} onChange={s.onChange} />}
      {s.vocab.length > 0 && (
        <>
          <div className="scope-menu-head">Labels</div>
          {s.vocab.length > 8 && <SearchInput size="sm" label="Filter labels" value={filter} onValueChange={setFilter} />}
          <div className="scope-list">
            {shown.map(v => (
              <label key={v.tag} className="scope-item">
                <Checkbox checked={s.labels.has(v.tag)} onCheckedChange={() => s.onLabel(v.tag)} />
                <span className="scope-tag">{v.tag}</span>
                <span className="scope-n">{v.count}</span>
              </label>
            ))}
            {shown.length === 0 && <EmptyState variant="bare" title="No labels match." />}
          </div>
        </>
      )}
      <div className="scope-menu-foot">
        {s.vocab.length > 0
          ? <Button variant="ghost" size="sm" disabled={!s.labels.size} onClick={s.onClearLabels}>Clear labels</Button>
          : <span />}
        <PopoverClose render={<Button variant="secondary" size="sm" />}>Done</PopoverClose>
      </div>
    </>
  )
}

/** Under the message box of a chat the Studio answers: what it searches,
 *  opening the menu that changes it. */
export function ChatScopeLine({ scope }: { scope: ChatScopeState }) {
  if (!scope.libraries.length && !scopeOffers(scope)) return null
  const text = <><FilterIcon aria-hidden className="chat-line-icon" /><span className="chat-line-text">Searches {scopeWords(scope)}</span></>
  return (
    <div className="chat-line">
      {scopeOffers(scope) ? (
        <Popover title="Scope" align="start" initialFocus="popup" className="scope-menu chat-scope-menu"
          trigger={<button type="button" className="chat-line-item" title="What the assistant searches in this chat: which libraries, and which labels" data-testid="chat-scope">{text}</button>}>
          <ChatScopeMenu scope={scope} />
        </Popover>
      ) : <span className="chat-line-item" data-testid="chat-scope">{text}</span>}
    </div>
  )
}
