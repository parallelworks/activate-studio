import { useCallback, useEffect, useSyncExternalStore } from 'react'
import { Button, Callout } from '@parallelworks/ui'
import { DeviceSignIn, SIGNIN_EVENT, type SignIn, signInBlocks, useSignInNow } from './signIn'

/**
 * Step 2 of signing in to ACTIVATE: pw code on the Studio's own machine has
 * a sign-in of its own, so right after a person signs the Studio in, the
 * same place goes on to that where it is needed. It is asked for only then,
 * not each time the page opens, and shows nothing where pw code there is
 * signed in already, is off, or cannot be reached.
 */
type Step = '' | 'asked' | 'done'
let step: Step = ''
const listeners = new Set<() => void>()
function set(next: Step): void {
  if (step === next) return
  step = next
  for (const l of [...listeners]) l()
}

/** The person has just signed the Studio in, on this page. */
export const askSecondSignIn = (): void => set('asked')
/** They signed out, or do not want it now. */
export const endSecondSignIn = (): void => set('')

const OWN = 'studio'

export function SecondSignIn() {
  const now = useSyncExternalStore(l => { listeners.add(l); return () => { listeners.delete(l) } }, () => step)
  const { signIn, device, offered } = useSignInNow(OWN, now === 'asked')
  useEffect(() => {
    if (now !== 'asked') return
    const on = (e: Event) => {
      const s = (e as CustomEvent).detail?.signIn as SignIn | undefined
      if (s?.machineId === OWN && s.state === 'signed_in') set(signInBlocks(signIn) ? 'done' : '')
    }
    window.addEventListener(SIGNIN_EVENT, on)
    return () => window.removeEventListener(SIGNIN_EVENT, on)
  }, [now, signIn])
  const notNow = useCallback(() => endSecondSignIn(), [])
  if (now === 'done') return <Callout tone="success" live title="pw code is signed in too">You can start a chat.</Callout>
  if (now !== 'asked' || !offered || !signIn || !signInBlocks(signIn)) return null
  return (
    <div data-testid="second-sign-in">
      <Callout tone="info" live title={`Step 2 of 2: sign pw code in on ${signIn.machine}`}
        action={<Button variant="secondary" size="sm" onClick={notNow}>Not now</Button>}>
        <p>pw code answers your chats from {signIn.machine}, and reaches ACTIVATE with a sign-in of its own, kept in your home folder there.</p>
        <DeviceSignIn machine={OWN} name={signIn.machine} device={device} />
      </Callout>
    </div>
  )
}
