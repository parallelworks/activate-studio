// The editor a text file is edited in (TextEditor). It is loaded the first
// time a file is edited, so the app's first script does not carry it, and
// each language's highlighting is loaded when a file of it is opened.
import { Compartment, EditorState, type Extension } from '@codemirror/state'
import {
  EditorView, crosshairCursor, drawSelection, highlightActiveLine, highlightActiveLineGutter,
  highlightSpecialChars, keymap, lineNumbers, rectangularSelection,
} from '@codemirror/view'
import { defaultKeymap, history, historyKeymap, indentWithTab } from '@codemirror/commands'
import {
  HighlightStyle, StreamLanguage, bracketMatching, indentOnInput, syntaxHighlighting,
} from '@codemirror/language'
import { highlightSelectionMatches, openSearchPanel, search, searchKeymap } from '@codemirror/search'
import { tags as t } from '@lezer/highlight'
import type { CodeLanguage } from './codeLanguage'

export interface CodeEditor {
  /** The text as it stands. */
  text(): string
  focus(): void
  /** Long lines wrap, or scroll sideways. */
  wrap(on: boolean): void
  /** Opens find and replace. */
  find(): void
  destroy(): void
}

/** Each language's highlighting, loaded when a file of it is opened. */
export async function languageSupport(lang: CodeLanguage): Promise<Extension> {
  switch (lang) {
    case 'markdown': return (await import('@codemirror/lang-markdown')).markdown()
    case 'json': return (await import('@codemirror/lang-json')).json()
    case 'yaml': return (await import('@codemirror/lang-yaml')).yaml()
    case 'python': return (await import('@codemirror/lang-python')).python()
    case 'go': return (await import('@codemirror/lang-go')).go()
    case 'javascript': return (await import('@codemirror/lang-javascript')).javascript({ jsx: true })
    case 'typescript': return (await import('@codemirror/lang-javascript')).javascript({ jsx: true, typescript: true })
    case 'html': return (await import('@codemirror/lang-html')).html()
    case 'css': return (await import('@codemirror/lang-css')).css()
    case 'sql': return (await import('@codemirror/lang-sql')).sql()
    case 'shell': return StreamLanguage.define((await import('@codemirror/legacy-modes/mode/shell')).shell)
    case 'toml': return StreamLanguage.define((await import('@codemirror/legacy-modes/mode/toml')).toml)
    case 'ini': return StreamLanguage.define((await import('@codemirror/legacy-modes/mode/properties')).properties)
    default: return []
  }
}

// Colors are the app's own tokens, so the editor follows its light and dark
// themes with no change of its own.
const highlight = HighlightStyle.define([
  { tag: [t.keyword, t.operatorKeyword, t.controlKeyword, t.definitionKeyword, t.moduleKeyword, t.self], color: 'var(--theme-code-keyword)', fontWeight: '600' },
  { tag: [t.string, t.special(t.string), t.regexp, t.character, t.monospace], color: 'var(--theme-code-string)' },
  { tag: [t.number, t.bool, t.null, t.atom, t.unit], color: 'var(--theme-code-number)' },
  { tag: [t.comment, t.lineComment, t.blockComment, t.docComment, t.meta, t.processingInstruction, t.quote], color: 'var(--theme-code-comment)', fontStyle: 'italic' },
  { tag: [t.function(t.variableName), t.function(t.propertyName), t.macroName], color: 'var(--theme-code-function)' },
  { tag: [t.typeName, t.className, t.namespace, t.tagName, t.standard(t.variableName)], color: 'var(--theme-code-type)' },
  { tag: [t.propertyName, t.attributeName, t.labelName], color: 'var(--theme-code-property)' },
  { tag: t.heading, fontWeight: '700', color: 'var(--pw-text)' },
  { tag: t.strong, fontWeight: '700' },
  { tag: t.emphasis, fontStyle: 'italic' },
  { tag: t.strikethrough, textDecoration: 'line-through' },
  { tag: [t.link, t.url], color: 'var(--pw-link)', textDecoration: 'underline' },
  { tag: t.invalid, color: 'var(--theme-error-text)' },
])

