/** Whether a duration as it is written says any time: "0s" does not. */
export const tookTime = (duration: string): boolean => !/^0\D*$/.test(duration)

/** How long a reply worked, as its row says it. One that rounds to no
 *  seconds says nothing of the time: the row is named as the package names
 *  one whose time it does not know. */
export const workedFor = (duration: string): string => (tookTime(duration) ? `Worked for ${duration}` : 'Thought process')
