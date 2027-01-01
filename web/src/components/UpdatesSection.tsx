import { useEffect, useRef, useState } from 'react'
import { Streamdown } from 'streamdown'
import { markdownRehypePlugins } from '../ownOriginImages'
import {
  Button, Callout, ConfirmModal, CopyCodeBlock, Field, Loader, ProgressBar, Select, type SelectItem, Switch,
  formatBytes, formatDateTime,
} from '@parallelworks/ui'
import { onUpdatesFocus, openWhatsNew, updatesApi, type UpdatePolicy, type UpdatesStatus, type VersionCheck } from '../api'
import { installTarget, reloadPage, rollbackFailed, setUpdateFlowOptions, underWay as isUnderWay, updateActions, useUpdateFlow, watchUpdatesClosely, type UpdateFlow } from '../updateFlow'
import { ReleaseList } from './ChangeList'
import { ReopenApp } from './ReopenApp'
import { useUnsavedPath } from '../unsaved'
import { inWindowsAppWindow } from '../nativeShell'
import { readTerminals, TerminalsEndNote, terminalsEndText, useTerminalsOpen } from '../terminalsEnd'

export { bare } from '../updateFlow'

const CHANNELS: SelectItem<UpdatePolicy['channel']>[] = [
  { value: 'stable', label: 'Stable' },
  { value: 'preview', label: 'Preview' },
]

/** What the confirmation says about installing a picked version. */
function pickDescription(c: VersionCheck, from: string, deployment = false): string {
  const reopen = c.requiresRelaunch && !deployment ? ' The app reopens to finish.' : ' The Studio restarts on it.'
  if (!c.readable && c.snapshot) {
    return `${c.version} cannot read this Studio's data as it is now, so the settings, conversations and credentials saved ${formatDateTime(c.snapshot.at, 'short')} (before ${c.snapshot.from} changed to ${c.snapshot.to ?? 'another version'}) are put back. What is there now is kept in a snapshot.${reopen}`
  }
  if (c.older) return `${c.version} is older than ${from}. The Studio saves its settings and conversations first, and Roll back returns to ${from}.${reopen}`
  return `The Studio saves its settings and conversations first.${reopen}`
}

/** How a clone of the repository updates itself, before a restart; the
 *  server's `command` names it. */
export const CLONE_UPDATE_COMMAND = 'git pull\npnpm install\npnpm build'

const errText = (e: unknown) => String((e as Error)?.message ?? e)

/**
 * Settings, General, Updates: the version running, the latest release and
 * what it and the releases before it bring, installing it with progress,
 * the update policy, and a rollback to the version before. The app and a
 * hosted Studio that can replace itself install; a clone is shown the
 * commands that update it, any other hosted Studio says why it cannot, and
 * someone who does not administer a Studio people share sees the version
 * and who does. The install itself, and the reload onto the
 * new version, are the page's update flow (updateFlow.ts), which the
 * footer shares.
 */
