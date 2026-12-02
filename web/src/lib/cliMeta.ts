import type { MonitorCLIAccount, MonitorCLIUser, MonitorQuotaWindow } from '../components/monitoring/types'

export type SupportedCLI = 'claude' | 'codex' | 'agy' | 'opencode' | 'copilot'

export interface CLIBrandMeta {
  id: SupportedCLI
  label: string
  shortLabel: string
  monoCode: string
  color: string
  description: string
}

export const CLI_META: Record<SupportedCLI, CLIBrandMeta> = {
  claude: {
    id: 'claude',
    label: 'Claude Code',
    shortLabel: 'Claude',
    monoCode: 'CL',
    color: '#e27d5f',
    description: 'Anthropic Claude Code CLI',
  },
  codex: {
    id: 'codex',
    label: 'Codex CLI',
    shortLabel: 'Codex',
    monoCode: 'CX',
    color: '#5ee290',
    description: 'OpenAI Codex CLI',
  },
  agy: {
    id: 'agy',
    label: 'Antigravity',
    shortLabel: 'AGY',
    monoCode: 'AG',
    color: '#38bdf8',
    description: 'Antigravity (AGY) CLI',
  },
  opencode: {
    id: 'opencode',
    label: 'OpenCode',
    shortLabel: 'OpenCode',
    monoCode: 'OC',
    color: '#c084fc',
    description: 'OpenCode CLI',
  },
  copilot: {
    id: 'copilot',
    label: 'Copilot CLI',
    shortLabel: 'Copilot',
    monoCode: 'CP',
    color: '#66b3ff',
    description: 'GitHub Copilot CLI',
  },
}

export function getCLIMeta(cli: string | null | undefined): CLIBrandMeta {
  const key = (cli || '').toLowerCase() as SupportedCLI
  return (
    CLI_META[key] ?? {
      id: (key || 'claude') as SupportedCLI,
      label: cli || 'CLI',
      shortLabel: cli || 'CLI',
      monoCode: (cli || 'AI').slice(0, 2).toUpperCase(),
      color: 'var(--primary)',
      description: 'AI CLI',
    }
  )
}

export type QuotaTier = 'ok' | 'warning' | 'critical' | 'unknown' | 'disconnected'

export interface AccountQuotaSummary {
  maxUsedPercent: number | null
  remainingPercent: number | null
  resetsAt: number | null
  tier: QuotaTier
  windowLabel: string | null
}

function isWindowExpired(w: MonitorQuotaWindow, nowSec: number): boolean {
  return Boolean(w.expired || (w.resets_at && w.resets_at <= nowSec))
}

export function getAccountQuotaSummary(
  account: MonitorCLIAccount,
  nowSec = Math.floor(Date.now() / 1000),
): AccountQuotaSummary {
  if (!account.connected) {
    return { maxUsedPercent: null, remainingPercent: null, resetsAt: null, tier: 'disconnected', windowLabel: null }
  }
  const active = (account.windows ?? []).filter(w => !isWindowExpired(w, nowSec))
  if (active.length === 0) {
    if (account.quota_source === 'local_logs_only') {
      return { maxUsedPercent: null, remainingPercent: null, resetsAt: null, tier: 'unknown', windowLabel: null }
    }
    return { maxUsedPercent: 0, remainingPercent: 100, resetsAt: null, tier: 'ok', windowLabel: null }
  }
  const peak = active.reduce((best, w) => (w.used_percent > best.used_percent ? w : best), active[0])
  const used = Math.max(0, Math.min(100, peak.used_percent))
  const remaining = Math.max(0, 100 - used)
  const tier: QuotaTier = used >= 95 ? 'critical' : used >= 75 ? 'warning' : 'ok'
  return {
    maxUsedPercent: used,
    remainingPercent: remaining,
    resetsAt: peak.resets_at ?? null,
    tier,
    windowLabel: peak.label || null,
  }
}

export function formatResetCountdown(resetsAt?: number | null, nowSec = Math.floor(Date.now() / 1000)): string {
  if (!resetsAt) return ''
  const diff = Math.max(0, resetsAt - nowSec)
  if (diff < 60) return '< 1 min'
  const mins = Math.floor(diff / 60)
  if (mins < 60) return `${mins} min`
  const hours = Math.floor(mins / 60)
  const remMins = mins % 60
  if (hours < 24) return remMins > 0 ? `${hours} h ${String(remMins).padStart(2, '0')}` : `${hours} h`
  const days = Math.floor(hours / 24)
  return `${days} j ${hours % 24} h`
}

export interface SwitchProfileLike {
  id: string
  provider: 'claude' | 'codex' | 'agy'
  name: string
  person?: string
}

export interface RankedSwitchProfile<T extends SwitchProfileLike = SwitchProfileLike> {
  profile: T
  account: MonitorCLIAccount | null
  quota: AccountQuotaSummary | null
  sameProvider: boolean
  recommended: boolean
  recommendationReason: string | null
}

function tierRank(tier: QuotaTier | null): number {
  switch (tier) {
    case 'ok':
      return 0
    case 'unknown':
      return 1
    case 'warning':
      return 2
    case 'critical':
      return 3
    case 'disconnected':
      return 4
    default:
      return 1
  }
}

