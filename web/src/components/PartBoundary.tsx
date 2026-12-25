import { Component, type ReactNode } from 'react'
import { Button, Callout } from '@parallelworks/ui'
import { isLoadFailure, PartFailed, usePartTrouble, type PartTrouble } from '../partLoad'
import { reloadOntoNewest } from '../shellWorker'

/** What the page says of a part that cannot load until a reload. */
export const PART_WORDS: Record<PartTrouble, { title: string; body: string }> = {
  updated: {
    title: 'Studio was updated',
    body: 'Studio was updated since this page was opened, and this part of the page is from the version before. Reload to use the new version.',
  },
  failed: {
    title: 'Part of the page did not load',
    body: 'This part of the page did not load from the Studio. Reload the page to load it again.',
  },
}

/** The words above every view while a part of the page cannot load: the
 *  rest of the page works, and Markdown whose renderer did not come shows
 *  as written. */
export const STRIP_WORDS: Record<PartTrouble, string> = {
  updated: 'Studio was updated since this page was opened, so parts of it cannot load. Reload to use the new version.',
  failed: 'Part of the page did not load from the Studio. Reload the page to load it again.',
}

function ReloadButton() {
  return <Button size="xs" variant="secondary" onClick={() => { void reloadOntoNewest() }}>Reload</Button>
}

/** The notice in place of a part that cannot load. */
/** What the page's own boundary says of an error that is not a part's
 *  load: what is kept over a reload, and what is not. */
export const PAGE_BROKE = {
  title: 'Something on this page stopped working',
  body: 'Reload to open the page again. Words typed in a chat\'s message box are kept. Other changes not yet saved, such as a form being filled in or a file being edited, are not.',
}

/** The page's notice for an error drawing it. */
export function PageBroke() {
  return (
    <div className="part-notice part-notice-page" data-testid="page-broke">
      <Callout tone="warning" title={PAGE_BROKE.title} action={<ReloadButton />} live>
        {PAGE_BROKE.body}
      </Callout>
    </div>
  )
}

export function PartNotice({ trouble, page, inline }: { trouble: PartTrouble; page?: boolean; inline?: boolean }) {
  const words = PART_WORDS[trouble]
  if (inline) {
    return (
      <span className="part-notice-inline" data-testid="part-notice">
        <span className="muted">{words.title}.</span> <ReloadButton />
      </span>
    )
  }
  return (
    <div className={page ? 'part-notice part-notice-page' : 'part-notice'} data-testid="part-notice">
      <Callout tone={trouble === 'updated' ? 'info' : 'warning'} title={words.title} action={<ReloadButton />} live>
        {words.body}
      </Callout>
    </div>
  )
}

/** One line above the views while a part of the page cannot load. */
export function PartTroubleStrip() {
  const trouble = usePartTrouble()
  if (!trouble) return null
  return (
    <div className="part-strip" data-testid="part-strip">
      <Callout tone={trouble === 'updated' ? 'info' : 'warning'} size="sm" variant="bar" action={<ReloadButton />} live>
        {STRIP_WORDS[trouble]}
      </Callout>
    </div>
  )
}

interface Props {
  children: ReactNode
  /** The whole page's boundary, the last before the page would go blank:
   *  any error, a part's load or not, shows a notice with Reload here. */
  page?: boolean
  /** A part within a line, such as a button in a form: a short notice. */
  inline?: boolean
}

/**
 * Holds a part of the page that loads on first use and failed to (see
 * partLoad.ts): its notice, with a way to reload, takes its place, and the
 * rest of the page stays as it was. An error drawing a part that did load
 * is passed on, up to the page's own boundary, which says the page stopped
 * working, with Reload, rather than leaving the window blank.
 */
export class PartBoundary extends Component<Props, { error: unknown }> {
  state: { error: unknown } = { error: undefined }

  static getDerivedStateFromError(error: unknown) {
    return { error: error ?? new Error('A part of the page failed to draw') }
  }

  componentDidCatch(error: unknown) {
    // The page's own: the error stays in the console, as without it.
    if (this.props.page && !isLoadFailure(error)) console.error(error)
  }

  render() {
    const { error } = this.state
    if (error === undefined) return this.props.children
    if (!isLoadFailure(error)) {
      if (this.props.page) return <PageBroke />
      throw error
    }
    return <PartNotice trouble={error instanceof PartFailed ? error.trouble : 'failed'} page={this.props.page} inline={this.props.inline} />
  }
}
