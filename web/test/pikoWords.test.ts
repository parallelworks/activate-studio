import { describe, expect, it } from 'vitest'
import { createTranslator } from 'use-intl'
import { loadPikoWords } from '../src/pwcode/pwCommand'

describe("the package's words as the Studio gives them", () => {
  it('names this computer at the start of why Move to group is greyed, not with a capital mid-sentence', async () => {
    const t = createTranslator({ locale: 'en', messages: await loadPikoWords(), namespace: 'agents' })
    expect(t('sidebar.groupsNeedUpdate', { machine: 'This computer' })).toBe('This computer needs a newer pw to keep its sessions in groups')
    expect(t('sidebar.groupsNeedUpdate', { machine: 'testbox' })).toBe('testbox needs a newer pw to keep its sessions in groups')
  })
})
