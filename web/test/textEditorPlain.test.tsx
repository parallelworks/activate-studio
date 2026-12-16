import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'
import { TextEditor } from '../src/components/TextEditor'
import { api } from '../src/api'

// Should the editor's script not load (a Studio updated under an open
// page, a dropped connection), the file is edited in a plain field.
vi.mock('../src/codeEditor', () => { throw new Error('Failed to fetch dynamically imported module') })

afterEach(() => { cleanup(); vi.restoreAllMocks() })

it('edits in a plain field when the code editor cannot load, and saves from it', async () => {
  const save = vi.spyOn(api, 'saveText').mockResolvedValue({ path: 'notes.md', version: 'v2', size: 4 } as never)
  const saved = vi.fn()
  render(<TextEditor open={{ path: 'notes.md', text: '# Notes\n', form: { bom: false, crlf: false }, version: 'v1' }} onClose={() => {}} onSaved={saved} onCopied={() => {}} />)
  const field = await screen.findByRole('textbox', { name: 'Text of notes.md' })
  expect(field.tagName).toBe('TEXTAREA')
  await waitFor(() => expect(field).toHaveFocus())
  expect(field).toHaveValue('# Notes\n')
  expect(screen.queryByRole('button', { name: 'Find' })).toBeNull()
  fireEvent.change(field, { target: { value: 'mine' } })
  await act(async () => { fireEvent.click(screen.getByRole('button', { name: 'Save' })) })
  expect(save).toHaveBeenCalledWith('notes.md', 'mine', 'v1')
  expect(saved).toHaveBeenCalled()
})
