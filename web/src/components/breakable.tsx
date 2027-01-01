import { Children, Fragment, cloneElement, isValidElement, type ReactNode } from 'react'

/**
 * Text that may wrap after a path's separators (/ _ . -) and nowhere else
 * inside a word. A file path in a narrow table column then breaks between
 * its parts ("reports/" "site-" "survey-" "notes.md") where it used to break
 * anywhere, mid word; <wbr> adds the chance to break without adding a
 * character, so copying the text gives it back unchanged. Strings nested in
 * elements (a link's label inside a span) are handled too.
 */
const SEP = /(?<=[/_.\\-])(?=[^/_.\\-])/

function breakString(s: string, key: string): ReactNode {
  if (s.length < 12 || !SEP.test(s)) return s
  const parts = s.split(SEP)
  return parts.map((p, i) => <Fragment key={`${key}-${i}`}>{p}{i < parts.length - 1 && <wbr />}</Fragment>)
}

export function breakable(children: ReactNode, key = 'b'): ReactNode {
  return Children.map(children, (c, i) => {
    if (typeof c === 'string') return breakString(c, `${key}${i}`)
    if (isValidElement<{ children?: ReactNode }>(c) && c.props.children !== undefined) {
      return cloneElement(c, undefined, breakable(c.props.children, `${key}${i}-`))
    }
    return c
  })
}

/** A path that breaks after a folder, or a - or _ in a name, before it does
 *  inside a word, and never in a file's ending or just before it. A short one
 *  fits on a line everywhere and stays one piece of text. */
export function PathText({ path }: { path: string }) {
  if (path.length <= 24) return <>{path}</>
  const parts = path.split(/(?<=[/_-])(?=[^/_-])/)
  const last = parts.pop() ?? ''
  const end = /[^.]{0,3}(?:\.[A-Za-z0-9]{1,6}){1,2}$/.exec(last)?.[0] ?? ''
  return <>
    {parts.map((p, i) => <Fragment key={i}>{p}<wbr /></Fragment>)}
    {last.slice(0, last.length - end.length)}{end && <span className="path-end">{end}</span>}
  </>
}
