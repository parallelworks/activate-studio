import { BACKGROUND_TOOL } from '@parallelworks/piko'
import type { ToolFooterProps } from '@parallelworks/ui/ai'
import type { ComponentType } from 'react'
import { BackgroundCommandHint } from './BackgroundCommandHint'
import { FailedCommand } from './FailedCommand'
import { ModeRefusalNote } from './ModeRefusalNote'

/** Under any step: the offer to move a running Bash call to the background,
 *  why a command failed, and the note under a step the chat's own mode
 *  refused. */
function PikoToolFooter(props: ToolFooterProps) {
  return (
    <>
      {props.part.name === BACKGROUND_TOOL && <BackgroundCommandHint {...props} />}
      <FailedCommand {...props} />
      <ModeRefusalNote {...props} />
    </>
  )
}

/** The chat's tool footers. The package looks one up by the step's tool
 *  name, and piko refuses any tool by its mode, a Studio tool included, so
 *  every name has the same footer. */
export const PWCODE_TOOL_FOOTERS: Record<string, ComponentType<ToolFooterProps>> = new Proxy({}, {
  get: (_, name) => typeof name === 'string' ? PikoToolFooter : undefined,
})

/** The Code page's: why a command failed. */
export const CODE_TOOL_FOOTERS: Record<string, ComponentType<ToolFooterProps>> = { Bash: FailedCommand }
