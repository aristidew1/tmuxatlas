import { cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, it, vi } from 'vitest'
import { CLIQuotasContext } from '../hooks/useCLIQuotas'
import { ConversationSwitchDialog } from './ConversationSwitchDialog'

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

it('reprend uniquement la conversation du panneau et le profil choisis', async () => {
  const target = { host_id: 'agent', session: 'projet', pane: '%12' }
  const fetch = vi.fn()
    .mockResolvedValueOnce(Response.json({
      conversation: 'conversation-du-panneau',
      provider: 'claude',
      profiles: [
        { id: 'claude-autre', provider: 'claude', name: 'Claude secondaire' },
        { id: 'codex', provider: 'codex', name: 'Codex personnel' },
        { id: 'agy', provider: 'agy', name: 'AGY personnel' },
      ],
    }))
    .mockResolvedValueOnce(Response.json({ ok: true }))
  vi.stubGlobal('fetch', fetch)
  const onResume = vi.fn()
  const user = userEvent.setup()

  render(<ConversationSwitchDialog target={target} onClose={vi.fn()} onResume={onResume} />)
  const submit = screen.getByRole('button', { name: 'Reprendre' })
  expect(submit).toBeDisabled()
  const destination = await screen.findByRole('combobox', { name: 'Compte de destination' })
  await user.selectOptions(destination, 'claude-autre')
  expect(screen.getByText(/historique natif complet/)).toBeInTheDocument()
  expect(screen.getByRole('option', { name: 'Antigravity (AGY) · AGY personnel' })).toBeInTheDocument()
  await user.selectOptions(destination, 'agy')
  expect(screen.getByText(/échanges, outils, résultats et contexte/)).toBeInTheDocument()
  await user.click(submit)

  await waitFor(() => expect(onResume).toHaveBeenCalledOnce())
  expect(fetch.mock.calls[0][0]).toBe('/api/session/switch?host_id=agent&session=projet&pane=%2512')
  const [url, request] = fetch.mock.calls[1]
  expect(url).toBe('/api/session/switch')
  expect(request.method).toBe('POST')
  expect(JSON.parse(request.body)).toEqual({
    ...target,
    conversation: 'conversation-du-panneau',
    profile: 'agy',
  })
})

it('affiche la reprise native complète pour un transfert AGY vers AGY', async () => {
  const target = { host_id: 'agent', session: 'projet', pane: '%12' }
  const fetch = vi.fn().mockResolvedValueOnce(Response.json({
    conversation: 'conversation-agy',
    provider: 'agy',
    profiles: [
      { id: 'agy-autre', provider: 'agy', name: 'AGY secondaire' },
      { id: 'codex', provider: 'codex', name: 'Codex personnel' },
    ],
  }))
  vi.stubGlobal('fetch', fetch)
  const user = userEvent.setup()

  render(<ConversationSwitchDialog target={target} onClose={vi.fn()} onResume={vi.fn()} />)
  const destination = await screen.findByRole('combobox', { name: 'Compte de destination' })
  await user.selectOptions(destination, 'agy-autre')
  expect(screen.getByText(/conversation native complète \(base, artefacts et historique\)/)).toBeInTheDocument()
})

it('recommande le compte avec le meilleur quota libre et permet de le choisir en un clic', async () => {
  const target = { host_id: 'agent', session: 'projet', pane: '%12' }
  vi.stubGlobal(
    'fetch',
    vi.fn().mockResolvedValueOnce(
      Response.json({
        conversation: 'conversation-du-panneau',
        provider: 'claude',
        profiles: [
          { id: 'claude-sature', provider: 'claude', name: 'Claude Saturé' },
          { id: 'claude-libre', provider: 'claude', name: 'Claude Libre' },
        ],
      }),
    ),
  )
  const user = userEvent.setup()

  render(
    <CLIQuotasContext.Provider
      value={{
        loading: false,
        refreshing: false,
        supported: true,
        collectedAt: null,
        users: [],
        refresh: async () => {},
        accounts: [
          {
            id: 'claude-sature',
            cli: 'claude',
            name: 'Claude Saturé',
            connected: true,
            quota_source: 'provider_cache',
            windows: [{ label: '5h', used_percent: 98, resets_at: Math.floor(Date.now() / 1000) + 3600 }],
            tokens_5h: { input: 0, cache_read: 0, output: 0, total: 0 },
            tokens_24h: { input: 0, cache_read: 0, output: 0, total: 0 },
            tokens_7d: { input: 0, cache_read: 0, output: 0, total: 0 },
          },
          {
            id: 'claude-libre',
            cli: 'claude',
            name: 'Claude Libre',
            connected: true,
            quota_source: 'provider_cache',
            windows: [{ label: '5h', used_percent: 12, resets_at: Math.floor(Date.now() / 1000) + 3600 }],
            tokens_5h: { input: 0, cache_read: 0, output: 0, total: 0 },
            tokens_24h: { input: 0, cache_read: 0, output: 0, total: 0 },
            tokens_7d: { input: 0, cache_read: 0, output: 0, total: 0 },
          },
        ],
      }}
    >
      <ConversationSwitchDialog target={target} onClose={vi.fn()} onResume={vi.fn()} />
    </CLIQuotasContext.Provider>,
  )

  const shortcut = await screen.findByRole('button', { name: /Choisir le meilleur compte \(Claude Libre\)/ })
  expect(screen.getByText('Recommandé')).toBeInTheDocument()
  await user.click(shortcut)
  expect(screen.getByRole('combobox', { name: 'Compte de destination' })).toHaveValue('claude-libre')
})
