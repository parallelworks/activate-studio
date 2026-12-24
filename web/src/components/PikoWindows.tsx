import { useEffect, useState } from 'react'
import { Button, Callout, CopyCodeBlock, Modal } from '@parallelworks/ui'
import { readPikoOffer, type PikoOffer } from '../pwcode/pikoOffer'

/** Opens the dialog to install pw yourself on Windows, wherever the page
 *  mounts it. */
export const PIKO_WINDOWS_EVENT = 'ade:piko-install-pw'
export function openInstallPW(): void { window.dispatchEvent(new CustomEvent(PIKO_WINDOWS_EVENT)) }

/**
 * Install pw yourself, on Windows, where the Studio installs nothing yet:
 * the PowerShell command the server makes from the platform's signed list
 * (pikoinstall.WindowsByHand), read only once the dialog is opened. It puts
 * pw.exe where the platform's documented install does, so the Studio finds
 * it when the person comes back.
 */
export function PikoWindowsDialog() {
  const [open, setOpen] = useState(false)
  const [offer, setOffer] = useState<PikoOffer | null>(null)
  useEffect(() => {
    const on = () => {
      setOffer(null); setOpen(true)
      void readPikoOffer(true).then(setOffer)
    }
    window.addEventListener(PIKO_WINDOWS_EVENT, on)
    return () => window.removeEventListener(PIKO_WINDOWS_EVENT, on)
  }, [])
  const command = offer?.byHand?.command
  return (
    <Modal open={open} onClose={() => setOpen(false)} title="Install pw yourself" size="md" data-testid="piko-windows-dialog"
      footer={<Button variant="primary" onClick={() => setOpen(false)}>Done</Button>}>
      <p>piko comes with pw. On Windows you install pw yourself for now: open PowerShell, paste this and press Enter.</p>
      {!offer && <p className="muted">Reading the platform&apos;s list…</p>}
      {offer?.reason && <Callout tone="warning">{offer.reason}</Callout>}
      {offer && !offer.reason && !command && <Callout tone="warning">The Studio could not make the command.</Callout>}
      {command && <>
        <CopyCodeBlock text={command} label="Install command">{command}</CopyCodeBlock>
        <p className="muted">It puts <code>pw.exe</code> in <code>%LOCALAPPDATA%\Programs\pw</code> and adds that folder to your own Path. It keeps the file only if its SHA-256 is the one the platform signed.</p>
      </>}
      <p className="muted">The Studio finds pw when you come back to this window. Then sign in with ACTIVATE, and piko answers here.</p>
    </Modal>
  )
}
