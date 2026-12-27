import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { AccountsSection } from '../src/components/AccountsSection'
import { accessOf, srv, stub } from './accessFixtures'

// An endpoint saved with no key (a server on this computer: the page saves
// the no-key marker, NO_KEY) has no key stored, and its key field does not
// say one is.

afterEach(() => { cleanup(); vi.unstubAllGlobals() })

const STORED = 'Stored; type a new key to replace it'
const endpointAt = (baseUrl: string, last4: string) => accessOf({
  models: { source: 'endpoint', host: new URL(baseUrl).host, context: null, baseUrl, last4, ...(last4 === 'none' ? { noKey: true } : {}) },
})
const keyField = () => within(document.getElementById('account-endpoint')!).getByLabelText('Endpoint key')
const open = async () => {
  render(<AccountsSection />)
  const row = await screen.findByRole('button', { name: /OpenAI-compatible endpoint/ })
  if (row.getAttribute('aria-expanded') !== 'true') fireEvent.click(row)
  await waitFor(() => expect(keyField()).toBeInTheDocument())
}

describe('the key field of an endpoint saved with no key', () => {
  it('says a stored key only where one is stored', async () => {
    stub(srv({ access: endpointAt('http://127.0.0.1:7791/v1', 'none') }))
    await open()
    await waitFor(() => expect(keyField()).toHaveAttribute('placeholder', 'API key, if the server asks for one'))
    cleanup()
    stub(srv({ access: endpointAt('http://127.0.0.1:7791/v1', 'ab12') }))
    await open()
    await waitFor(() => expect(keyField()).toHaveAttribute('placeholder', STORED))
  })

  it('moved to another address on this computer with no key typed: sends none, and says none is stored', async () => {
    const s = srv({ access: endpointAt('http://127.0.0.1:7790/v1', 'ab12') })
    stub(s)
    await open()
    const url = within(document.getElementById('account-endpoint')!).getByDisplayValue('http://127.0.0.1:7790/v1')
    fireEvent.change(url, { target: { value: 'http://127.0.0.1:7791/v1' } })
    expect(keyField()).toHaveAttribute('placeholder', 'API key, if the server asks for one')
    s.access = endpointAt('http://127.0.0.1:7791/v1', 'none')
    fireEvent.click(within(document.getElementById('account-endpoint')!).getByRole('button', { name: 'Save and use' }))
    await waitFor(() => expect(s.calls.some(c => c.method === 'POST' && c.url === '/api/me/model-key')).toBe(true))
    expect(s.calls.find(c => c.method === 'POST' && c.url === '/api/me/model-key')!.body).toMatchObject({ key: 'none', baseUrl: 'http://127.0.0.1:7791/v1' })
    await waitFor(() => expect(within(document.getElementById('account-endpoint')!).getByDisplayValue('http://127.0.0.1:7791/v1')).toBeInTheDocument())
    await new Promise(r => setTimeout(r, 50))
    expect(keyField()).toHaveAttribute('placeholder', 'API key, if the server asks for one')
  })

  // All of 127.0.0.0/8 is this computer, not only 127.0.0.1.
  it('at another address of this computer (127.0.0.2) takes no key, as at 127.0.0.1', async () => {
    const s = srv({ access: endpointAt('http://127.0.0.1:7790/v1', 'none') })
    stub(s)
    await open()
    const box = document.getElementById('account-endpoint')!
    fireEvent.change(within(box).getByDisplayValue('http://127.0.0.1:7790/v1'), { target: { value: 'http://127.0.0.2:7791/v1' } })
    expect(keyField()).toHaveAttribute('placeholder', 'API key, if the server asks for one')
    expect(within(box).getByRole('button', { name: 'Save and use' })).toBeEnabled()
  })

  it('asks for a key before Save at an address elsewhere', async () => {
    const s = srv({ access: endpointAt('http://127.0.0.1:7790/v1', 'none') })
    stub(s)
    await open()
    const box = document.getElementById('account-endpoint')!
    fireEvent.change(within(box).getByDisplayValue('http://127.0.0.1:7790/v1'), { target: { value: 'https://llm.northwind.example/v1' } })
    expect(keyField()).toHaveAttribute('placeholder', 'API key')
    expect(within(box).getByRole('button', { name: 'Save and use' })).toBeDisabled()
    fireEvent.change(keyField(), { target: { value: 'sk-typed-1234' } })
    expect(within(box).getByRole('button', { name: 'Save and use' })).toBeEnabled()
  })
})
