import { createContext, type ComponentProps, useContext, useMemo, useRef, useState } from 'react'
import { MathMarkdown } from './MathMarkdown'

/** Where a task list item starts in the Markdown source, from 1. */
export interface TaskAt { line: number; column: number }

const ItemAt = createContext<TaskAt | null>(null)
const Ticks = createContext<{ busy: boolean; tick: (at: TaskAt, done: boolean) => Promise<boolean> }>({ busy: true, tick: async () => false })

type Node = { position?: { start: { line: number; column: number } } }

/**
 * Markdown whose task list boxes (`- [ ]`, `- [x]`) can be ticked and
 * unticked. Each box knows the line its item starts on, read in one pass
 * over the whole text (static, where the streaming renderer would count
 * lines from each block), and `onTick` changes that line. A box shows its
 * new state at once and goes back should the save not be made.
 */
export function TaskMarkdown({ text, busy, onTick }: {
  text: string
  busy: boolean
  /** Whether the change was saved. */
  onTick: (at: TaskAt, done: boolean) => Promise<boolean>
}) {
  const tick = useRef(onTick)
  tick.current = onTick
  const ticks = useMemo(() => ({ busy, tick: (at: TaskAt, done: boolean) => tick.current(at, done) }), [busy])
  const components = useMemo(() => ({
    // As Streamdown draws a list item, with where it starts for its box.
    li: ({ node, className, children, ...props }: ComponentProps<'li'> & { node?: Node }) => {
      const at = node?.position?.start
      const li = <li className={['py-1 [&>p]:inline', className].filter(Boolean).join(' ')} data-streamdown="list-item" {...props}>{children}</li>
      return at ? <ItemAt.Provider value={{ line: at.line, column: at.column }}>{li}</ItemAt.Provider> : li
    },
    input: ({ node: _node, ...props }: ComponentProps<'input'> & { node?: Node }) =>
      props.type === 'checkbox' ? <TaskBox checked={!!props.checked} /> : <input {...props} />,
  }), [])
  return (
    <Ticks.Provider value={ticks}>
      <MathMarkdown mode="static" components={components}>{text}</MathMarkdown>
    </Ticks.Provider>
  )
}

function TaskBox({ checked }: { checked: boolean }) {
  const at = useContext(ItemAt)
  const { busy, tick } = useContext(Ticks)
  const [on, setOn] = useState(checked)
  if (!at) return <input type="checkbox" checked={checked} disabled readOnly />
  return (
    <input
      type="checkbox"
      className="md-task"
      checked={on}
      disabled={busy}
      title={on ? 'Done. Untick to mark it not done; the file is saved.' : 'Tick to mark it done; the file is saved.'}
      onChange={e => {
        const done = e.target.checked
        setOn(done)
        void tick(at, done).then(ok => { if (!ok) setOn(!done) })
      }}
    />
  )
}
