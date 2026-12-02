import { cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { TuiWatchPanel } from './TuiWatchPanel'

const report = {
  clis: [
    { cli: 'claude', version: '2.1.333', previous: '2.1.332', since: '2026-11-27T10:00:00Z', history: [], unread: 1 },
    { cli: 'codex', version: '0.172.0', since: '2026-11-20T10:00:00Z', history: [], unread: 0 },
    { cli: 'agy', history: [], unread: 0 },
  ],
  samples: [
    { id: 'abc', cli: 'claude', version: '2.1.333', kind: 'agent', preview: '▶ nouvelle saisie', first_seen: '2026-11-27T10:05:00Z', last_seen: '2026-11-27T10:06:00Z', count: 3 },
  ],
}
let calls: { url: string; body?: unknown }[] = []

beforeEach(() => {
  calls = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input)
      calls.push({ url, body: init?.body ? JSON.parse(String(init.body)) : undefined })
      if (url.startsWith('/api/tui-watch/sample')) {
        return new Response(JSON.stringify({ text: 'Claude Code\n▶ nouvelle saisie', fixture: '{"cas", []string{}}' }))
      }
      if (url === '/api/tui-watch/delete') return new Response(JSON.stringify({ ...report, samples: [] }))
      return new Response(JSON.stringify(report))
    }),
  )
})

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

describe('TuiWatchPanel', () => {
  it('shows CLI updates and unread screens, then copies and deletes a screen', async () => {
    const user = userEvent.setup()
    const writeText = vi.fn(async () => {})
    Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true })
    render(<TuiWatchPanel />)
    expect(await screen.findByText(/Mis à jour depuis 2.1.332/)).toBeInTheDocument()
    expect(screen.getByText('1 écran non reconnu dans cette version')).toBeInTheDocument()
    expect(screen.getByText('non installé')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: /▶ nouvelle saisie/ }))
    expect(await screen.findByText(/Claude Code\s+▶ nouvelle saisie/)).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Copier comme cas de test' }))
    expect(writeText).toHaveBeenCalledWith('{"cas", []string{}}')
    await user.click(screen.getByRole('button', { name: 'Supprimer' }))
    await waitFor(() => expect(calls.find(c => c.url === '/api/tui-watch/delete')?.body).toEqual({ id: 'abc' }))
    expect(await screen.findByText('Aucun écran non reconnu pour l’instant.')).toBeInTheDocument()
  })

  it('ignores a response that is not a report', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({ teams: [] }))))
    render(<TuiWatchPanel />)
    expect(await screen.findByText('Réponse inattendue du hub.')).toBeInTheDocument()
  })
})
