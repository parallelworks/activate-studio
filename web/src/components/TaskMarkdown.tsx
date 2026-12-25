import { createContext, type ComponentProps, useContext, useMemo, useRef, useState } from 'react'
import { defaultRehypePlugins } from 'streamdown'
import { MathMarkdown } from './MathMarkdown'
import { withOwnOriginImages } from '../ownOriginImages'

/** Where a task list item starts in the Markdown source, from 1. */
export interface TaskAt { line: number; column: number }

const ItemAt = createContext<TaskAt | null>(null)
const Ticks = createContext<{ busy: boolean; tick: (at: TaskAt, done: boolean) => Promise<boolean> }>({ busy: true, tick: async () => false })

type Node = { position?: { start: { line: number; column: number } } }

type HastNode = Node & { type: string, tagName?: string, properties?: Record<string, unknown>, children?: HastNode[] }

/** Puts where each list item starts on the item, as a property, just before
 *  rehype-harden, which (from 1.1.12) drops the positions nodes carry. After
 *  rehype-sanitize, which drops a property it does not know. */
function rehypeItemStarts() {
  return (tree: HastNode) => {
    const walk = (n: HastNode) => {
      if (n.type === 'element' && n.tagName === 'li' && n.position) {
        const { line, column } = n.position.start
        n.properties = { ...n.properties, dataItemAt: `${line}:${column}` }
      }
      n.children?.forEach(walk)
    }
    walk(tree)
  }
}
// With the step that blocks an image of the Studio's own address (ownOriginImages).
const rehypePlugins = withOwnOriginImages(defaultRehypePlugins, [rehypeItemStarts])

/** Where an item starts: from its node, or the property rehypeItemStarts put on it. */
function startOf(node: Node | undefined, itemAt: unknown): TaskAt | undefined {
  if (node?.position) return node.position.start
  const m = typeof itemAt === 'string' ? /^(\d+):(\d+)$/.exec(itemAt) : null
  return m ? { line: Number(m[1]), column: Number(m[2]) } : undefined
}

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
    li: ({ node, className, children, 'data-item-at': itemAt, ...props }: ComponentProps<'li'> & { node?: Node, 'data-item-at'?: string }) => {
      const at = startOf(node, itemAt)
      const li = <li className={['py-1 [&>p]:inline', className].filter(Boolean).join(' ')} data-streamdown="list-item" {...props}>{children}</li>
      return at ? <ItemAt.Provider value={{ line: at.line, column: at.column }}>{li}</ItemAt.Provider> : li
    },
    input: ({ node: _node, ...props }: ComponentProps<'input'> & { node?: Node }) =>
      props.type === 'checkbox' ? <TaskBox checked={!!props.checked} /> : <input {...props} />,
  }), [])
  return (
    <Ticks.Provider value={ticks}>
      <MathMarkdown mode="static" components={components} rehypePlugins={rehypePlugins}>{text}</MathMarkdown>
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