export function matchAccountForProfile(
  profile: SwitchProfileLike,
  accounts: readonly MonitorCLIAccount[],
): MonitorCLIAccount | null {
  const byId = accounts.find(a => a.id === profile.id)
  if (byId) return byId
  const personNorm = (profile.person || '').trim().toLowerCase()
  return (
    accounts.find(
      a =>
        a.cli === profile.provider &&
        (a.name === profile.name || (personNorm !== '' && (a.person || '').trim().toLowerCase() === personNorm)),
    ) ?? null
  )
}

export function rankSwitchProfiles<T extends SwitchProfileLike>(
  profiles: readonly T[],
  accounts: readonly MonitorCLIAccount[],
  sourceProvider: 'claude' | 'codex' | 'agy',
  nowSec = Math.floor(Date.now() / 1000),
): RankedSwitchProfile<T>[] {
  const enriched = profiles.map(profile => {
    const account = matchAccountForProfile(profile, accounts)
    const quota = account ? getAccountQuotaSummary(account, nowSec) : null
    return {
      profile,
      account,
      quota,
      sameProvider: profile.provider === sourceProvider,
      recommended: false,
      recommendationReason: null as string | null,
    }
  })

  enriched.sort((a, b) => {
    const ta = tierRank(a.quota?.tier ?? null)
    const tb = tierRank(b.quota?.tier ?? null)
    const groupA = ta <= 2 ? (a.sameProvider ? 0 : 1) : 2
    const groupB = tb <= 2 ? (b.sameProvider ? 0 : 1) : 2
    if (groupA !== groupB) return groupA - groupB
    if (ta !== tb) return ta - tb
    const ua = a.quota?.maxUsedPercent ?? 50
    const ub = b.quota?.maxUsedPercent ?? 50
    if (ua !== ub) return ua - ub
    return a.profile.name.localeCompare(b.profile.name)
  })

  const best = enriched.find(item => item.quota && item.quota.tier !== 'critical' && item.quota.tier !== 'disconnected')
  if (best && best.quota) {
    best.recommended = true
    const avail = best.quota.remainingPercent !== null ? `${Math.round(best.quota.remainingPercent)} % libre` : 'disponible'
    best.recommendationReason = best.sameProvider ? `Reprise native · ${avail}` : `Transfert complet · ${avail}`
  }
  return enriched
}

export function findLiveAccountForSession(
  accounts: readonly MonitorCLIAccount[],
  sessionName: string,
  preferredCli?: string | null,
): MonitorCLIAccount | null {
  if (!sessionName || accounts.length === 0) return null
  const matches = accounts.filter(a => a.live_sessions?.some(s => s.session === sessionName))
  if (matches.length === 0) return null
  if (preferredCli) {
    const exact = matches.find(a => a.cli === preferredCli)
    if (exact) return exact
  }
  return matches[0]
}

export interface CLIReadinessSummary {
  cli: 'claude' | 'codex' | 'agy'
  total: number
  connected: number
  available: number
  saturated: number
  bestAccount: MonitorCLIAccount | null
  bestQuota: AccountQuotaSummary | null
  nextResetAt: number | null
}

export function summarizeCLIReadiness(
  accounts: readonly MonitorCLIAccount[],
  nowSec = Math.floor(Date.now() / 1000),
): CLIReadinessSummary[] {
  const clis: Array<'claude' | 'codex' | 'agy'> = ['claude', 'codex', 'agy']
  return clis.map(cli => {
    const group = accounts.filter(a => a.cli === cli)
    const connected = group.filter(a => a.connected)
    const entries = connected
      .map(account => ({ account, quota: getAccountQuotaSummary(account, nowSec) }))
      .sort((a, b) => {
        const ta = tierRank(a.quota.tier)
        const tb = tierRank(b.quota.tier)
        if (ta !== tb) return ta - tb
        return (a.quota.maxUsedPercent ?? 50) - (b.quota.maxUsedPercent ?? 50)
      })

    const available = entries.filter(e => e.quota.tier === 'ok' || e.quota.tier === 'warning' || e.quota.tier === 'unknown').length
    const saturated = entries.filter(e => e.quota.tier === 'critical').length
    const best = entries[0] ?? null
    const resets = entries
      .map(e => e.quota.resetsAt)
      .filter((ts): ts is number => Boolean(ts && ts > nowSec))
      .sort((a, b) => a - b)

    return {
      cli,
      total: group.length,
      connected: connected.length,
      available,
      saturated,
      bestAccount: best?.account ?? null,
      bestQuota: best?.quota ?? null,
      nextResetAt: resets[0] ?? null,
    }
  })
}

export function filterCLIAccountsForUsername(
  accounts: readonly MonitorCLIAccount[],
  users?: readonly MonitorCLIUser[] | null,
  username?: string | null,
): MonitorCLIAccount[] {
  const norm = (username ?? '').trim().toLowerCase()
  if (!norm) return [...accounts]
  const matchedUser = (users ?? []).find(u => u.username.trim().toLowerCase() === norm)
  return accounts.filter(a => {
    if (matchedUser && a.owner && a.owner === matchedUser.id) return true
    if (a.owner_name && a.owner_name.trim().toLowerCase() === norm) return true
    return false
  })
}

export function projectFromPath(path?: string | null): { path: string; name: string } | null {
  const trimmed = (path || '').trim()
  if (!trimmed) return null
  const clean = trimmed.replace(/\/+$/, '') || '/'
  if (clean === '/') return { path: clean, name: '/' }
  const parts = clean.split('/').filter(Boolean)
  return { path: clean, name: parts[parts.length - 1] || clean }
}