export function UpdatesSection({ onPolicySaved, pollMs, giveUpMs, reload, locked }: {
  /** Read only: the policy is the Studio's administrators'. */
  locked?: boolean
  /** Called with the policy once it is saved, so a form holding the other
   *  settings does not save the old one back. */
  onPolicySaved?: (policy: UpdatePolicy) => void
  /** For tests: the update flow's timings and reload. */
  pollMs?: number
  giveUpMs?: number
  reload?: () => void
}) {
  setUpdateFlowOptions({ pollMs, giveUpMs, reload })
  const flow = useUpdateFlow()
  const { status, waiting, busy } = flow
  const [policyBusy, setPolicyBusy] = useState(false)
  const [policyError, setPolicyError] = useState('')
  const [confirmRollback, setConfirmRollback] = useState(false)
  const [pick, setPick] = useState<string | null>(null)
  const [picked, setPicked] = useState<VersionCheck | null>(null)
  const [inspecting, setInspecting] = useState(false)
  // Where the version asked about was picked: Move to Stable, or the list.
  const [fromMove, setFromMove] = useState(false)
  const section = useRef<HTMLElement>(null)

  // The footer's "update available" lands here.
  const shown = !!status && !flow.none
  useEffect(() => {
    if (!shown) return
    return onUpdatesFocus(() => section.current?.scrollIntoView?.({ block: 'start', behavior: 'smooth' }))
  }, [shown])

  const check = () => updateActions.check()
  const install = () => updateActions.install()
  // Roll back and a picked version ask in a dialog of their own, which
  // says what happens to the open terminals.
  const rollback = () => updateActions.rollback(true)
  const terminals = useTerminalsOpen()
  const endsTerminals = terminalsEndText(terminals)
  // What an automatic install waits for follows while this is open (the
  // status is read more often then), and the open terminals with it.
  useEffect(() => watchUpdatesClosely(), [])
  const waitsFor = status?.waitingFor?.join('\n') ?? ''
  const seenWaits = useRef<string | null>(null)
  useEffect(() => {
    if (!status) return
    if (seenWaits.current !== null && seenWaits.current !== waitsFor) void readTerminals(true)
    seenWaits.current = waitsFor
  }, [status, waitsFor])
  /** Reads the picked version's signed manifest, then asks before installing. */
  const inspect = async (version: string, move = false) => {
    setFromMove(move)
    setInspecting(true)
    setPolicyError('')
    try {
      const c = await updatesApi.inspect(version)
      void readTerminals(true)
      if (!c.readable && !c.snapshot) setPolicyError(`${c.version} cannot read this Studio's data, and no saved copy it can read is kept, so it cannot be installed.`)
      else setPicked(c)
    } catch (e) { setPolicyError(errText(e)) } finally { setInspecting(false) }
  }

  const savePolicy = async (next: UpdatePolicy) => {
    if (!status) return
    const before = status.policy
    updateActions.showPolicy(next)
    setPolicyBusy(true)
    setPolicyError('')
    try {
      await updatesApi.savePolicy(next)
      onPolicySaved?.(next)
      // Another channel can have another latest version.
      if (next.channel !== before.channel) {
        setPolicyBusy(false)
        await check()
      }
    } catch (e) {
      updateActions.showPolicy(before)
      setPolicyError(errText(e))
    } finally {
      setPolicyBusy(false)
    }
  }

  if (flow.none) return null
  if (!status) return flow.readError ? <Callout tone="error">Could not read the update status: {flow.readError}</Callout> : null

  const { current, latest, policy } = status
  if (status.adminsOnly) {
    return (
      <section ref={section} id="settings-updates" className="settings-field" aria-labelledby="settings-updates-head">
        <div className="tool-group" id="settings-updates-head">Updates</div>
        <div className="query-actions" style={{ marginTop: 0, flexWrap: 'wrap' }}>
          <RunningVersion current={current} />
          <Button variant="ghost" size="sm" onClick={openWhatsNew}>What's new</Button>
        </div>
        {status.reason && <p className="muted key-note">{status.reason}</p>}
      </section>
    )
  }
  const underWay = isUnderWay(flow)
  const pickNotStarted = flow.notStarted?.kind === 'version' && <NotStarted flow={flow} />
  const checking = busy === 'check' || status.state === 'checking'
  const error = flow.error || policyError
  // Roll back's failure is said beside Roll back, not at the top.
  const rolledBack = rollbackFailed(flow)
  const releases = status.releases ?? []
  const others = (status.versions ?? []).filter(v => !v.current)
  const pickItems: SelectItem<string>[] = others.map(v => ({ value: v.version, label: `${v.version}${v.channel === 'preview' ? ' (Preview)' : ''}${v.newer ? '' : ', older'}` }))

  return (
    <section ref={section} id="settings-updates" className="settings-field" aria-labelledby="settings-updates-head">
      <div className="tool-group" id="settings-updates-head">Updates</div>
      <div className="query-actions" style={{ marginTop: 0, flexWrap: 'wrap' }}>
        <RunningVersion current={current} />
        <Button variant="secondary" size="sm" loading={checking} disabled={!!busy || policyBusy || underWay} onClick={() => void check()}>
          {checking ? 'Checking…' : 'Check now'}
        </Button>
        <span className="muted">
          {status.offline
            ? 'Offline; the Studio checks again later'
            : status.checkedAt ? `Last checked ${formatDateTime(status.checkedAt, 'short')}` : 'Not checked yet'}
        </span>
        <Button variant="ghost" size="sm" onClick={openWhatsNew}>What's new</Button>
      </div>

      {status.state === 'relaunch' ? (
        <Callout tone="info">
          <div className="reopen-note"><p>The new version is in place and runs once the app reopens.</p><ReopenApp /></div>
        </Callout>
      ) : status.reopen && (
        <Callout tone="info">
          <div className="reopen-note"><p>The update also changed the app's window, which updates when the app reopens.</p><ReopenApp /></div>
        </Callout>
      )}

      {status.mode === 'app' && status.moveToStable && (
        <Callout className="rag-banner" tone="info" title={`This is a Preview version; the newest Stable is ${status.moveToStable.version}`}
          action={<Button variant="secondary" size="sm" loading={inspecting} disabled={!!busy || policyBusy || underWay}
            onClick={() => void inspect(status.moveToStable!.version, true)}>Move to Stable</Button>}>
          <p className="muted key-note">Moving installs the older Stable version.</p>
          {fromMove && pickNotStarted}
        </Callout>
      )}

      {latest && status.available ? (
        <Callout className="rag-banner" tone="info"
          title={`Version ${latest.version} is available${status.mode === 'hosted' ? ` (${policy.channel === 'preview' ? 'Preview' : 'Stable'})` : ''}`}
          action={status.canInstall && !underWay
            ? <Button variant="primary" size="sm" loading={busy === 'install'} disabled={!!busy || policyBusy} onClick={() => void install()}>Update now</Button>
            : undefined}>
          <p className="muted key-note">
            {latest.publishedAt ? `Published ${formatDateTime(latest.publishedAt, 'date')}.` : null}
            {latest.url && <> <a href={latest.url} target="_blank" rel="noopener noreferrer">Release page</a></>}
          </p>
          {releases.length ? (
            <div className="changes-scroll">
              <ReleaseList releases={releases} />
            </div>
          ) : latest.notes?.trim() ? (
            <div className="md-body" style={{ maxHeight: 260, overflowY: 'auto', marginTop: 8, paddingRight: 8 }}>
              <Streamdown rehypePlugins={markdownRehypePlugins}>{latest.notes}</Streamdown>
            </div>
          ) : null}
          {status.canInstall && !underWay && <TerminalsEndNote />}
          {status.waitingFor?.length && policy.install === 'auto' && !underWay && !busy ? (
            <p className="muted key-note" data-testid="update-waits">
              It installs by itself once the Studio has been idle for ten minutes, and now waits for {listed(status.waitingFor)}. Update now installs it at once.
            </p>
          ) : null}
        </Callout>
      ) : status.checkedAt && status.state !== 'error' && !status.offline ? (
        <p className="muted key-note">This is the latest version{policy.channel === 'preview' ? ', Preview included' : ''}.</p>
      ) : null}

      <UpdateProgress flow={flow} />

      {!rolledBack && status.state === 'error' && status.error && <Callout className="rag-banner" tone="error">{status.error}</Callout>}
      {(error && !(rolledBack && flow.error)) && <Callout className="rag-banner" tone="error" live>{error}</Callout>}
      {status.autoHeld && !underWay && <Callout className="rag-banner" tone="warning">{status.autoHeld}</Callout>}
      {status.rolledBackFrom && !status.autoHeld && !underWay && <p className="muted key-note">You rolled back from {status.rolledBackFrom}, so it does not install by itself. Update now still does.</p>}

      {status.mode === 'hosted' && status.reason
        ? <Callout className="rag-banner" tone="info" title="Updates cannot be installed from here">{status.reason}</Callout>
        : !status.canInstall && status.reason && !(status.mode === 'package' && status.command) && <p className="muted key-note">{status.reason}</p>}
      {status.command && (
        <>
          <p className="muted key-note">{status.mode === 'package'
            ? (status.commandNote ?? 'To update, run this in a terminal, then quit and reopen ACTIVATE Studio:')
            : <>To update this copy, run these in its folder, then stop the Studio and start it again with <code>pnpm start</code>:</>}</p>
          <CopyCodeBlock className="mcp-snippet" text={status.command} label="update commands">{status.command}</CopyCodeBlock>
        </>
      )}

      <Field className="settings-field" controlFirst label="Check for updates automatically"
        description={status.mode === 'hosted'
          ? 'Every 15 minutes while one of its administrators has the Studio open.'
          : 'A minute after the Studio starts, then every 15 minutes, and when the window opens after a longer gap.'}>
        <Switch checked={policy.check} disabled={locked || policyBusy}
          onCheckedChange={v => void savePolicy({ ...policy, check: v })} />
      </Field>
      {status.mode === 'app' && (
        <Field className="settings-field" controlFirst label="Install updates automatically when idle"
          description="Installs a new version once nothing has run for ten minutes: no chat reply, indexing or transfer, and no program in an open terminal.">
          <Switch checked={policy.install === 'auto'} disabled={locked || !policy.check || policyBusy}
            onCheckedChange={v => void savePolicy({ ...policy, install: v ? 'auto' : 'manual' })} />
        </Field>
      )}
      <div className="settings-grid">
        <Field label="Channel" description="Preview gets new versions before Stable does; they are tested less and may be withdrawn.">
          <Select items={CHANNELS} value={policy.channel} disabled={locked || policyBusy}
            onValueChange={v => { if (v && v !== policy.channel) void savePolicy({ ...policy, channel: v }) }} />
        </Field>
      </div>
      {status.channelFromInstall && policy.channel === 'preview' && <p className="muted key-note">This Studio was first installed from a Preview, so it gets Previews. Change it here.</p>}

      {status.mode === 'app' && pickItems.length > 0 && (
        <div className="settings-grid">
          <Field label="Install a version" description="Any signed release on this channel, older ones included.">
            <div className="query-actions" style={{ marginTop: 0 }}>
              <Select items={pickItems} value={pick ?? null} placeholder="Choose a version" disabled={!!busy || policyBusy || underWay}
                onValueChange={v => setPick(v ?? null)} />
              <Button variant="secondary" size="sm" loading={inspecting} disabled={!pick || !!busy || policyBusy || underWay}
                onClick={() => pick && void inspect(pick)}>Install</Button>
            </div>
          </Field>
          {!fromMove && pickNotStarted}
        </div>
      )}
      {picked && (
        <ConfirmModal open onClose={() => setPicked(null)}
          title={`Install ${picked.version}?`}
          description={[pickDescription(picked, current.version, !!status.deployment), endsTerminals].filter(Boolean).join(' ')}
          confirmLabel="Install"
          onConfirm={() => { const c = picked; setPicked(null); void updateActions.installVersion(c.version, !c.readable, true) }} />
      )}

      {status.mode === 'app' && status.previous && (
        <div className="query-actions">
          <Button variant="secondary" disabled={!!busy || policyBusy || underWay} onClick={() => { void readTerminals(true); setConfirmRollback(true) }}>
            Roll back to {status.previous.version}
          </Button>
        </div>
      )}
      {flow.notStarted?.kind === 'rollback' && <NotStarted flow={flow} />}
      {/* Why Roll back did not happen, beside it, where it was pressed. */}
      {rolledBack && (flow.error || status.error) && <Callout className="rag-banner" tone="error" live>{flow.error || status.error}</Callout>}
      {status.previous && (
        <ConfirmModal open={confirmRollback} onClose={() => setConfirmRollback(false)}
          title={`Roll back to ${status.previous.version}?`}
          description={`Rolling back downloads version ${status.previous.version}${status.previous.size ? ` (${formatBytes(status.previous.size)})` : ''} from the release server again and installs it, so this computer needs to be online. The Studio then restarts on it. Its settings and conversations as they are now, newer ones included, are saved in a snapshot first, so nothing made since the update is lost. This page reloads when it is running.${endsTerminals ? ` ${endsTerminals}` : ''}`}
          confirmLabel="Roll back"
          onConfirm={rollback} />
      )}
    </section>
  )
}

