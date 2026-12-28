import { useState } from 'react'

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
  const box = details?.event?.target
  const text = box instanceof HTMLInputElement ? box.value.trim() : ''
  return text ? undefined : null
}

/** The number fields of a form that hold text they can't read, by their
 *  labels. Such a field is given null, so its text stays as typed and
 *  marked; the setting keeps what it had, and the form's save waits until
 *  the field reads (unreadableLine). */
export function useUnreadableNumbers() {
  const [names, setNames] = useState<ReadonlySet<string>>(() => new Set())
  const mark = (name: string, on: boolean) => setNames(s => {
    if (s.has(name) === on) return s
    const next = new Set(s)
    if (on) next.add(name)
    else next.delete(name)
    return next
  })
  return {
    names,
    /** A NumberInput's value and onValueChange for the setting `name`,
     *  whose value is `value`; `set` takes what the field reads. */
    field: (name: string, value: number | null | undefined, set: (n: number | null) => void) => ({
      value: names.has(name) ? null : value,
      onValueChange: (v: number | null, details?: { event?: Event }) => {
        const n = numberEntered(v, details)
        mark(name, n === undefined)
        if (n !== undefined) set(n)
      },
    }),
    /** Forget every mark, as when the form is read again. */
    clear: () => setNames(s => (s.size ? new Set() : s)),
  }
}

/** Why a form with such fields saved nothing: '' where there are none. */
export function unreadableLine(names: ReadonlySet<string>): string {
  const list = [...names]
  if (!list.length) return ''
  const named = list.length === 1 ? list[0] : `${list.slice(0, -1).join(', ')} and ${list.at(-1)}`
  return `${named} ${list.length === 1 ? 'is' : 'are'} not a number as typed, so nothing was saved.`
}
