import { isWebKitGTK } from './clipboard'

/**
 * The Linux app's web view (WebKitGTK) paints a box's overlay scrollbars
 * after the whole page, so those of a code block in a chat showed over the
 * message box it was scrolled behind, whatever the layers. The mark lets
 * styles.css draw them as part of the box there; elsewhere they stay the
 * system's.
 */
export function markThreadBars(root: HTMLElement = document.documentElement, ua: string = navigator.userAgent): void {
  if (isWebKitGTK(ua)) root.dataset.threadBars = 'drawn'
}
