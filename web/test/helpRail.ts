import { fireEvent, screen, waitFor } from '@testing-library/react'
import { expect } from 'vitest'

/** Opens every group of Help's rail. Only the group being read starts open
 *  (the first on Overview), so a page in another group shows once its group
 *  is opened, as a person opens it. */
export async function openEveryGroup(): Promise<void> {
  await screen.findByRole('button', { name: 'Overview' })
  await waitFor(() => expect(document.querySelectorAll('.help-group-toggle').length).toBeGreaterThan(1))
  for (const t of document.querySelectorAll<HTMLElement>('.help-group-toggle[aria-expanded="false"]')) fireEvent.click(t)
  await waitFor(() => expect(document.querySelectorAll('.help-group-toggle[aria-expanded="false"]').length).toBe(0))
}
