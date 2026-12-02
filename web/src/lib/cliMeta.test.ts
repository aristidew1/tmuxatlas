import { describe, expect, it } from 'vitest'
import type { MonitorCLIAccount } from '../components/monitoring/types'
import {
  filterCLIAccountsForUsername,
  findLiveAccountForSession,
  getAccountQuotaSummary,
  projectFromPath,
  rankSwitchProfiles,
  summarizeCLIReadiness,
} from './cliMeta'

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

describe('cliMeta helpers', () => {
  it('computes quota summary tiers and handles expired windows', () => {
    const now = 2_000
    expect(getAccountQuotaSummary(makeAccount({ connected: false }), now).tier).toBe('disconnected')
    expect(
      getAccountQuotaSummary(
        makeAccount({ windows: [{ label: '5h', used_percent: 96, resets_at: 4_000 }] }),
        now,
      ),
    ).toMatchObject({ maxUsedPercent: 96, remainingPercent: 4, tier: 'critical' })
    expect(
      getAccountQuotaSummary(
        makeAccount({ windows: [{ label: '5h', used_percent: 82, resets_at: 4_000 }] }),
        now,
      ).tier,
    ).toBe('warning')
    expect(
      getAccountQuotaSummary(
        makeAccount({ windows: [{ label: '5h', used_percent: 99, resets_at: 1_000 }] }),
        now,
      ),
    ).toMatchObject({ maxUsedPercent: 0, remainingPercent: 100, tier: 'ok' })
  })

  it('ranks switch profiles with healthiest same-provider account recommended first', () => {
    const now = 2_000
    const accounts: MonitorCLIAccount[] = [
      makeAccount({
        id: 'claude-full',
        cli: 'claude',
        name: 'Claude Full',
        windows: [{ label: '5h', used_percent: 98, resets_at: 5_000 }],
      }),
      makeAccount({
        id: 'claude-fresh',
        cli: 'claude',
        name: 'Claude Fresh',
        windows: [{ label: '5h', used_percent: 18, resets_at: 5_000 }],
      }),
      makeAccount({
        id: 'codex-fresh',
        cli: 'codex',
        name: 'Codex Fresh',
        windows: [{ label: '5h', used_percent: 10, resets_at: 5_000 }],
      }),
    ]
    const profiles = [
      { id: 'claude-full', provider: 'claude' as const, name: 'Claude Full' },
      { id: 'codex-fresh', provider: 'codex' as const, name: 'Codex Fresh' },
      { id: 'claude-fresh', provider: 'claude' as const, name: 'Claude Fresh' },
    ]
    const ranked = rankSwitchProfiles(profiles, accounts, 'claude', now)
    expect(ranked.map(r => r.profile.id)).toEqual(['claude-fresh', 'codex-fresh', 'claude-full'])
    expect(ranked[0].recommended).toBe(true)
    expect(ranked[0].recommendationReason).toContain('Reprise native')
  })

  it('matches live session accounts and summarizes readiness', () => {
    const now = 2_000
    const accounts: MonitorCLIAccount[] = [
      makeAccount({
        id: 'c1',
        cli: 'claude',
        name: 'Claude A',
        windows: [{ label: '5h', used_percent: 25, resets_at: 5_000 }],
        live_sessions: [{ session: 'tmuxatlas' }],
      }),
      makeAccount({
        id: 'x1',
        cli: 'codex',
        name: 'Codex A',
        windows: [{ label: '5h', used_percent: 96, resets_at: 6_000 }],
      }),
    ]
    expect(findLiveAccountForSession(accounts, 'tmuxatlas', 'claude')?.id).toBe('c1')
    expect(findLiveAccountForSession(accounts, 'missing')?.id).toBeUndefined()

    const summary = summarizeCLIReadiness(accounts, now)
    expect(summary.find(s => s.cli === 'claude')).toMatchObject({ available: 1, saturated: 0 })
    expect(summary.find(s => s.cli === 'codex')).toMatchObject({ available: 0, saturated: 1 })
  })

  it('extracts clean project metadata from path', () => {
    expect(projectFromPath('/root/Project/Utils/tmuxatlas/')).toEqual({
      path: '/root/Project/Utils/tmuxatlas',
      name: 'tmuxatlas',
    })
    expect(projectFromPath('')).toBeNull()
  })

  it('filters CLI accounts by connected username using owner ID or owner_name', () => {
    const users = [
      { id: 'u-aris', username: 'aris' },
      { id: 'u-nova', username: 'nolwenn' },
    ]
    const accounts: MonitorCLIAccount[] = [
      makeAccount({ id: 'a1', owner: 'u-aris' }),
      makeAccount({ id: 'a2', owner_name: 'Aris' }),
      makeAccount({ id: 'n1', owner: 'u-nova', owner_name: 'nolwenn' }),
      makeAccount({ id: 'u1' }),
    ]

    expect(filterCLIAccountsForUsername(accounts, users, 'Aris').map(a => a.id)).toEqual(['a1', 'a2'])
    expect(filterCLIAccountsForUsername(accounts, users, 'nolwenn').map(a => a.id)).toEqual(['n1'])
    expect(filterCLIAccountsForUsername(accounts, users, 'unknown')).toEqual([])
    expect(filterCLIAccountsForUsername(accounts, users, null).map(a => a.id)).toEqual(['a1', 'a2', 'n1', 'u1'])
    expect(filterCLIAccountsForUsername(accounts, users, '  ').map(a => a.id)).toEqual(['a1', 'a2', 'n1', 'u1'])
  })
})
