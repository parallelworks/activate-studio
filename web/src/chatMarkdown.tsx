import type { ComponentProps } from 'react'
import { ChatMarkdownLink } from './chatLinks'
import { citedMarkdown } from './citedPaths'
import { EmbedFrame } from './components/EmbedFrame'
import { LibraryImage, isLibrarySource } from './components/LibraryImage'

/** An image in a reply. A same-origin /?embed= source is a live viewer
 *  (a session, a DAG, a 3D model) the server put in the reply, a library
 *  file may be gone by the time the reply is read again, and anything else
 *  is a plain image. */
function ChatMarkdownImage({ node: _node, ...props }: ComponentProps<'img'> & { node?: unknown }) {
  return typeof props.src === 'string' && props.src.startsWith('/?embed=') ? (
    <EmbedFrame src={props.src} title={String(props.alt ?? 'embedded viewer')} />
  ) : isLibrarySource(props.src) ? (
    <LibraryImage {...props} />
  ) : (
    <img {...props} />
  )
}

/**
 * ChatProvider's markdownComponents, made once. The markdown renderer
 * rebuilds its tags whenever this object changes, and a tag whose
 * component changes is a new element: made inside the chat view, every
 * redraw of the chat (a configuration refresh every 15 seconds) remounted
 * each reply's images, and an embedded session or 3D model reloaded and
 * lost what the person had done in it.
 */
export const CHAT_MARKDOWN = {
  // Inline code and text, with the library files they name as links.
  ...citedMarkdown,
  // A link to a place in the Studio opens in this tab, and says so.
  a: ChatMarkdownLink,
  img: ChatMarkdownImage,
}
