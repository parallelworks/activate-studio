import { loadPwCodeMessages, type PwCodeMessages } from '@parallelworks/piko'

/** The package writes piko's commands as pw piko, which pw has from 8.3.0.
 *  Every pw the Studio works with, newer ones too, takes the same command
 *  as pw code, so that is what the Studio shows. */
export const pwCommand = (text: string): string => text.replace(/\bpw piko\b/g, 'pw code')

/** The package's English words, with the commands in them so. */
export async function loadPikoWords(): Promise<PwCodeMessages> {
  return JSON.parse(pwCommand(JSON.stringify(await loadPwCodeMessages('en')))) as PwCodeMessages
}
