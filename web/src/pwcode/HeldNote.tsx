import { CopyCodeBlock } from '@parallelworks/ui'
import { NoticeCard } from '@parallelworks/ui/ai'
import type { ChatLink } from './useChatLink'

/** The commands that show, and then close, the pw code that has a session
 *  open on its host. */
export function heldCommands(): { see: string; stop: string } {
  return { see: 'pw code daemon status', stop: 'pw code daemon stop' }
}

/**
 * A chat whose pw code session another pw code has open, on a host that is
 * none of the person's machines the Studio could move the chat to
 * (server-go chat/pwcodehost.go): pw code lets one process run a session at
 * a time, so nothing sent from here reaches it until that one lets it go.
 * Says where, and what to run there to see it and close it. The Studio
 * stops nothing itself.
 */
export function PWCodeHeldNote({ link }: { link: ChatLink }) {
  if (!link.heldOn) return null
  const host = link.heldOn
  const { see, stop } = heldCommands()
  return (
    <NoticeCard tone="warning" testId="pwcode-held-line">
      <p>
        This session is open in another pw code on {host}, and pw code lets only one run it at a time, so this chat cannot
        drive it until that one lets it go. To see it, run this in a terminal on {host}; it names the pid, and
        {' '}<code>ps -o pid,etime,args -p &lt;pid&gt;</code> shows what it is:
      </p>
      <CopyCodeBlock text={see} label="Command that shows it">{see}</CopyCodeBlock>
      <p>If no turn of yours is running there, this closes it. The session stays saved, and this chat goes on from your next message. The Studio does not stop it for you.</p>
      <CopyCodeBlock text={stop} label="Command that closes it">{stop}</CopyCodeBlock>
    </NoticeCard>
  )
}
