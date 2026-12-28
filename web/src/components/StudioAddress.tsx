import { CopyButton, CopyCodeBlock, Loader } from '@parallelworks/ui'
import type { StudioAddress } from '../studioAddress'

/** What Settings says in place of an address or command while the
 *  Studio's port is not known (studioAddress.ts). */
export const PORT_NOT_KNOWN = "The Studio's port is not known now; Settings, General, Server shows it."

/** An address of the Studio's to copy, as `base` + `path`: "Loading…"
 *  while the port is read, and the path alone, with nothing to copy,
 *  where it is not known. */
export function AddressCopy({ base, path, label }: { base: StudioAddress; path: string; label: string }) {
  if (base === undefined) return <Loader inline size={14} label="Loading…" />
  if (base === null) return <code>{path}</code>
  return <><code>{base}{path}</code><CopyButton text={`${base}${path}`} label={label} /></>
}

/** A command or settings block with the Studio's address in it:
 *  "Loading…" while the port is read, and PORT_NOT_KNOWN where it is not
 *  known. */
export function CommandCopy({ base, text, label, className }: { base: StudioAddress; text: (base: string) => string; label: string; className?: string }) {
  if (base === undefined) return <p className="muted key-note"><Loader inline size={14} label="Loading…" /></p>
  if (base === null) return <p className="muted key-note">{PORT_NOT_KNOWN}</p>
  const t = text(base)
  return <CopyCodeBlock className={className} text={t} label={label}>{t}</CopyCodeBlock>
}
