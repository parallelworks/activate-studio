import { useCallback, useEffect, useState } from 'react'
import { Button, Callout, Field, Input, Modal, Select, type SelectItem, StatusBadge } from '@parallelworks/ui'
import { api, type IndexAccess, type IndexAccessCheck, type IndexAccessRecheck, type IndexAccessReport } from '../api'
import { accessGaps, accessLine, bytes, MODES_ONLY, NEEDS_PLACE, notKnownText, otherText, restartHow } from './IndexAccess'
import { errText } from './PrimaryFolder'

/**
 * The shared library's card, Access, Who can open it, for its
 * administrators on a Studio people sign in to: everyone who signs in, or
 * only the people the folder permissions allow. The second builds the index
 * with the folders' permissions (index/access.go), in a place of its own,
 * and the Studio reads the library as each person once that index is in use
 * (app.FolderState), from the next start. The server refuses everyone else,
 * and nothing is shown then.
 */

type Who = 'everyone' | 'folders'

/** The card's line where the setting could not be read. */
export const READ_FAILED = 'Could not read whether the library follows its folders’ permissions.'

const CHOICES: SelectItem<Who>[] = [
  { value: 'everyone', label: 'Everyone who signs in' },
  { value: 'folders', label: 'Only people the folder permissions allow' },
]

const n = (k: number, one: string, many = `${one}s`) => `${k.toLocaleString('en-US')} ${k === 1 ? one : many}`

/** Seconds in words. */
function took(ms: number | null | undefined): string {
  if (!ms) return ''
  const s = Math.round(ms / 1000)
  if (s < 90) return `${s} seconds`
  const m = Math.round(s / 60)
  return m < 90 ? `${m} minutes` : `${(m / 60).toFixed(1)} hours`
}

/** What is true now, in the card's words. */
export function opensNow(info: IndexAccess): { text: string; tone: 'info' | 'warning' | 'success' | null } {
  const onlyAdmins = 'Until then, only administrators can open the library'
  if (info.state === 'notKnown') {
    if (info.moved && info.on) return { text: `On from the next start: the index has been built again with the folders’ permissions. ${onlyAdmins}. ${restartHow(info.restarts)}`, tone: 'info' }
    if (info.moved) return { text: `Being turned off. The index is built again without the folders’ permissions. Until the Studio restarts, only administrators can open the library. ${restartHow(info.restarts)}`, tone: 'info' }
    if (info.rebuild) return { text: `The index’s record of what it has read is not its own: a version of the Studio without this setting may have run, or the index was put back from a copy. So the index is being built again whole with the folders’ permissions, and is on from the start after that. ${onlyAdmins}, and the index is not synced.`, tone: 'warning' }
    if (info.lost) return { text: `The setting was on for this library, and the Studio’s data folder no longer holds it, as when that folder was emptied or made again. ${onlyAdmins}, and its index is not built or synced, until you turn it on again or off.`, tone: 'warning' }
    if (info.movedFrom) return { text: `The setting was made for ${info.movedFrom}, and the main folder is now another: the library looks moved, or its path now leads somewhere else. ${onlyAdmins}, and its index is not built or synced, until you say which. ${info.unknown ?? ''}`.trim(), tone: 'warning' }
    if (info.placeMissing) return { text: `The folder the index is kept in is not there. If its disk was not there (mounted) when the Studio started, restart the Studio once it is. ${onlyAdmins}. ${info.unknown ?? ''}`.trim(), tone: 'warning' }
    if (info.required && info.canTurnOn) return { text: `The Studio was launched asking that the library open only to the people its folder permissions allow, and that is not on yet. ${onlyAdmins}, and its index is not built or synced, until an administrator turns it on or off.`, tone: 'warning' }
    return { text: notKnownText(info), tone: 'warning' }
  }
  if (info.inUse && info.on) {
    return { text: 'On. Each person opens only the folders, and the part of the index, that their own account may open. Parts of the Studio that do not yet read the library as the person are closed while this is on.', tone: 'success' }
  }
  if (info.inUse) {
    return { text: `Being turned off. Until the index is built again and the Studio restarts, the parts of the Studio that do not yet read the library as the person stay closed. ${restartHow(info.restarts)}`, tone: 'info' }
  }
  if (info.on) {
    if (info.required && !info.inUse && !info.moved) return { text: `Not on yet. The Studio was launched asking for this. ${restartHow(info.restarts)}`, tone: 'info' }
    return { text: `Not on yet. The index is built with the folders’ permissions and is in use from the next start. Until then, everyone who signs in can still open every folder of the library, and the index is not synced. ${restartHow(info.restarts)}`, tone: 'info' }
  }
  if (info.required) return { text: 'The Studio was launched asking that the library open only to the people its folder permissions allow. An administrator turned that off here.', tone: 'info' }
  return { text: '', tone: null }
}

