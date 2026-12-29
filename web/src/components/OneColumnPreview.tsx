import { Switch } from '@parallelworks/ui'
import { setOneColumn, useOneColumn } from '../oneColumn'

/** The switch for the one-column layout: each person's own, in this browser,
 *  so it is there for who may not change the Studio's previews too. */
export function OneColumnPreview() {
  const on = useOneColumn()
  return (
    <div className="voice-preview" data-testid="one-column-preview">
      <div className="access-switch">
        <Switch checked={on} onCheckedChange={setOneColumn} onLabel="On" offLabel="Off" aria-label="One sidebar" />
        <span>One sidebar</span>
      </div>
      <p className="muted view-sub">
        Puts the menu and your chats in one sidebar that is the same on every page, with your name at its foot for
        Settings, Notices, Help and the Studio's state. On a tablet held upright, a phone or a small window it slides
        in over the page. This is your own choice, for this browser only, and it applies at once.
      </p>
    </div>
  )
}
