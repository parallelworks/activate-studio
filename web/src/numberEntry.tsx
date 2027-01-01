import { useId, useLayoutEffect, useRef, useState, type ComponentProps } from 'react'
import { NumberInput } from '@parallelworks/ui'

/**
 * Number fields and text they can't read. The field (ui 0.178.2) gives null
 * both where its box is emptied and where it holds a comma or a point it
 * can't read, such as "12,5" in English; that text stays in the box, marked
 * invalid, while its value is null. A setting that took null for its empty
 * value (0, which pauses the background sync, or the default), or that kept
 * the number read before the comma (12), would store a number nobody meant.
 */

/** The number a change gives; null for an emptied box; undefined for text
 *  the field can't read. */
export function numberEntered(value: number | null, details?: { event?: Event }): number | null | undefined {
  if (value !== null) return value
  return typedText(details) ? undefined : null
}

function typedText(details?: { event?: Event }): string {
  const box = details?.event?.target
  return box instanceof HTMLInputElement ? box.value.trim() : ''
}

/** The number fields of a form that hold text they can't read, by their
 *  labels, with that text. Such a field is given null, so its text stays
 *  as typed and marked; the setting keeps what it had, and whatever reads
 *  the form waits until the field reads (unreadableLine). The text is kept
 *  here too, so a field shown again, as after another tab, shows it. */
export function useUnreadableNumbers() {
  const [texts, setTexts] = useState<ReadonlyMap<string, string>>(() => new Map())
  const mark = (name: string, text: string | null) => setTexts(m => {
    if ((m.get(name) ?? null) === text) return m
    const next = new Map(m)
    if (text === null) next.delete(name)
    else next.set(name, text)
    return next
  })
  const names: ReadonlySet<string> = new Set(texts.keys())
  return {
    names,
    texts,
    /** A NumberInput's value, onValueChange and marking for the setting
     *  `name`, whose value is `value`; `set` takes what the field reads. */
    field: (name: string, value: number | null | undefined, set: (n: number | null) => void) => ({
      value: texts.has(name) ? null : value,
      'aria-invalid': texts.has(name) || undefined,
      onValueChange: (v: number | null, details?: { event?: Event }) => {
        const n = numberEntered(v, details)
        mark(name, n === undefined ? typedText(details) : null)
        if (n !== undefined) set(n)
      },
    }),
    /** Forget every mark, as when the form is read again. */
    clear: () => setTexts(m => (m.size ? new Map() : m)),
  }
}

export type UnreadableNumbers = ReturnType<typeof useUnreadableNumbers>

type EntryProps = Omit<ComponentProps<typeof NumberInput>, 'value' | 'defaultValue' | 'onValueChange'> & {
  entry: UnreadableNumbers
  /** The setting's label, as Save names it. */
  name: string
  value: number | null | undefined
  set: (n: number | null) => void
}

/** A NumberInput for a setting of a form with useUnreadableNumbers. The
 *  field keeps text it can't read only while it is shown, so one shown
 *  again (another tab or section and back) is given that text back as if
 *  typed, and reads it as it did. */
export function NumberEntry({ entry, name, value, set, className, ...props }: EntryProps) {
  // The field's box carries this class, to find its input by; no element
  // is put around the field, so the page's layout rules reach it as before.
  const tag = `number-entry-${useId().replace(/[^\w-]/g, '')}`
  const kept = useRef(entry.texts.get(name))
  useLayoutEffect(() => {
    const input = document.querySelector<HTMLInputElement>(`.${tag} input`)
    const text = kept.current
    if (!input || !text || input.value) return
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value')?.set?.call(input, text)
    input.dispatchEvent(new Event('input', { bubbles: true }))
    // Once, as the field is shown.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])
  return <NumberInput {...props} className={className ? `${className} ${tag}` : tag} {...entry.field(name, value, set)} />
}

/** Why a form with such fields saved nothing: '' where there are none. */
export function unreadableLine(names: ReadonlySet<string>): string {
  const list = [...names]
  if (!list.length) return ''
  const named = list.length === 1 ? list[0] : `${list.slice(0, -1).join(', ')} and ${list.at(-1)}`
  return `${named} ${list.length === 1 ? 'is' : 'are'} not a number as typed, so nothing was saved.`
}