/** What Check again found. */
export function recheckText(r: IndexAccessRecheck): string {
  if (r.state === 'notKnown') return `Still not known: ${r.why ?? ''}`.trim()
  if (r.restarts) return 'A start would find it now. The Studio restarts to use it.'
  return `A start would find it ${r.state === 'on' ? 'on' : 'off'} now. Restart the Studio to use it: stop it and start it again from its workflow, or quit and open the app.`
}

/** Who stops seeing which folders, from a check. */
export function whoLoses(r: IndexAccessReport | undefined): string[] {
  if (!r) return ['There is no index yet, so who may open which folder is not known until it is built. A folder closed to some people is closed to them in the Studio and in search.']
  // Unlisted are among Closed.
  const unread = r.closed
  const out: string[] = []
  if (r.restricted) out.push(`${n(r.restricted, 'folder')} of the library ${r.restricted === 1 ? 'is' : 'are'} closed to some people. They stop seeing ${r.restricted === 1 ? 'it' : 'them'}, and what is in ${r.restricted === 1 ? 'it' : 'them'}, in the Studio and in search.`)
  if (unread) out.push(`For ${n(unread, 'folder')}, who may open ${unread === 1 ? 'it' : 'them'} is not known: it cannot be read, or the access list is longer than the index can carry. ${unread === 1 ? 'It is' : 'They are'} closed to everyone but the Studio’s account until that changes.`)
  if (!out.length) out.push('Every folder of the library is open to everyone who signs in, so no one loses sight of a folder now. A folder closed later closes in the Studio too.')
  for (const s of r.shut ?? []) {
    const who = [...(s.users ?? []), ...(s.groups ?? []).map(g => `group ${g}`)]
    out.push(`${s.path || 'The top folder'}: open to ${who.length ? who.join(', ') : 'no one but its owner'}.`)
  }
  return out
}

