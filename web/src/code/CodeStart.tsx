import { type ReactNode, useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { type SignIn, signInBlocks, SignInMark } from '../pwcode/signIn'
import {
  canStartHere,
  machineChip,
  machineMenu,
  machinesById,
  type PwCodeMachine,
  type PwCodePanel,
  type PwCodeStartLocation,
  type PwCodeStartMachine,
  type PwCodeStartPermission,
  type PwCodeStartScreen,
  type PwCodeStartSession,
  sessionClock,
  sessionKey,
  sessionLabel,
  shortlistMark,
  spansMachines,
  startControls,
  startShortlist,
  triageSessions,
  useCompactAgo,
  useStartLocation,
  useStartModel,
  useStartPermissionMode,
  useStartScreen,
  useStartSession,
  useTranscriptWords,
  waitingQuestions,
  waitingSince,
} from '@parallelworks/piko'
import { ActionMenu, Loader, LoadingRegion, type MenuEntry, menuDivider, Section, Skeleton, StatusDot, toast } from '@parallelworks/ui'
import {
  type ApprovalAnswerValue,
  ApprovalBlock,
  ChatInput,
  type ChatInputHandle,
  ChatStage,
  type ComposerRecall,
  NoticeCard,
  PermissionPicker,
  StageList,
  StageListRowContent,
  stageListRowClassName,
  useChat,
} from '@parallelworks/ui/ai'
import { ChevronDownIcon, ChevronRightIcon, TagIcon } from '@parallelworks/ui/icons'
import { useTranslations } from 'use-intl'
import { useMachineLook } from '../machines'
import { MachineLabel } from '../components/MachineLabel'
import { SystemChip } from '../components/SystemChip'
import { describeError } from '../pwcode/PWCodeSession'
import { ComposerImages } from '../pwcode/session/ComposerImages'
import { useComposerImages } from '../pwcode/session/useComposerImages'
import { type PageSession, pwCodePage, setToolsChoice, startedWell } from './api'
import { AgentModelControls, useLastAgentModel } from './AgentModelControls'
import { DirectoryPicker } from './DirectoryPicker'
import { RemoteStartHere } from './RemoteStartHere'
import { isStudioMachine, studioMachineName, studioMachineTip } from './studioMachine'
import { addsTools, asksTools, type MachineToolsControl, ToolsChoice, ToolsMark, ToolsMarkButton } from './machineTools'
import { HowSessionsAppear, MachineIcon, SessionMark, type Translate, useCodeGroups, useStartAccount, useStartEffort, useStartMachine, useStartMode } from './parts'

/**
 * A new session, as PW Code on the web starts one (its AgentsStart): the
 * composer with the machine, the folder, the permission mode (held to the
 * machine's remote ceiling), the model and the effort; under it what waits
 * on the person, answered in place, and the sessions to pick back up. A
 * session started here opens in the page's pane.
 */

export type Machine = PwCodeStartMachine & PwCodeMachine & {
  /** This Studio's own machine (server-go codesessions.StudioHome). */
  studioHome?: boolean
  runsAs?: string
  /** Whether pw code there is signed in to ACTIVATE, where the Studio
   *  asked (pwcode/signIn.tsx). */
  signIn?: SignIn
  /** piko on this computer is kept as not answering now (server-go pwcode
   *  silent.go), and whether the Studio's endpoint daemon answers meanwhile. */
  notAnswering?: boolean
  endpointAnswers?: boolean
}

/** A session being started: where, and its first message. */
export interface Starting {
  machine: string; folder: string; prompt: string
  /** Its icon. */
  on?: Machine
  /** The Studio's tools are added there first. */
  tools?: boolean
}

export function CodeStart({ onOpen, onStarting, onStarted, tools, top }: {
  onOpen: (s: Pick<PageSession, 'machineId' | 'id'> & { archivedAt?: string | null }) => void
  /** A start was sent (what), or ended without a session (null). */
  onStarting?: (s: Starting | null) => void
  onStarted: (machine: string, id: string) => void
  /** The Studio's tools on the machines. */
  tools: MachineToolsControl
  /** Above the composer: the session a link named. */
  top?: (answer: PwCodeStartScreen['answer']) => ReactNode
}) {
  const t = useTranslations('agents')
  const { data, error } = pwCodePage.useSessions()
  const { compact } = useCompactAgo()
  const machines = useMemo(() => (data?.machines ?? []) as Machine[], [data])
  const sessions = useMemo(() => data?.sessions ?? [], [data])
  const saved = useStartMachine()
  // Nothing picked yet: this Studio's own machine, where it takes a start.
  const home = machines.find(m => isStudioMachine(m) && canStartHere(m))?.id
  const location = useStartLocation(machines, sessions, saved.saved || !home ? saved : { ...saved, saved: home })
  const screen = useStartScreen(pwCodePage, { location, describeError })
  const startMode = useStartPermissionMode(useStartMode(), location.machine)
  const machineById = useMemo(() => machinesById(machines), [machines])
  const triage = useMemo(() => triageSessions(sessions, machineById), [sessions, machineById])
  const shortlist = startShortlist(triage)
  const multiMachine = spansMachines(sessions)

  if (screen.failed) {
    return (
      <div data-testid="agents-list-error" className="code-start-failed">
        {/* As the list beside it says it: the package's words are by its code alone. */}
        <NoticeCard tone="danger">{describeError(error) || 'The Studio could not list your piko sessions.'}</NoticeCard>
      </div>
    )
  }
  return (
    <ChatStage heading={t('start.heading')} subheading={t('start.subheading')}>
      {top && <div className="code-start-top">{top(screen.answer)}</div>}
      {screen.showComposer
        ? <Composer location={location} finding={screen.loading} permission={startMode} tools={tools} onStarting={onStarting} onStarted={onStarted} t={t} />
        : <>
            <p data-testid="agents-start-none" className="code-start-none">No machine allows remote session start yet. In piko on a machine you use, run /settings and turn on Allow remote session start, and it is listed here.</p>
            <RemoteStartHere />
          </>}
      <div className="code-start-below">
        {screen.loading && <ShortlistLoading t={t} />}
        {screen.explainEmpty && <HowSessionsAppear />}
        {triage.blocked.length > 0 && (
          <NeedsYou sessions={triage.blocked} machineById={machineById} showMachine={multiMachine} compact={compact} onAnswer={screen.answer} onOpen={onOpen} t={t} />
        )}
        {shortlist.length > 0 && (
          <StageList testId="agents-shortlist" flush>
            {shortlist.map(s => {
              const machine = machineById.get(s.machineId)
              const mark = shortlistMark(s, machine, t)
              return (
                <li key={sessionKey(s)}>
                  <button type="button" data-testid="agents-session-row" className={stageListRowClassName} onClick={() => onOpen(s)}>
                    <StageListRowContent
                      leading={mark && <SessionMark session={s} machine={machine} size="row" label={mark.label} />}
                      label={sessionLabel(s, t)}
                      meta={<>{multiMachine && machine && <MachineName machine={machine} />}<span>{sessionClock(s, compact)}</span></>}
                    />
                  </button>
                </li>
              )
            })}
          </StageList>
        )}
      </div>
    </ChatStage>
  )
}

/** Each session that waits on the person shows what it waits on, answered
 *  in place; its title opens the session. */
function NeedsYou({ sessions, machineById, showMachine, compact, onAnswer, onOpen, t }: {
  sessions: PageSession[]
  machineById: Map<string, PwCodeMachine>
  showMachine: boolean
  compact: (iso: string | undefined) => string
  onAnswer: PwCodeStartScreen['answer']
  onOpen: (s: Pick<PageSession, 'machineId' | 'id'> & { archivedAt?: string | null }) => void
  t: Translate
}) {
  const words = useTranscriptWords()
  const answer = async (s: PageSession, approvalId: string, value: ApprovalAnswerValue) => {
    const refused = await onAnswer(s, approvalId, value)
    if (refused) toast.error(refused)
  }
  return (
    <Section title={t('dash.needsYou')} collapsible={false}>
      <ul className="code-needs">
        {sessions.map(s => {
          const { questions, inSession } = waitingQuestions(s, words, t)
          const machine = machineById.get(s.machineId)
          return (
            <li key={sessionKey(s)}>
              <NoticeCard tone="warning" testId="agents-needs-row">
                <button type="button" className="code-needs-head" onClick={() => onOpen(s)}>
                  <StatusDot variant="warning" size={6} pulse />
                  <span className="code-needs-title">{sessionLabel(s, t)}</span>
                  {showMachine && machine && <MachineName machine={machine} muted />}
                  <span className="code-needs-when">{t('dash.waitingFor', { when: compact(waitingSince(s)) })}</span>
                  <ChevronRightIcon className="code-needs-chevron" />
                </button>
                {inSession === null
                  ? <div>{questions.map(part => <ApprovalBlock key={part.id} part={part} onApprovalAnswer={(id, value) => void answer(s, id, value)} />)}</div>
                  : <p className="code-needs-in muted">{inSession}</p>}
              </NoticeCard>
            </li>
          )
        })}
      </ul>
    </Section>
  )
}

const SHORTLIST_SKETCH = ['52%', '36%', '44%']

function ShortlistLoading({ t }: { t: Translate }) {
  return (
    <LoadingRegion label={t('sidebar.loading')}>
      <StageList testId="agents-shortlist-loading" flush>
        {SHORTLIST_SKETCH.map(width => (
          <li key={width}><span className="code-sketch-row"><Skeleton width={width} height={12} /><Skeleton width={24} height={10} /></span></li>
        ))}
      </StageList>
    </LoadingRegion>
  )
}

/** A machine's name after its icon. */
function MachineName({ machine, muted = false }: { machine: PwCodeMachine; muted?: boolean }) {
  return <MachineLabel machine={machine} className={`code-mono${muted ? ' muted' : ''}`} />
}

/** The machine menu: each with its icon and the mark of the Studio's tools,
 *  then what can be done with them on the one chosen. */
export function machineMenuEntries(location: PwCodeStartLocation<Machine>, t: Translate, tools: MachineToolsControl): MenuEntry[] {
  const menu = machineMenu(location, t)
  const byId = machinesById([...location.startable, ...location.down])
  const icon = (id: string) => {
    const machine = byId.get(id)
    return machine && <MachineIcon machine={machine} />
  }
  // This Studio's own machine by its name and what it is, first.
  const named = (id: string, label: string) => {
    const machine = byId.get(id)
    return machine ? studioMachineName(machine) : label
  }
  const ours = (id: string) => isStudioMachine(byId.get(id))
  const up = menu.startable.map(m => {
    const v = tools.view(byId.get(m.id))
    const what = ours(m.id) ? `${m.description}, runs as you` : m.description
    const signIn = byId.get(m.id)?.signIn
    const unsigned = signInBlocks(signIn)
    const said = v ? `${what}, ${v.on ? 'with' : 'without'} this Studio's tools` : what
    return {
      label: named(m.id, m.label),
      // The marks are only seen: the words are the row's.
      description: unsigned ? `${said}, ${signIn?.label || 'piko not signed in to ACTIVATE'}` : said,
      icon: icon(m.id), checked: m.checked, onClick: () => menu.pick(m.id),
      ...(v || unsigned ? { badge: <>{unsigned && <SignInMark />}{v && <ToolsMark on={v.on} />}</> } : {}),
      ours: ours(m.id),
    }
  })
  const own = tools.entries(location.machine)
  const down = menu.down.map(m => {
    const why = ours(m.id) ? byId.get(m.id)?.error : undefined
    return { label: named(m.id, m.label), description: why ?? m.description, icon: icon(m.id), disabled: true, onClick: () => menu.pick(m.id), ours: ours(m.id) }
  })
  const plain = ({ ours: _, ...e }: { ours: boolean } & MenuEntry): MenuEntry => e
  // One that takes no start stays first too, saying why.
  const lead = [...up.filter(e => e.ours), ...down.filter(e => e.ours)].map(plain)
  const startable = up.filter(e => !e.ours).map(plain)
  const unavailable = down.filter(e => !e.ours).map(plain)
  const rest = own.length ? [menuDivider, ...own] : []
  if (menu.downLabel === undefined || unavailable.length === 0) return [...lead, ...startable, ...unavailable, ...rest]
  return [...lead, ...startable, menuDivider, { label: menu.downLabel, items: unavailable }, ...rest]
}

export function MachineChip({ finding, machine, pending, items, t, here }: {
  finding: boolean
  machine: Machine | undefined
  /** The workspace the start waits for while it starts. */
  pending?: Machine | undefined
  items: MenuEntry[]
  t: Translate
  /** What the Studio's own machine is called where the chip reads as part
   *  of a sentence, in place of its name. */
  here?: string
}) {
  const chip = machineChip(machine, t, finding, !!pending)
  const look = useMachineLook(machine ?? {})
  // "this computer" in a sentence needs no picture of it.
  const icon = machine ? !(here && isStudioMachine(machine)) && <MachineIcon machine={machine} /> : chip.waiting && <Loader inline decorative size={12} />
  const host = machine && look.known && look.title !== machine.name ? look.title : undefined
  const ours = studioMachineTip(machine)
  const title = ours ? [ours, host].filter(Boolean).join(' ') : host
  return (
    <SystemChip finding={finding} label={chip.label} text={machine && !finding ? (here && isStudioMachine(machine) ? here : studioMachineName(machine)) : chip.text} title={title} icon={icon} items={items}
      testId="agents-machine-chip" findingTestId="agents-finding-machines" />
  )
}

interface StartGroup {
  groups: { id: string; name: string }[]
  /** None until one is picked, and none on a machine whose pw predates groups. */
  group: { id: string; name: string } | undefined
  /** Why the machine takes no group. */
  blocked: string | undefined
  pick: (id: string | null) => void
}

function useStartGroup(machine: Machine | undefined, t: Translate): StartGroup {
  const { groups } = useCodeGroups()
  const [picked, setPicked] = useState<string | null>(null)
  const blocked = machine && !machine.sessionGroups ? t('sidebar.groupsNeedUpdate', { machine: machine.name }) : undefined
  return { groups, group: blocked ? undefined : groups.find(g => g.id === picked), blocked, pick: setPicked }
}

/** Names the group the session starts in, and opens the person's groups, once
 *  they have one. */
function GroupChip({ start: { groups, group, blocked, pick }, t }: { start: StartGroup; t: Translate }) {
  if (groups.length === 0) return null
  const label = t('start.chooseGroup')
  const none = t('start.noGroup')
  const items: MenuEntry[] = [
    { label: none, checked: !group, onClick: () => pick(null) },
    menuDivider,
    ...groups.map(g => ({ label: g.name, checked: g === group, disabled: !!blocked, onClick: () => pick(g.id) })),
  ]
  return (
    <ActionMenu
      label={label}
      items={items}
      align="start"
      header={blocked && <p className="code-group-blocked muted">{blocked}</p>}
      trigger={
        <button type="button" aria-label={label} data-testid="agents-group-chip" className="code-chip">
          <TagIcon aria-hidden className="code-chip-caret" />
          <span className="code-chip-group">{group?.name ?? none}</span>
          <ChevronDownIcon className="code-chip-caret" aria-hidden />
        </button>
      }
    />
  )
}

/** Takes a prompt held for the workspace back into the box, while there is one. */
function heldRecall(starter: PwCodeStartSession): ComposerRecall | undefined {
  if (starter.held === null && !starter.heldFailed) return undefined
  return {
    available: true,
    take: async () => {
      const text = starter.takeHeld()
      return text === null ? [] : [{ text }]
    },
  }
}

function Composer({ location, finding, permission, tools, onStarting, onStarted, t }: {
  location: PwCodeStartLocation<Machine>
  finding: boolean
  permission: PwCodeStartPermission
  tools: MachineToolsControl
  onStarting?: (s: Starting | null) => void
  onStarted: (machine: string, id: string) => void
  t: Translate
}) {
  const { machine, directories, directory } = location
  const { selectedProvider, selectedAllocation, models, hasLoadedModels } = useChat()
  const [panel, setPanel] = useState<PwCodePanel | null>(null)
  const last = useLastAgentModel()
  const settings = useStartModel(pwCodePage, {
    machine,
    platform: { models: hasLoadedModels ? models : undefined, model: selectedProvider, allocation: selectedAllocation },
    last: last.last,
    account: useStartAccount(machine?.id),
    handedOff: false,
  })
  const { model, allocation, account } = settings
  const { saved: effort, remember: rememberEffort } = useStartEffort()
  const [imageError, setImageError] = useState('')
  const onImageError = useCallback((text: string) => setImageError(text), [])
  const images = useComposerImages({ api: pwCodePage, messages: undefined, onError: onImageError })
  const input = useRef<ChatInputHandle>(null)
  const startGroup = useStartGroup(machine, t)
  const starter = useStartSession(pwCodePage, {
    machine,
    directory,
    mode: permission.mode,
    model,
    effort,
    allocation,
    account,
    images: { count: images.images.length, saveTo: images.saveTo },
    pending: location.pending?.id,
    group: startGroup.group?.id,
    onGroupRefused: refusal => toast.error(describeError(refusal)),
    onStarted: (on, id) => { startedWell(id); onStarted(on, id) },
  })
  const toolsThere = tools.view(machine)
  // A prompt held for a workspace starts as it answers, before the choice was
  // ever seen: nothing is added there for it.
  const asks = starter.held === null && asksTools(toolsThere, machine)
  const [unticked, setUnticked] = useState<Record<string, boolean>>({})
  const ticked = !!machine && !unticked[machine.id]
  useEffect(() => {
    const id = machine?.id
    if (!id) return
    setToolsChoice(id, asks ? ticked : undefined)
    return () => setToolsChoice(id, undefined)
  }, [machine?.id, asks, ticked])
  const { heldFailed } = starter
  // A held prompt whose start failed goes back in the box, as one that fails at once does.
  useEffect(() => {
    if (heldFailed) void input.current?.recall({ focus: false })
  }, [heldFailed])
  // A held prompt leaves the box open, so it can be taken back as a queued message is.
  const valid = starter.ready || starter.canHold || (starter.held !== null && !starter.starting)
  const { disabled, canStart } = startControls(machine, starter.starting)
  const claudeReady = !!machine?.claudeCodeAllowed && !!machine?.claudeInstalled
  return <>
    <ChatInput
      ref={input}
      allowEmpty
      attachments={false}
      files={images.files}
      tools={false}
      requireModel={false}
      recall={heldRecall(starter)}
      onSend={async prompt => {
        setImageError('')
        // Held until the workspace answers: nothing is starting yet.
        if (!starter.ready) return starter.start(prompt)
        // The page says where it is starting from the first moment; a start
        // that fails comes back here, with the message and the reason.
        onStarting?.({ machine: machine?.name ?? '', folder: directory, prompt, on: machine, tools: asks ? ticked : addsTools(toolsThere) })
        let took: Awaited<ReturnType<typeof starter.start>> | undefined
        try { took = await starter.start(prompt) } finally {
          if (!took) onStarting?.(null)
          // What the start kept or did of the machine's tools.
          void tools.reload()
        }
        return took
      }}
      disabled={!valid}
      placeholder={t('start.composerPlaceholder')}
      inputLabel={t('start.composerPlaceholder')}
      sendLabel={t('start.startButton')}
      sendTestId="agents-start-button"
      notices={
        <>
          {starter.held !== null && <NoticeCard testId="agents-start-held" onDismiss={() => void input.current?.recall()}>{t('start.heldCard')}</NoticeCard>}
          {(starter.blocked !== null || (starter.error !== null && starter.error !== undefined)) && (
            <NoticeCard tone="danger" testId="agents-start-error">{starter.blocked ?? describeError(starter.error)}</NoticeCard>
          )}
          {imageError && <NoticeCard tone="danger" testId="agents-image-error" onDismiss={() => setImageError('')}>{imageError}</NoticeCard>}
          <ComposerImages images={images.images} onRemove={images.remove} disabled={disabled.images} />
        </>
      }
      context={
        <>
          <MachineChip finding={finding} machine={machine} pending={location.pending} items={machineMenuEntries(location, t, tools)} t={t} />
          {machine && <ToolsMarkButton machine={machine} control={tools} mode={permission.mode} />}
          {machine && <DirectoryPicker key={machine.id} machine={machine} directory={directory} recents={directories} onPick={location.pickDirectory} />}
          <GroupChip start={startGroup} t={t} />
        </>
      }
      settingsLeft={<div className="chat-line"><PermissionPicker mode={permission.mode} ceiling={permission.ceiling} accepted={permission.accepted} onPick={permission.pick} /></div>}
      settingsRight={
        <AgentModelControls
          key={machine?.id}
          api={pwCodePage}
          machine={machine?.id ?? ''}
          machineName={machine?.name}
          claudeReady={claudeReady}
          canStart={canStart}
          model={{ value: model, onChange: settings.pickModel, disabled: disabled.model }}
          effort={{ value: effort, onChange: rememberEffort, disabled: disabled.effort }}
          allocation={{ value: allocation, onChange: settings.pickAllocation, disabled: disabled.allocation }}
          account={account}
          panel={panel}
          onPanelChange={open => setPanel(open ? 'models' : null)}
        />
      }
    />
    {asks && toolsThere?.tools && machine && (
      <ToolsChoice tools={toolsThere.tools} checked={ticked} disabled={starter.starting} onChange={on => setUnticked(u => ({ ...u, [machine.id]: !on }))} />
    )}
  </>
}