const theme = EditorView.theme({
  '&': { height: '100%', color: 'var(--pw-text)', backgroundColor: 'var(--pw-panel)' },
  '&.cm-focused': { outline: 'none' },
  '.cm-scroller': { fontFamily: 'ui-monospace, SFMono-Regular, Menlo, Consolas, monospace', lineHeight: '1.55' },
  '.cm-content': { caretColor: 'var(--pw-text)', padding: '12px 0' },
  '.cm-line': { padding: '0 16px 0 10px' },
  '.cm-cursor, .cm-dropCursor': { borderLeftColor: 'var(--pw-text)', borderLeftWidth: '2px' },
  '&.cm-focused > .cm-scroller > .cm-selectionLayer .cm-selectionBackground, .cm-selectionBackground, .cm-content ::selection':
    { backgroundColor: 'color-mix(in srgb, var(--theme-info) 26%, transparent)' },
  '.cm-gutters': { backgroundColor: 'var(--pw-panel)', color: 'var(--theme-placeholder, var(--pw-muted))', border: 'none', borderRight: '1px solid var(--pw-border)' },
  '.cm-lineNumbers .cm-gutterElement': { padding: '0 8px 0 12px', minWidth: '28px' },
  '.cm-activeLine': { backgroundColor: 'color-mix(in srgb, var(--theme-hover) 45%, transparent)' },
  '.cm-activeLineGutter': { backgroundColor: 'color-mix(in srgb, var(--theme-hover) 45%, transparent)', color: 'var(--pw-text)' },
  '&.cm-focused .cm-matchingBracket': { backgroundColor: 'color-mix(in srgb, var(--theme-success) 22%, transparent)', outline: '1px solid color-mix(in srgb, var(--theme-success) 55%, transparent)' },
  '&.cm-focused .cm-nonmatchingBracket': { backgroundColor: 'var(--theme-error-muted)' },
  '.cm-searchMatch': { backgroundColor: 'rgba(255, 213, 0, 0.35)', borderRadius: '2px' },
  '.cm-searchMatch.cm-searchMatch-selected': { backgroundColor: '#ffb74d', color: '#000' },
  '.cm-selectionMatch': { backgroundColor: 'color-mix(in srgb, var(--theme-info) 12%, transparent)' },
  '.cm-panels': { backgroundColor: 'var(--pw-panel)', color: 'var(--pw-text)' },
  '.cm-panels-top': { borderBottom: '1px solid var(--pw-border)' },
  '.cm-panels-bottom': { borderTop: '1px solid var(--pw-border)' },
  // CodeMirror's own flow: the find row, a line break, the replace row.
  '.cm-panel.cm-search': { padding: '6px 36px 6px 12px', fontSize: 'var(--t-ui)', lineHeight: '1.9' },
  '.cm-panel.cm-search input, .cm-panel.cm-search button, .cm-panel.cm-search label': { margin: '3px 6px 3px 0', verticalAlign: 'middle' },
  '.cm-panel.cm-search label': { fontSize: 'var(--t-ui)', color: 'var(--pw-muted)', whiteSpace: 'nowrap' },
  '.cm-panel.cm-search input[type=checkbox]': { margin: '0 4px 0 0' },
  '.cm-panel.cm-search [name=close]': { top: '8px', right: '10px', fontSize: 'var(--t-title)', color: 'var(--pw-muted)', cursor: 'pointer' },
  '.cm-textfield': {
    padding: '4px 8px', fontSize: 'var(--t-ui)', width: '200px', maxWidth: 'calc(100% - 12px)', color: 'var(--pw-text)',
    backgroundColor: 'var(--pw-input-bg)', border: '1px solid var(--theme-border-field, var(--pw-border))', borderRadius: '6px',
  },
  '.cm-textfield:focus': { outline: '2px solid var(--theme-focus-ring)', borderColor: 'var(--theme-focus)' },
  '.cm-button': {
    padding: '3px 10px', fontSize: 'var(--t-ui)', lineHeight: '1.5', color: 'var(--pw-text)', backgroundImage: 'none',
    backgroundColor: 'var(--pw-panel)', border: '1px solid var(--pw-border)', borderRadius: '6px', cursor: 'pointer',
  },
  '.cm-button:hover': { backgroundColor: 'var(--theme-hover)' },
  '.cm-button:active': { backgroundImage: 'none' },
  '.cm-tooltip': { backgroundColor: 'var(--pw-panel)', color: 'var(--pw-text)', border: '1px solid var(--pw-border)' },
})