export function LibraryOpens({ main, running }: { main: string; running: boolean }) {
  const [info, setInfo] = useState<IndexAccess | null>(null)
  const [asking, setAsking] = useState<Who | 'other' | 'moved' | null>(null)
  const [rechecked, setRechecked] = useState<IndexAccessRecheck | null>(null)
  const [place, setPlace] = useState('')
  const [check, setCheck] = useState<IndexAccessCheck | null>(null)
  // The moved check found folders that kept accounts out and a copy that
  // keeps none: the first yes only shows the second.
  const [opensSure, setOpensSure] = useState(false)
  // INDEX_BASE on a disk of its own: the first yes only shows the second.
  const [mountSure, setMountSure] = useState(false)
  const [lastBuild, setLastBuild] = useState<number | null>(null)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  // The read failed for another reason than a refusal: the card says so,
  // with Retry, and shows nothing it read before, so never on.
  const [unread, setUnread] = useState(false)

  const load = useCallback(() => api.indexAccess().then(i => { setInfo(i); setUnread(false) }, (e: { status?: number }) => {
    setInfo(null)
    // Not signed in, refused, or not offered: nothing is shown.
    setUnread(!(e?.status === 401 || e?.status === 403 || e?.status === 404))
  }), [])
  // Again when a run ends: building it is one.
  useEffect(() => { if (!running) void load() }, [running, load])

  if (!info) {
    if (!unread) return null
    return (
      <Callout tone="warning">
        <p>{READ_FAILED}</p>
        <Button variant="secondary" size="sm" onClick={() => void load()}>Retry</Button>
      </Callout>
    )
  }

  const value: Who = info.on ? 'folders' : 'everyone'
  const now = opensNow(info)
  // A choice saved waits for the next start; one not known can only go off.
  const waiting = !!info.moved || info.on !== !!info.inUse
  const notKnown = info.state === 'notKnown'
  // Not known, it can be turned on only where there is no choice to go by.
  const locked = running || busy || (notKnown && !info.canTurnOn) || (waiting && !info.on) || (!info.on && (!!info.why || !!info.other))

  const ask = (to: Who) => {
    setError(''); setCheck(null); setMountSure(false); setPlace(info.place ?? '')
    if (to === 'folders') void api.indexStatus().then(s => setLastBuild(s.lastBuild?.ms ?? null), () => setLastBuild(null))
    setAsking(to)
  }
  const run = async (fn: () => Promise<void>) => {
    setBusy(true)
    setError('')
    try { await fn() } catch (e) { setError(errText(e)) } finally { setBusy(false) }
  }
  const look = () => run(async () => setCheck((await api.checkIndexAccess(place.trim())).check))
  const apply = (on: boolean) => run(async () => {
    if (on && check?.mount && !mountSure) { setMountSure(true); return }
    await api.setIndexAccess(on, on ? place.trim() : '', on && !!check?.mount)
    setAsking(null)
    await load()
  })
  const askMoved = () => {
    setError(''); setCheck(null); setOpensSure(false); setAsking('moved')
    void run(async () => setCheck((await api.checkMovedIndexAccess()).check))
  }
  const moved = () => run(async () => {
    if (check?.opens && !opensSure) { setOpensSure(true); return }
    await api.movedIndexAccess(!!check?.opens)
    setAsking(null)
    await load()
  })
  const recheck = () => run(async () => setRechecked((await api.recheckIndexAccess()).recheck))
  const removeOther = () => run(async () => {
    await api.removeOtherIndexAccess()
    setAsking(null)
    await load()
  })
  const keepOff = () => run(async () => setInfo(await api.keepIndexAccessOff()))

  return (
    <>
      {(info.diskGone ?? []).map(l => (
        <Callout key={l} tone="warning">
          <p>{l}</p>
          <Button variant="secondary" size="sm" loading={busy} disabled={running} onClick={() => void keepOff()}>Keep it off</Button>
        </Callout>
      ))}
      {info.looking && <Callout tone="info">{info.looking}</Callout>}
      <Field label="Who can open it" description={`Preview. Who can open the folders of ${main}, in the Studio and in its index.`}>
        <div className="lib-opens">
          <Select items={CHOICES} value={value} disabled={locked} size="sm" width="content" aria-label={`Who can open ${main}`}
            onValueChange={v => { if (v && v !== value) ask(v) }} />
          <StatusBadge variant="muted" size="sm">Preview</StatusBadge>
        </div>
      </Field>
      {info.why && !info.on && <p className="muted">{info.why}</p>}
      {now.tone && <Callout tone={now.tone}>{now.text}</Callout>}
      {notKnown && !waiting && (
        <div className="lib-opens">
          {info.movedFrom && <Button variant="secondary" size="sm" disabled={running || busy} onClick={askMoved}>This is the same library, moved…</Button>}
          {info.canTurnOn && <Button variant="secondary" size="sm" disabled={running || busy} onClick={() => ask('folders')}>{info.lost ? 'Turn it on again…' : 'Turn it on…'}</Button>}
          {info.placeMissing && <Button variant="secondary" size="sm" loading={busy && !asking} disabled={running} onClick={() => void recheck()}>Check again</Button>}
          <Button variant="secondary" size="sm" disabled={running || busy} onClick={() => ask('everyone')}>Turn it off…</Button>
        </div>
      )}
      {rechecked && <p className="muted" role="status">{recheckText(rechecked)}</p>}
      {error && !asking && <Callout tone="error">{error}</Callout>}
      {info.gufi && <Callout tone="error" title="People cannot read it as themselves now">Each person’s reading of {main} is refused, with a sentence saying so, until people’s own accounts have a GUFI to run on its index: {info.gufi}</Callout>}
      {info.inUseCheck && <Callout tone="warning">{info.inUseCheck}</Callout>}
      {info.recordWhy && <Callout tone="warning">The setting holds, but its record kept apart from the Studio’s data, which notices the setting being lost with that data, is not kept now. {info.recordWhy}</Callout>}
      {(info.elsewhere ?? []).map(l => <p key={l} className="muted">{l}</p>)}
      {info.awaited && <p className="muted">The index at <code className="lib-opens-path">{info.awaited}</code> is not there now, as when its disk is not mounted. It is closed and removed at the first start that finds it.</p>}
      {info.other && (
        <Callout tone="info">
          <p>{otherText(info.other)}</p>
          <Button variant="secondary" size="sm" disabled={running || busy} onClick={() => setAsking('other')}>Remove it…</Button>
        </Callout>
      )}
      {info.inUse && info.on && (
        <>
          {info.failed && <p className="ix-note ix-warn">The last sync could not bring every folder of the index in step, so the index is closed to other accounts until one can: {info.failed} {info.byHand ? 'Syncs run only when asked: once the cause is gone, start one with Sync now.' : 'The next sync tries again by itself.'}</p>}
          {info.byHand && <p className="ix-note ix-warn">Automatic sync is off. A folder closed in the library stays open in the index until someone starts a sync.</p>}
          {info.report?.modesOnly && <p className="ix-note ix-warn">{MODES_ONLY}</p>}
          {accessGaps(info.report).map(l => <p key={l} className="ix-note ix-warn">{l}</p>)}
          <p className="muted">The index is kept at <code className="lib-opens-path">{info.tree}</code>. To go back to a version of the Studio from before this setting, turn it off first.</p>
        </>
      )}
      {running && !waiting && <p className="muted">Wait for indexing to finish, or stop it, to change this.</p>}

      <Modal open={asking === 'folders'} onClose={() => setAsking(null)} size="lg" title="Only people the folder permissions allow"
        description={`Preview. Each person who signs in opens only the folders of ${main} that their own account on this system may open, and the index is built so that each of its folders opens to the same people.`}
        footer={(
          <>
            <Button variant="secondary" onClick={() => setAsking(null)}>Cancel</Button>
            {check
              ? <Button variant="primary" loading={busy} disabled={!!check.recordWhy || !!check.readCheck || !!check.gufiWhy} onClick={() => void apply(true)}>{mountSure ? 'Turn it on all the same' : 'Turn it on'}</Button>
              : <Button variant="primary" loading={busy} disabled={!place.trim()} onClick={() => void look()}>Check</Button>}
          </>
        )}>
        <div className="ix-ask">
          <Field label="Folder to keep the index in" required help={`${NEEDS_PLACE} A folder people can reach, on this system.`}>
            <Input value={place} placeholder="/shared/studio-index" onChange={e => { setPlace(e.target.value); setCheck(null); setMountSure(false) }} />
          </Field>
          {check?.readCheck && <Callout tone="error" title="It would close the library to you">{check.readCheck} Turning it on waits until you can read it as yourself.</Callout>}
          {check?.gufiWhy && <Callout tone="error" title="It cannot be turned on with this GUFI">{check.gufiWhy}</Callout>}
          {check?.mount && <Callout tone="warning">{check.mount}{mountSure ? ' Confirm again to turn it on all the same.' : ''}</Callout>}
          {check && (
            <Callout tone={check.report && (check.report.open > 0 || check.report.modesOnly || (check.report.restricted ?? 0) > 0) ? 'warning' : 'info'} title="What happens">
              <ul className="lib-opens-what">
                <li>The index is built again at <code className="lib-opens-path">{check.tree}</code>{lastBuild ? `. The last build took ${took(lastBuild)}` : ''}. Until the next start both indexes are on disk: the one in use takes {bytes(check.size)}, and the new one about as much.</li>
                {whoLoses(check.report).map(l => <li key={l}>{l}</li>)}
                <li>Each person reads with their own account: they need login access to this cluster and their own ACTIVATE sign-in.</li>
                <li>New folders and files get the access of the folder they are put in.</li>
                <li>{accessLine(check.report)} A file fewer people can read than its folder is found by its name only.</li>
                {check.report?.modesOnly && <li>{MODES_ONLY}</li>}
                <li>{check.reached}</li>
                {check.fileSystem && <li>The folder is on {check.fileSystem}.</li>}
                <li>It is in use from the next start. Until then, everyone who signs in can still open every folder, and the index is not synced. {restartHow(info.restarts)}</li>
              </ul>
            </Callout>
          )}
          {check?.recordWhy && <Callout tone="error">It cannot be turned on: the record of this setting, kept apart from the Studio’s data so that losing that folder does not turn it off, cannot be written. {check.recordWhy}</Callout>}
          {error && <Callout tone="error">{error}</Callout>}
        </div>
      </Modal>

      <Modal open={asking === 'everyone'} onClose={() => setAsking(null)} title="Everyone who signs in"
        description={notKnown
          ? `Everyone who signs in opens every folder of ${main} again. Which index was in use cannot be told, so the index is built again without the folders’ permissions and is in use from the next start.${info.unread ? ' The setting cannot be read, so an index in the folder chosen for it may be left: remove it by hand.' : ' The index the setting names is removed then.'} Until then only administrators can open ${main}. A version of the Studio from before this setting needs it turned off first.`
          : info.inUse
          ? `Everyone who signs in opens every folder of ${main} again. The index is built again without the folders’ permissions and is in use from the next start, which removes the other. Until then the parts of the Studio that do not yet read the library as the person stay closed. A version of the Studio from before this setting needs it turned off first.`
          : `Everyone who signs in keeps opening every folder of ${main}, and the index without the folders’ permissions stays in use from the next start. A version of the Studio from before this setting needs it turned off first.`}
        footer={(
          <>
            <Button variant="secondary" onClick={() => setAsking(null)}>Cancel</Button>
            <Button variant="primary" loading={busy} onClick={() => void apply(false)}>Turn it off</Button>
          </>
        )}>
        {error && <Callout tone="error">{error}</Callout>}
      </Modal>

      <Modal open={asking === 'moved'} onClose={() => setAsking(null)} title="The same library, moved"
        description={`The index is built again with the folders’ permissions for ${main}, in the folder chosen for it before, beside the index of ${info.movedFrom ?? 'the folder before'}, which is removed once the new one is in use. It is on from the next start; until then only administrators can open the library. ${restartHow(info.restarts)}`}
        footer={(
          <>
            <Button variant="secondary" onClick={() => setAsking(null)}>Cancel</Button>
            <Button variant="primary" loading={busy} disabled={!check || !!check.recordWhy || !!check.readCheck || !!check.gufiWhy} onClick={() => void moved()}>{opensSure ? 'Build it again all the same' : 'Build it again'}</Button>
          </>
        )}>
        <div className="ix-ask">
          {!check && busy && <p className="muted" role="status">Checking the folders where the library is now…</p>}
          {check?.opens && <Callout tone="error">{check.opens}{opensSure ? ' Confirm again to build it all the same.' : ''}</Callout>}
          {check && (
            <Callout tone={check.report && (check.report.open > 0 || check.report.modesOnly || (check.report.restricted ?? 0) > 0) ? 'warning' : 'info'} title="What happens">
              <ul className="lib-opens-what">
                <li>Each folder opens to whoever its folder where the library is now lets in. A copy made without the folders’ permissions opens as it is now: check who this says can open what before you build it again.</li>
                <li>The index is built again at <code className="lib-opens-path">{check.tree}</code>. Until the next start both indexes are on disk: the one in use takes {bytes(check.size)}, and the new one about as much.</li>
                {whoLoses(check.report).map(l => <li key={l}>{l}</li>)}
                <li>{accessLine(check.report)} A file fewer people can read than its folder is found by its name only.</li>
                {check.report?.modesOnly && <li>{MODES_ONLY}</li>}
                {check.reached && <li>{check.reached}</li>}
                {check.fileSystem && <li>The folder is on {check.fileSystem}.</li>}
              </ul>
            </Callout>
          )}
          {check?.readCheck && <Callout tone="error" title="It would close the library to you">{check.readCheck} Building it again waits until you can read it as yourself.</Callout>}
          {check?.gufiWhy && <Callout tone="error" title="It cannot be built again with this GUFI">{check.gufiWhy}</Callout>}
          {check?.recordWhy && <Callout tone="error">It cannot be built again: the record of this setting, kept apart from the Studio’s data so that losing that folder does not turn it off, cannot be written. {check.recordWhy}</Callout>}
          {error && <Callout tone="error">{error}</Callout>}
        </div>
      </Modal>

      <Modal open={asking === 'other'} onClose={() => setAsking(null)} title="Remove the other folder’s index"
        description={info.other ? `The index of ${info.other.root} built with its folders’ permissions is removed, and so is the setting. If that folder is the main one again, it starts with the setting off and its index is built again.` : ''}
        footer={(
          <>
            <Button variant="secondary" onClick={() => setAsking(null)}>Cancel</Button>
            <Button variant="danger" loading={busy} onClick={() => void removeOther()}>Remove it</Button>
          </>
        )}>
        {error && <Callout tone="error">{error}</Callout>}
      </Modal>
    </>
  )
}
