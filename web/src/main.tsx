// First: the install event can fire before React renders.
import './install'
// Before anything reads what a person typed: it is read as theirs (keptByPerson.ts).
import './keptByPerson'
import { installRandomUUID } from './randomId'
import React from 'react'
import ReactDOM from 'react-dom/client'
import { UIProvider, preloadMarkdown } from '@parallelworks/ui'
import { useRunFile } from './runFile'
import App from './App'
import { rememberHashChanges, restoreLastHash, takeReopenPlace } from './lastLocation'
import { tellWindowPlaceChanges } from './windowPlace'
import { applyRememberedFavicon, applyRememberedNavWidth } from './config'
import { fitToVisualViewport, keepShellInPlace, settleAfterKeyboard } from './shellScroll'
import { installClipboardFallback, installPastedPictures } from './clipboard'
import { installDownloadNotices } from './downloadNotice'
import { guardApiLinks } from './libraryDownload'
import { guardDrops } from './dropGuard'
import { followEdges } from './edgeTouch'
import { markThreadBars } from './threadBars'
import { followDevice, isTouchDevice } from './textSize'
import { registerShellWorker } from './shellWorker'
import { catchPartLoads } from './partLoad'
import { PartBoundary } from './components/PartBoundary'
// Geist Sans and Geist Mono, the platform's typefaces, from the shared package.
import '@parallelworks/ui/fonts.css'
// The UI package's prebuilt stylesheet (chat rules included) loads before
// ours, so ours wins at equal specificity.
import './layers.css'
import '@parallelworks/ui/styles.css'
import '@parallelworks/ui/theme.css'
import '@parallelworks/ui/logviewer.css'
import './styles.css'
import './column.css'

// Before anything sends: a page at a plain http address has no
// crypto.randomUUID, which the chat names each message with.
installRandomUUID()
// The text size and the touch sizes, after the first frame.
followDevice()
followEdges(isTouchDevice)
// The Linux app's scrollbars in a chat stay under the message box.
markThreadBars()
keepShellInPlace()
settleAfterKeyboard()
// The app keeps to what is visible above an on-screen keyboard.
fitToVisualViewport()
installClipboardFallback()
// A picture pasted in the Linux app's window reaches the box it was pasted in.
installPastedPictures()
// A notice for each file the page saves (an exported conversation, a CSV).
installDownloadNotices()
// A link to the Studio's API never takes the app's window to it.
guardApiLinks()
// The app shell on the device, so the next open starts without waiting on
// the network (web/shell/sw.js).
registerShellWorker()
// A part of the page that fails to load waits for the Studio, then loads
// again or says it cannot come (partLoad.ts).
catchPartLoads()

// Before the first render: components read the hash while initializing.
takeReopenPlace()
restoreLastHash()
rememberHashChanges()
// On Windows the app's window is told where the page is (windowPlace.ts).
tellWindowPlaceChanges()
applyRememberedFavicon()
applyRememberedNavWidth()

// The workflow parser (and its WebAssembly) loads only once a workflow form
// or graph first renders.
const loadWorkflowEngine = () =>
  import('@parallelworks/workflow-parser').then(m => m.createWorkflowEngine())

guardDrops()

ReactDOM.createRoot(document.getElementById('root')!).render(
  <React.StrictMode>
    <UIProvider engine={loadWorkflowEngine} data={{ useRunFile }}>
      <PartBoundary page><App /></PartBoundary>
    </UIProvider>
  </React.StrictMode>,
)

// The Markdown renderer loads once the page has started rather than with the
// first reply: a reply that arrives as the Studio drops, or after it was
// updated with this page open, is then drawn as before.
const loadRenderer = () => { preloadMarkdown().catch(() => { /* partLoad.ts says why */ }) }
if ('requestIdleCallback' in window) requestIdleCallback(loadRenderer, { timeout: 4000 })
else setTimeout(loadRenderer, 1500)
