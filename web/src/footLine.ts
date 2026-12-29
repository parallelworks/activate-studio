import type { BadgeVariant } from '@parallelworks/ui'
import type { AiHealth } from './statusShare'

/** What the Studio knows of its own state, for the line under the person's
 *  name at the foot of the column (StatusFooter reads it all). */
export interface FootState {
  /** The first answers are in. */
  ready: boolean
  /** The sign-in ended with this file's text not saved. */
  heldFor?: string | null
  /** Sign-in is on, and this person is not signed in or not verified. */
  signedOut?: boolean
  /** The index's own summary: its tone, words, and whether it is at work. */
  index: { tone: BadgeVariant; text: string; running: boolean }
  /** The models' state, and its words; none with AI features off. */
  ai?: { status: AiHealth['status']; words: string } | null
  updateFailed?: 'update' | 'rollback' | null
  /** The app has to be opened again, or the page loaded again, to finish an update. */
  reopen?: boolean
  reload?: boolean
  updating?: boolean
  update?: string | null
}

export interface FootLine { text: string; tone: BadgeVariant }

/**
 * One sentence: the worst thing that needs a person, else what the Studio is
 * at work on, else that all is up to date. What stops the person comes
 * before what is wrong with the Studio, and that before what can wait.
 */
export function footLine(s: FootState): FootLine | null {
  if (s.heldFor) return { tone: 'warning', text: `Signed out, ${s.heldFor.split('/').pop()} not saved` }
  if (s.signedOut) return { tone: 'warning', text: 'Not signed in' }
  if (s.ai?.status === 'key-required') return { tone: 'warning', text: s.ai.words }
  if (s.index.tone === 'warning') return { tone: 'warning', text: s.index.text }
  if (s.ai && s.ai.status !== 'ok' && s.ai.status !== 'off' && s.ai.status !== 'unconfigured') return { tone: 'warning', text: s.ai.words }
  if (s.updateFailed) return { tone: 'warning', text: s.updateFailed === 'rollback' ? 'Roll back failed' : 'The update failed' }
  if (s.reopen) return { tone: 'warning', text: 'Reopen to finish the update' }
  if (s.reload) return { tone: 'warning', text: 'Reload to finish the update' }
  if (s.updating) return { tone: 'info', text: 'Updating' }
  if (s.update) return { tone: 'info', text: 'An update is ready' }
  if (s.ai?.status === 'unconfigured') return { tone: 'muted', text: s.ai.words }
  if (!s.ready) return null
  if (s.index.running) return { tone: 'info', text: s.index.text }
  if (s.index.tone !== 'success') return { tone: 'muted', text: s.index.text }
  return { tone: 'success', text: 'Everything is up to date' }
}
