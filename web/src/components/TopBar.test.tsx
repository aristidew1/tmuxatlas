import { cleanup, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { CLIQuotasContext } from '../hooks/useCLIQuotas'
import type { MonitorCLIAccount, MonitorCLIUser } from './monitoring/types'
import { TopBar } from './TopBar'

const emptyTokens = { input: 0, cache_read: 0, output: 0, total: 0 }

function makeAccount(overrides: Partial<MonitorCLIAccount>): MonitorCLIAccount {
  return {
    id: 'acc-1',
    cli: 'claude',
    name: 'Claude Primary',
    connected: true,
    quota_source: 'provider_cache',
    tokens_5h: emptyTokens,
    tokens_24h: emptyTokens,
    tokens_7d: emptyTokens,
    ...overrides,
  }
}

function renderTopBar(
  sidebarHidden: boolean,
  options?: {
    username?: string | null
    accounts?: MonitorCLIAccount[]
    users?: MonitorCLIUser[]
  },
) {
  const value = {
    accounts: options?.accounts ?? [],
    users: options?.users ?? [],
    collectedAt: null,
    loading: false,
    refreshing: false,
    supported: true,
    refresh: vi.fn(async () => {}),
  }
  render(
    <CLIQuotasContext.Provider value={value}>
      <TopBar
        currentView="overview"
        sidebarHidden={sidebarHidden}
        username={options?.username}
        onToggleCollapse={vi.fn()}
        onOverview={vi.fn()}
        onMonitoring={vi.fn()}
        onWall={vi.fn()}
        onOpenPalette={vi.fn()}
        onSettings={vi.fn()}
        events={[]}
        onJumpToSession={vi.fn()}
        onDismiss={vi.fn()}
        onDismissAll={vi.fn()}
      />
    </CLIQuotasContext.Provider>,
  )
  return screen.getByRole('button', { name: 'Afficher la barre latérale' })
}

describe('TopBar sidebar toggle', () => {
  afterEach(cleanup)

  it('reste réservé aux écrans où la barre latérale ne peut pas le porter', () => {
    expect(renderTopBar(false)).toHaveClass('lg:hidden')
  })

  it('reste disponible sur grand écran quand la barre latérale est masquée', () => {
    expect(renderTopBar(true)).not.toHaveClass('lg:hidden')
  })
})

describe('TopBar CLI quotas by connected user', () => {
  afterEach(cleanup)

  const users: MonitorCLIUser[] = [
    { id: 'u-aris', username: 'aris' },
    { id: 'u-nova', username: 'nolwenn' },
    { id: 'u-bob', username: 'bob' },
  ]

  const accounts: MonitorCLIAccount[] = [
    makeAccount({
      id: 'c-aris',
      cli: 'claude',
      name: 'Aris Claude',
      owner: 'u-aris',
      owner_name: 'aris',
      windows: [{ label: '5h', used_percent: 30 }],
    }),
    makeAccount({
      id: 'c-nova',
      cli: 'claude',
      name: 'Nolwenn Claude',
      owner: 'u-nova',
      owner_name: 'nolwenn',
      windows: [{ label: '5h', used_percent: 5 }],
    }),
    makeAccount({
      id: 'x-nova',
      cli: 'codex',
      name: 'Nolwenn Codex',
      owner: 'u-nova',
      owner_name: 'nolwenn',
      windows: [{ label: '5h', used_percent: 10 }],
    }),
  ]

  it('affiche uniquement les quotas des comptes CLI liés à l’utilisateur connecté', () => {
    renderTopBar(false, { username: 'aris', accounts, users })
    const btn = screen.getByRole('button', { name: /Libre/ })
    expect(btn).toHaveTextContent('Claude70%')
    expect(btn).not.toHaveTextContent('95%')
    expect(btn).not.toHaveTextContent('Codex')
  })

  it('masque le récapitulatif de quotas quand l’utilisateur connecté n’a aucun compte CLI lié', () => {
    renderTopBar(false, { username: 'bob', accounts, users })
    expect(screen.queryByRole('button', { name: /Libre/ })).not.toBeInTheDocument()
  })

  it('affiche tous les quotas quand aucun nom d’utilisateur n’est fourni', () => {
    renderTopBar(false, { username: null, accounts, users })
    const btn = screen.getByRole('button', { name: /Libre/ })
    expect(btn).toHaveTextContent('Claude95%')
    expect(btn).toHaveTextContent('Codex90%')
  })
})
