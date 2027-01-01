import { type ComponentProps, useEffect, useMemo, useState } from 'react'
import { type PluginConfig, Streamdown } from 'streamdown'
import { normalizeMath } from '../mathDelimiters'
import { markdownRehypePlugins } from '../ownOriginImages'

// KaTeX and its stylesheet load only once a file holds math, so the viewer
// costs nothing more for the rest. A failed load is forgotten, so the next
// file tries again.
let mathPlugins: PluginConfig | undefined
let mathLoad: Promise<void> | undefined

function loadMath(): Promise<void> {
  mathLoad ??= Promise.all([import('@streamdown/math'), import('katex/dist/katex.min.css')])
    .then(([{ math }]) => { mathPlugins = { math } })
    .catch(() => { mathLoad = undefined })
  return mathLoad
}

const HAS_MATH = /\$|\\[([]/

/**
 * Markdown in the Library viewer (a saved chat is a Markdown file there),
 * with its math typeset: \( \), \[ \], $$ and single dollars shaped like
 * math. Every line stays where it was, so a task box still edits its own
 * line; a display block that would need lines of its own, such as \[ with
 * a formula after it on the same line, shows as written. Until KaTeX has
 * loaded, the text shows as Markdown with its math as written.
 */
export function MathMarkdown({ children, ...props }: Omit<ComponentProps<typeof Streamdown>, 'children' | 'plugins'> & { children: string }) {
  const wantsMath = HAS_MATH.test(children)
  const [, setLoaded] = useState(() => !!mathPlugins)
  useEffect(() => {
    if (!wantsMath || mathPlugins) return
    let live = true
    void loadMath().then(() => { if (live) setLoaded(true) })
    return () => { live = false }
  }, [wantsMath])
  const ready = wantsMath && !!mathPlugins
  const text = useMemo(() => (ready ? normalizeMath(children, { keepLines: true }) : children), [ready, children])
  // Streamdown keeps what it first drew, so the math is a new one.
  return <Streamdown key={ready ? 'math' : 'text'} rehypePlugins={markdownRehypePlugins} {...props} {...(ready ? { plugins: mathPlugins } : {})}>{text}</Streamdown>
}
