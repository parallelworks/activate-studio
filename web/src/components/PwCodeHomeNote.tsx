import { Callout } from '@parallelworks/ui'
import { attachedStorage, cloudHomeFate, underCloudHome, useCloudHome } from '../cloudHome'

/**
 * Under Settings, What answers in Assistant: pw code's folders (~/studio-chat
 * where a person has no My library on the Studio's cluster, ~/studio-agents
 * for agents) are under home there, which is deleted with a cloud cluster.
 */
export function PwCodeHomeNote() {
  const cloud = useCloudHome('')
  if (!cloud || !underCloudHome(cloud, '~/studio-chat')) return null
  return (
    <Callout tone="info" size="sm" title="pw code folders are under home">
      pw code works in <code>~/studio-chat</code> on {cloud.cluster} where you have no My library there, and agents in
      {' '}<code>~/studio-agents</code>. {cloudHomeFate(cloud.cluster)} {attachedStorage(cloud) || 'Attach storage to the cluster on the platform to keep files past that.'}
    </Callout>
  )
}
