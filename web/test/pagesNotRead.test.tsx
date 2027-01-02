import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, expect, it } from 'vitest'
import { buildNotes } from '../src/components/BuildNotes'

afterEach(cleanup)

it('a library card counts its scanned documents read in part, and names them', () => {
  const notes = buildNotes('lib1', { pagesNotRead: { documents: 3, pages: 310, files: [
    { path: 'scans/survey.pdf', said: 'Pages 31 to 180 of 180 were not read: the Studio reads at most 30 scanned pages of a file when it builds a library.' },
    { path: 'scans/plan.pdf', said: 'Pages 31 to 190 of 190 were not read: the Studio reads at most 30 scanned pages of a file when it builds a library.' },
  ] } }, () => {})
  render(<div>{notes}</div>)
  fireEvent.click(screen.getByText('3 scanned documents were read in part: 310 pages not read'))
  expect(screen.getByText(/Pages 31 to 180 of 180 were not read/)).toBeInTheDocument()
  expect(screen.getByText('scans/plan.pdf')).toBeInTheDocument()
  expect(screen.getByText('And 1 more.')).toBeInTheDocument()
})

it('a library with none says nothing of pages', () => {
  render(<div>{buildNotes('lib1', {}, () => {})}</div>)
  expect(screen.queryByText(/read in part/)).toBeNull()
})
