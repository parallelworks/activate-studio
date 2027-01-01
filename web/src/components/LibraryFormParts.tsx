import { ConfirmModal, DescriptionList, DescriptionListItem, StatusLabel } from '@parallelworks/ui'
import { OWN_REQUEST } from '../ownRequest'

/** The parts the Add a library forms share: the steps of a check, and the
 *  confirmation before folders are made. */

export interface CheckStep { name: string; ok: boolean; detail: string; warn?: boolean; short?: string }

export const STEP_LABEL: Record<string, string> = {
  ssh: 'Connection', gufi: 'GUFI', index: 'Index', source: 'Source folder', extract: 'Text extraction',
  account: 'Account', folder: 'Folder', path: 'Folders above it', sharing: 'Sharing',
}

/** A check's steps, each with what it found or what to change. */
export function StepList({ steps, label }: { steps: CheckStep[]; label: string }) {
  return (
    <DescriptionList aria-label={label}>
      {steps.map(s => (
        <DescriptionListItem key={s.name} label={STEP_LABEL[s.name] ?? s.name}>
          <StatusLabel variant={!s.ok ? 'error' : s.warn ? 'warning' : 'success'}>{s.detail}</StatusLabel>
        </DescriptionListItem>
      ))}
    </DescriptionList>
  )
}

/** The primary button of a form whose check found folders to make: it says
 *  that it makes them, and how. */
export function makeLabel(create: string[], sudo: string[] | undefined, then: string): string {
  if (!create.length) return then
  const what = create.length === 1 ? 'the folder' : 'the folders'
  return `Make ${what}${sudo?.length ? ' with sudo' : ''} and ${then.charAt(0).toLowerCase()}${then.slice(1)}`
}

/** Asks before a build makes folders that do not exist yet; those in
 *  `sudo` are made with sudo, owned by the person and closed to others. */
export function CreateConfirm({ paths, sudo = [], where, open, onClose, onConfirm }: {
  paths: string[]
  sudo?: string[]
  /** Where the folders are, such as "on me@box". */
  where?: string
  open: boolean
  onClose: () => void
  onConfirm: () => Promise<unknown> | void
}) {
  const one = paths.length === 1
  const withSudo = sudo.length === 0 ? ''
    : one || sudo.length === paths.length
      ? ` Your account cannot write where ${one ? 'it goes' : 'they go'}, so the Studio makes ${one ? 'it' : 'them'} with sudo, owned by you and closed to other accounts.`
      : ` Your account cannot write where ${sudo.join(', ')} ${sudo.length === 1 ? 'goes' : 'go'}, so the Studio makes ${sudo.length === 1 ? 'it' : 'them'} with sudo, owned by you and closed to other accounts.`
  return (
    <ConfirmModal open={open} onClose={onClose} onConfirm={onConfirm}
      title={one ? 'Make this folder?' : 'Make these folders?'}
      description={`${one ? 'It does' : 'They do'} not exist yet${where ? ` ${where}` : ''}.${withSudo} The build makes ${one ? 'it' : 'them'}, then indexes the folder.`}
      confirmLabel={`${one ? 'Make it' : 'Make them'}${sudo.length ? ' with sudo' : ''} and build`}>
      <ul className="lib-create-list">{paths.map(p => <li key={p}><code>{p}</code></li>)}</ul>
    </ConfirmModal>
  )
}

/** What opened, or a form's error, is below the fold of a short dialog. */
export const intoView = (el: HTMLDivElement | null) => { el?.scrollIntoView?.({ block: 'nearest' }) }

export async function postJson<T>(url: string, body: unknown, signal?: AbortSignal): Promise<T> {
  const res = await fetch(url, { method: 'POST', headers: { ...OWN_REQUEST, 'Content-Type': 'application/json' }, body: JSON.stringify(body), ...(signal ? { signal } : {}) })
  const data = (await res.json().catch(() => ({}))) as { error?: string }
  if (!res.ok) throw new Error(data.error ?? `${url}: ${res.status}`)
  return data as T
}
