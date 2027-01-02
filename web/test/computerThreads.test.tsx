import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { api, type ComputerThreads as Threads } from '../src/api'
import { ComputerThreads, threadsInput, threadsSaid } from '../src/components/ComputerThreads'

const base: Threads = { threads: 12, from: 'processors', processors: 12, most: 256, own: 16, mayChange: true }

afterEach(() => { vi.restoreAllMocks() })

describe('the threads of a library\'s computer', () => {
  it('says where the count comes from', () => {
    expect(threadsSaid(base)).toBe("12, this computer's processors")
    expect(threadsSaid({ ...base, threads: 16, processors: 64 })).toBe('16, the most the Studio takes by itself. This computer has 64 processors.')
    expect(threadsSaid({ ...base, threads: 40, from: 'computer', processors: undefined })).toBe('40, set here for this computer')
    expect(threadsSaid({ ...base, threads: 24, from: 'variable' })).toBe('24, set for all computers by STUDIO_REMOTE_THREADS')
    expect(threadsSaid({ ...base, threads: 4, from: 'unsaid', processors: undefined })).toBe('4, this computer does not say how many processors it has')
    expect(threadsSaid({ ...base, threads: 0, from: 'notRead', processors: undefined })).toBe('its processors, up to 16, read at the first search')
  })

  it('takes 1 to 256, and empty for the setting taken back', () => {
    expect(threadsInput(' 8 ', 256)).toBe(8)
    expect(threadsInput('', 256)).toBeNull()
    for (const bad of ['0', '257', '2.5', 'many', '-3']) expect(typeof threadsInput(bad, 256)).toBe('string')
  })

  it('is changed from the next search on, and saved for the computer', async () => {
    vi.spyOn(api, 'computerThreads').mockResolvedValue(base)
    const set = vi.spyOn(api, 'setComputerThreads').mockResolvedValue({ ...base, threads: 48, from: 'computer', processors: undefined })
    render(<ComputerThreads id="u-gpu" label="GPU" />)
    expect((await screen.findByTestId('computer-threads')).textContent).toContain("12, this computer's processors")
    fireEvent.click(screen.getByRole('button', { name: /Change the threads of the computer GPU is on/ }))
    expect(screen.getByText(/from the next search on/)).toBeTruthy()
    expect(screen.getByText(/Two searches can run at once on it, each with this many. Building an index there uses it too./)).toBeTruthy()
    fireEvent.change(screen.getByLabelText('Threads'), { target: { value: '48' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(screen.getByTestId('computer-threads').textContent).toContain('48, set here for this computer'))
    expect(set).toHaveBeenCalledWith('u-gpu', 48)
  })

  it('has no Change for those who may not set it', async () => {
    vi.spyOn(api, 'computerThreads').mockResolvedValue({ ...base, mayChange: false })
    render(<ComputerThreads id="u-gpu" label="GPU" />)
    await screen.findByTestId('computer-threads')
    expect(screen.queryByRole('button', { name: /Change the threads/ })).toBeNull()
  })
})
