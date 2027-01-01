/**
 * What the macOS app's own window offers the page, through the
 * `studioShell` message handler its web view installs
 * (deploy/mac/shell/StudioShell.swift): the system folder chooser,
 * following the Studio to another port, and quitting to open again after an
 * update. Elsewhere (a browser, or the app opened in Chrome) there is no
 * handler, and the page uses its own ways.
 */

import { pagePerson } from './keptByPerson'
import { reopenPlaceOf } from './lastLocation'
import { noteRestartAsked } from './terminal/socket'

interface ShellHandler { postMessage(message: unknown): Promise<unknown> }

function handler(): ShellHandler | null {
  const w = window as unknown as { webkit?: { messageHandlers?: { studioShell?: ShellHandler } } }
  return w.webkit?.messageHandlers?.studioShell ?? null
}

/** True in the macOS app's window, which has the system folder chooser. */
export function hasNativeFolderChooser(): boolean {
  return !!handler()
}

/** Opens the system folder chooser at `start`. Resolves with the folder
 *  chosen, or null when the person cancels; throws outside the app's window
 *  or when the window cannot open it. */
export async function chooseFolderNatively(opts: { start?: string; message?: string; prompt?: string } = {}): Promise<string | null> {
  const h = handler()
  if (!h) throw new Error('no system folder chooser here')
  const picked = await h.postMessage({ action: 'chooseFolder', ...opts })
  return typeof picked === 'string' && picked ? picked : null
}

/** True where the app's window can give the system file chooser (the macOS
 *  app and the desktop app answer `chooseFile`). */
export function hasNativeFileChooser(): boolean {
  return !!handler()
}

/** Opens the system file chooser for one file of any name. Resolves with
 *  its path, or null when the person cancels; throws where the window
 *  cannot open one (a window older than the request says so). */
export async function chooseFileNatively(opts: { start?: string; message?: string } = {}): Promise<string | null> {
  const h = handler()
  if (!h) throw new Error('no system file chooser here')
  let picked: unknown
  try {
    picked = await h.postMessage({ action: 'chooseFile', ...opts })
  } catch (e) {
    if (/unknown request/.test(String(e))) throw new Error('This window cannot open a file chooser; type the full path instead.')
    throw e
  }
  return typeof picked === 'string' && picked ? picked : null
}

export interface DroppedFile { rel: string; size: number; id: string }

/** Whether the window takes drops and folder choices for the page: the Linux
 *  and Windows shell. WebKitGTK shows a page nothing of a file manager's drop;
 *  the macOS window gives the page File objects, as a browser does. */
export const shellListsFolders = () => '__studioShell' in window

/** Whether the window can send one part of a file it listed. */
export const shellSendsParts = () =>
  (window as unknown as { __studioShell?: { sendsParts?: boolean } }).__studioShell?.sendsParts === true

/** Asks for a folder and lists the files under it. Empty when cancelled. */
export async function chooseUpload(message: string): Promise<DroppedFile[]> {
  const got = await handler()?.postMessage({ action: 'chooseUpload', message }).catch(() => null)
  return Array.isArray(got) ? got as DroppedFile[] : []
}

/** A drop the window took, at a point in the page. */
export function onShellDrop(fn: (d: { x: number; y: number; files: DroppedFile[] }) => void): () => void {
  const on = (e: Event) => fn((e as CustomEvent).detail)
  window.addEventListener('studio-shell-drop', on)
  return () => window.removeEventListener('studio-shell-drop', on)
}

/** Asks the app's window to follow the Studio to another port on this
 *  computer, opening `hash` there. False outside the app's window, where
 *  the page moves itself. */
export async function followStudioToPort(port: number, hash = ''): Promise<boolean> {
  const h = handler()
  if (!h) return false
  try {
    await h.postMessage({ action: 'studioMoved', port, hash })
    return true
  } catch { return false }
}

/** True in the macOS app's own window. */
export function inAppWindow(): boolean {
  return !!handler()
}

/** Tells the app's window whether the file editor holds text not saved; on
 *  Windows a sign-out says so while it waits for the app (desktop/wails,
 *  sessionend.go). Nothing outside the app's window, and a window that does
 *  not know the request (the Mac's) refuses it, which is ignored. */
export function tellUnsaved(held: boolean): void {
  const h = handler()
  if (!h) return
  try {
    void h.postMessage({ action: 'unsaved', held }).catch(() => {})
  } catch { /* a window from before the request */ }
}

/** The page's answer to a close of the app's window on Linux, which asks
 *  first where a program runs in a terminal (desktop/wails, closeask.go):
 *  close, asking (the person is asked), or stay. */
export function tellWindowClose(answer: 'close' | 'asking' | 'stay'): void {
  const h = handler()
  if (!h) return
  try {
    void h.postMessage({ action: 'windowClose', answer }).catch(() => {})
  } catch { /* a window from before the request */ }
}

/** True in the app's own window on Windows, where an update replaces the
 *  app once the window has quit, with no word from the page. */
export function inWindowsAppWindow(): boolean {
  return !!handler() && /Windows/.test(navigator.userAgent)
}

/** Tells the app's window on Windows where this page is and who for
 *  (windowPlace.ts): an update there reopens the window with no word from
 *  the page, at the place the window last heard (desktop/wails,
 *  reopenplace.BeforeSwap). '' clears it. Nothing elsewhere, where Reopen
 *  asks with the place (reopenApp); a window from before the request
 *  refuses it, which is ignored. */
export function tellPlace(place: string, by: string): void {
  const h = handler()
  if (!h || !inWindowsAppWindow()) return
  try {
    void h.postMessage({ action: 'place', place, by }).catch(() => {})
  } catch { /* a window from before the request */ }
}

/** Asks the app's window to quit and open again, which runs the copy of the
 *  app an update put in place. False outside the app's window, and in a
 *  window from before the app could do this, which has to be reopened by
 *  hand. The window that opens again opens at the chat or library place
 *  this page shows, for the person it shows it to (lastLocation.ts); a
 *  window from before that opens as it did. A shell open on this page
 *  ends with it, and the first shell in the window that opens says it is a
 *  new one (terminal/socket.ts). */
export async function reopenApp(): Promise<boolean> {
  const h = handler()
  if (!h) return false
  noteRestartAsked()
  try {
    return (await h.postMessage({ action: 'relaunch', place: reopenPlaceOf(location.hash), by: pagePerson() ?? '' })) === true
  } catch { return false }
}

let terminalProgramAsked: Promise<string> | null = null

/** The terminal program the app's window opens piko in (Open in a
 *  terminal), '' where there is none: outside the window, in a window from
 *  before it could, on Windows, or where no terminal program or launcher is
 *  found. Asked once. */
export function terminalProgram(): Promise<string> {
  const h = handler()
  if (!h) return Promise.resolve('')
  terminalProgramAsked ??= h.postMessage({ action: 'terminalProgram' })
    .then((name) => (typeof name === 'string' ? name : ''), () => '')
  return terminalProgramAsked
}

/** Opens piko on chat `id` in this computer's terminal, through the app's
 *  window, which takes the id and nothing else from the page. Throws with
 *  the window's reason where it cannot. */
export async function openPikoTerminal(id: string): Promise<void> {
  const h = handler()
  if (!h) throw new Error("only the app's own window opens a terminal")
  await h.postMessage({ action: 'openPikoTerminal', id })
}
