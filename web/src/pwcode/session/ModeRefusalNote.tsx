import { Button } from '@parallelworks/ui'
import type { ToolFooterProps } from '@parallelworks/ui/ai'
import { useEffect, useRef, useState } from 'react'
import { modeRefused } from '../modeRefused'
import { PIKO_PERMISSION_WORDS } from '../permissionWords'
import './ModeRefusalNote.css'

const MODE_NAME = { 'read-only': PIKO_PERMISSION_WORDS.readOnly, plan: PIKO_PERMISSION_WORDS.plan } as const

/** The chat's permission picker under its message box, in the chat around `from`. */
function pickerNear(from: Element | null): HTMLButtonElement | null {
  const chat = from?.closest('.chat-canvas') ?? document
  return chat.querySelector<HTMLButtonElement>(`button[aria-label="${PIKO_PERMISSION_WORDS.choose}"]`)
}

/** Under a step piko refused because of the chat's own mode: that it did
 *  not run and changed nothing, and a button that opens the chat's picker
 *  for the person to choose. The Studio changes nothing by itself. */
export function ModeRefusalNote({ part }: ToolFooterProps) {
  const mode = part.status === 'error' ? modeRefused(part.result) : null
  const ref = useRef<HTMLParagraphElement>(null)
  const [picker, setPicker] = useState(false)
  useEffect(() => { if (mode) setPicker(!!pickerNear(ref.current)) }, [mode])
  if (!mode) return null
  return (
    <p ref={ref} className="pwcode-mode-refused" data-testid="mode-refused">
      <span>Not run: this chat was set to <strong>{MODE_NAME[mode]}</strong>, so nothing was changed.</span>
      {picker && (
        <Button variant="secondary" size="sm" onClick={() => {
          const p = pickerNear(ref.current)
          if (!p) return
          p.focus()
          p.click()
        }}>Change what piko may do</Button>
      )}
    </p>
  )
}
