import { Callout } from '@parallelworks/ui'
import { attachedStorage, cloudHomeFate, lastingWhy, underCloudHome, useCloudHome } from '../cloudHome'

/**
 * Under Settings, What answers in Assistant: where pw code's folders are on
 * the Studio's cluster, and why. On a cloud cluster with storage that
 * outlives it they are there (a folder of the person's own, closed to other
 * accounts); without such storage they are under home (~/studio-chat where
 * a person has no My library there, ~/studio-agents for agents), which
 * can be lost with the cluster's nodes.
 */
export function PwCodeHomeNote() {
  const cloud = useCloudHome('')
  if (!cloud?.cloud) return null
  if (cloud.pwcode) {
    return (
      <Callout tone="info" size="sm" title="pw code folders are on attached storage">
        pw code works in <code>{cloud.pwcode.chat}</code> on {cloud.cluster} where you have no My library there, and agents in
        {' '}<code>{cloud.pwcode.agents}</code>. {lastingWhy(cloud)} A folder under home can still be chosen for a session on the Code page.
      </Callout>
    )
  }
  if (!underCloudHome(cloud, '~/studio-chat')) return null
  return (
    <Callout tone="info" size="sm" title="pw code folders are under home">
      pw code works in <code>~/studio-chat</code> on {cloud.cluster} where you have no My library there, and agents in
      {' '}<code>~/studio-agents</code>. {cloudHomeFate(cloud.cluster)} {attachedStorage(cloud) || 'Attach storage to the cluster on the platform to keep files past that.'}
    </Callout>
  )
}
