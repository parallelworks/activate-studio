import type { ComboboxGroup } from '@parallelworks/ui'
import { CheckIcon } from '@parallelworks/ui/icons'

/** What an effort's entry in a model menu is keyed by, beside model ids. */
const KEY = 'effort='

/** The effort an entry stands for, or null for a model's. */
export const effortOf = (value: string | null | undefined): string | null => (value?.startsWith(KEY) ? value.slice(KEY.length) : null)

export interface EffortChoice { value: string; label: string }

/**
 * The effort's rows in the menu that also picks the model, so one control
 * beside Send has both. The menu's own check marks the model, so the effort
 * now set has a check of its own.
 */
export function effortGroup(choices: readonly EffortChoice[], now: string, disabled = false): ComboboxGroup {
  return {
    label: 'Effort',
    items: choices.map(c => ({
      value: KEY + c.value,
      label: c.label,
      keywords: 'effort reasoning',
      disabled,
      ...(c.value === now ? { badge: <CheckIcon className="effort-now" aria-label="set now" role="img" /> } : {}),
    })),
  }
}

/** The control's words: "Coder, high", or the model alone at its own effort. */
export const modelAndEffort = (model: string, effort: string): string => (effort ? `${model}, ${effort.toLowerCase()}` : model)

/** The menu's search field. */
export const MODEL_SEARCH = 'Search models and effort'

/**
 * Holds the menu just opened at its top, where the effort is. The list
 * brings the chosen model into view on its own, which with more than a few
 * models leaves no sign that the effort is there; the control names the
 * model anyway. The first wheel, key or press gives the list back.
 */
export function openAtTop(): void {
  let frames = 0
  const find = () => {
    const list = [...document.querySelectorAll<HTMLElement>('[role="listbox"]')].at(-1)
    if (!list) { if (++frames < 60) requestAnimationFrame(find); return }
    const top = () => { list.scrollTop = 0 }
    const taken = new AbortController()
    const { signal } = taken
    list.dataset.withEffort = '' // taller, in styles.css, so models show too
    top()
    list.addEventListener('scroll', top, { signal })
    for (const e of ['wheel', 'keydown', 'pointerdown', 'touchstart']) document.addEventListener(e, () => taken.abort(), { signal, capture: true, passive: true })
  }
  requestAnimationFrame(find)
}
