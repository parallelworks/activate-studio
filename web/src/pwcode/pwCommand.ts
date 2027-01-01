import { loadPwCodeMessages, type PwCodeMessages } from '@parallelworks/piko'

/** The package writes piko's commands as pw piko, which pw has from 8.3.0.
 *  Every pw the Studio works with, newer ones too, takes the same command
 *  as pw code, so that is what the Studio shows. */
export const pwCommand = (text: string): string => text.replace(/\bpw piko\b/g, 'pw code')

/** Why Move to group is greyed, with the machine's name first: in the middle
 *  of the package's sentence this computer's name, "This computer", kept its
 *  capital. */
export const GROUPS_NEED_UPDATE = '{machine} needs a newer pw to keep its sessions in groups'

/** The package's English words, with the commands in them so. */
export async function loadPikoWords(): Promise<PwCodeMessages> {
  const words = JSON.parse(pwCommand(JSON.stringify(await loadPwCodeMessages('en')))) as PwCodeMessages
  const sidebar = (words as { agents?: { sidebar?: Record<string, string> } }).agents?.sidebar
  if (sidebar?.groupsNeedUpdate) sidebar.groupsNeedUpdate = GROUPS_NEED_UPDATE
  return words
}