/** Why a picked version or a roll back did not start, where it was pressed. */
function NotStarted({ flow }: { flow: UpdateFlow }) {
  const { kind, version } = flow.notStarted!
  const going = flow.waiting?.version ?? installTarget()
  return (
    <p className="key-note" role="status">
      {kind === 'rollback' ? 'Roll back' : `The install of ${version}`} did not start, because {going ? `an update to ${going}` : 'another update'} is already under way.
    </p>
  )
}

/** Words in a list: "a, b and c". */
function listed(words: string[]): string {
  return words.length < 2 ? (words[0] ?? '') : `${words.slice(0, -1).join(', ')} and ${words[words.length - 1]}`
}

function RunningVersion({ current }: { current: UpdatesStatus['current'] }) {
  return (
    <span>
      Version {current.version}
      {current.builtAt && <span className="muted">, built {formatDateTime(current.builtAt, 'date')}</span>}
    </span>
  )
}

/** An install or rollback under way: the download's progress, the checks,
 *  the restart, and a restart that did not come back in time. */
export function UpdateProgress({ flow, barClassName = 'settings-field' }: { flow: UpdateFlow; barClassName?: string }) {
  const { status, waiting } = flow
  const unsaved = useUnsavedPath()
  if (!status) return null
  const expected = waiting?.version ?? installTarget() ?? status.latest?.version ?? ''
  const progress = status.progress
  const percentKnown = !!progress?.total
  return (
    <>
      {status.state === 'downloading' && !waiting && (
        <ProgressBar className={barClassName} label={`Downloading version ${expected}`}
          value={percentKnown ? progress!.bytes : null} max={progress?.total ?? undefined}
          detail={progress ? (percentKnown ? `${formatBytes(progress.bytes)} of ${formatBytes(progress.total!)}` : formatBytes(progress.bytes)) : undefined} />
      )}
      {status.state === 'verifying' && !waiting && <p className="key-note"><Loader inline size={14} label="Checking the download's signature and checksum" /></p>}
      {status.state === 'installing' && !waiting && !status.heldForText && <p className="key-note"><Loader inline size={14} label={`Installing version ${expected}`} /></p>}
      {status.state === 'installing' && !waiting && status.heldForText && (
        <p className="key-note" role="status">
          {unsaved && inWindowsAppWindow()
            ? `Version ${expected} is ready. The app closes to install it once your changes to ${unsaved.split('/').pop()} are saved or discarded.`
            : `Version ${expected} is ready. It installs once the changes open in the app's window are saved or discarded.`}
        </p>
      )}
      {waiting?.held ? (
        <p className="key-note" role="status">
          {waiting.version ? `Version ${waiting.version}` : 'The new version'} is running. This page reloads once your changes
          to {(unsaved ?? '').split('/').pop()} are saved or discarded.
        </p>
      ) : waiting && !waiting.timedOut && (
        <div className="key-note">
          <Loader inline size={14} label="Restarting…" />
          <p className="muted key-note">This page reloads when {waiting.version ? `version ${waiting.version}` : 'the new version'} is running.</p>
        </div>
      )}
      {waiting?.timedOut && (
        <Callout className="rag-banner" tone="error" live
          title={`${waiting.version ? `Version ${waiting.version}` : 'The new version'} did not start within three minutes`}
          action={<Button variant="secondary" size="sm" onClick={reloadPage}>Reload</Button>}>
          {status.deployment
            ? 'The Studio may have gone back to the version it had. Reload the page to see which version is running, or start it again as it was started (launched by its workflow: launch the workflow again).'
            : 'The app may have gone back to the version it had. Reload the page to see which version is running, or quit and reopen the app.'}
        </Callout>
      )}
    </>
  )
}