// The find panel's words, in the app's own case.
const phrases = EditorState.phrases.of({
  Find: 'Find', Replace: 'Replace', next: 'Next', previous: 'Previous', all: 'All',
  'match case': 'Match case', regexp: 'Regex', 'by word': 'Whole word', replace: 'Replace', 'replace all': 'Replace all', close: 'Close',
  'Go to line': 'Go to line', go: 'Go',
})

/** An editor in `parent` with `doc` in it. `changed` is told of each edit. */
export function makeCodeEditor(o: {
  parent: HTMLElement
  doc: string
  language: CodeLanguage
  label: string
  wrap: boolean
  changed: () => void
}): CodeEditor {
  const lang = new Compartment()
  const wrapping = new Compartment()
  const view = new EditorView({
    parent: o.parent,
    state: EditorState.create({
      doc: o.doc,
      extensions: [
        lineNumbers(),
        highlightActiveLineGutter(),
        highlightSpecialChars(),
        history(),
        drawSelection(),
        EditorState.allowMultipleSelections.of(true),
        indentOnInput(),
        bracketMatching(),
        rectangularSelection(),
        crosshairCursor(),
        highlightActiveLine(),
        highlightSelectionMatches(),
        search({ top: true }),
        keymap.of([...defaultKeymap, ...searchKeymap, ...historyKeymap, indentWithTab]),
        syntaxHighlighting(highlight),
        theme,
        phrases,
        lang.of([]),
        wrapping.of(o.wrap ? EditorView.lineWrapping : []),
        EditorView.contentAttributes.of({ 'aria-label': o.label, autocapitalize: 'off', autocorrect: 'off', spellcheck: 'false' }),
        EditorView.updateListener.of(u => { if (u.docChanged) o.changed() }),
      ],
    }),
  })
  let gone = false
  void languageSupport(o.language).then(ext => {
    if (!gone) view.dispatch({ effects: lang.reconfigure(ext) })
  }, () => { /* Shown plain: the text is all there and can be edited. */ })

  // An on-screen keyboard that comes up or grows shortens the editor (the
  // app keeps to what is visible above it, shellScroll.ts); the line being
  // typed on stays in sight.
  const vv = typeof window !== 'undefined' ? window.visualViewport : null
  const keepCursor = () => requestAnimationFrame(() => {
    if (gone || !view.hasFocus) return
    view.dispatch({ effects: EditorView.scrollIntoView(view.state.selection.main.head, { y: 'nearest', yMargin: 32 }) })
  })
  vv?.addEventListener('resize', keepCursor)

  return {
    text: () => view.state.doc.toString(),
    focus: () => view.focus(),
    wrap: on => view.dispatch({ effects: wrapping.reconfigure(on ? EditorView.lineWrapping : []) }),
    find: () => {
      openSearchPanel(view)
      view.dom.querySelector<HTMLInputElement>('.cm-search [name=search]')?.focus()
    },
    destroy: () => {
      gone = true
      vv?.removeEventListener('resize', keepCursor)
      view.destroy()
    },
  }
}
