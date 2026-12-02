import { useEffect, useMemo, useState } from 'react'
import { Columns2, FolderGit2, Layers, Plus, RefreshCw, Server, Sparkles, TriangleAlert } from 'lucide-react'
import type { FreeSession, Session } from '../hooks/useSessions'
import { sessionKey } from '../hooks/useSessions'
import type { Host } from '../hooks/useHosts'
import type { ToolEvent } from '../hooks/useToolEvents'
import type { ActivitySnapshot } from '../hooks/useActivity'
import type { AccountRole } from '../hooks/useAuth'
import { useData } from '../lib/query'
import { usePreferences } from '../hooks/usePreferences'
import { useCLIQuotas } from '../hooks/useCLIQuotas'
import { releaseSession, resolveOwnerName } from '../lib/accountsApi'
import { formatResetCountdown, getCLIMeta, projectFromPath, summarizeCLIReadiness } from '../lib/cliMeta'
import { useHostLabel } from '../lib/hostLabel'
import type { NewSessionAgent } from '../lib/sessionApi'
import { useApplicationState } from '../state/provider'
import { deriveSessionAgents } from '../workspace/model'
import { Inbox } from './Inbox'
import { SessionCard } from './SessionCard'
import { Button } from './ui/Button'

interface NewSessionPreset {
  agent?: NewSessionAgent
  cwd?: string
  profile?: string
}

interface OverviewProps {
  sessions: Session[]
  freeSessions?: FreeSession[]
  hosts: Host[]
  role?: AccountRole | null
  currentUsername?: string | null
  usersById?: ReadonlyMap<string, string> | Record<string, string>
  onSessionSelect: (session: Session) => void
  getSessionEvents: (session: string) => ToolEvent[]
  getSessionActivity: (session: string) => ActivitySnapshot | undefined
  pendingAlerts: ToolEvent[]
  onJumpToSession: (session: string, windowIndex?: number, pane?: string) => void
  onDismissAlert: (evt: ToolEvent) => void
  onOpenMonitoring: () => void
  onOpenLoops?: () => void
  onOpenWall?: () => void
  onClaimSession?: (hostId: string, sessionName: string) => Promise<void>
  onReleaseSession?: (hostId: string, sessionName: string) => Promise<void>
  onCreateSession?: (preset?: NewSessionPreset) => void
}

type Stats = {
  sessions: { total: number }
  agents: { active: number; waiting: number; error: number }
  system?: { cpu_percent?: number; memory?: { percent: number } }
}

type CLIFilter = 'all' | 'claude' | 'codex' | 'agy' | 'other'
type GroupMode = 'host' | 'project'

const healthReasons: Record<string, string> = {
  offline: 'hôte hors ligne',
  stale: 'état de l’hôte obsolète',
  incompatible: 'protocole incompatible',
  'check-failed': 'vérification échouée',
  'update-rolled-back': 'mise à jour annulée après un échec',
}

function sessionProject(session: Session): { name: string; path: string | null } {
  const activeWin = session.windows.find(w => w.active) ?? session.windows[0]
  const activePane = activeWin?.panes.find(p => p.active) ?? activeWin?.panes[0]
  const fallback = session.windows.flatMap(w => w.panes).find(p => Boolean(p.current_path))
  const proj = projectFromPath(activePane?.current_path || fallback?.current_path)
  return proj ? { name: proj.name, path: proj.path } : { name: 'Sans dossier', path: null }
}

export function Overview({
  sessions,
  hosts,
  role,
  currentUsername,
  usersById,
  onSessionSelect,
  getSessionEvents,
  getSessionActivity,
  pendingAlerts,
  onJumpToSession,
  onDismissAlert,
  onOpenMonitoring,
  onOpenLoops,
  onOpenWall,
  onReleaseSession,
  onCreateSession,
}: OverviewProps) {
  const [ownershipError, setOwnershipError] = useState<string | null>(null)
  const [cliFilter, setCliFilter] = useState<CLIFilter>('all')
  const [groupBy, setGroupBy] = useState<GroupMode>(() =>
    sessions.some(s => sessionProject(s).path !== null) ? 'project' : 'host',
  )
  const { prefs } = usePreferences()
  // Counters of the local host, sampled: shared with the Monitoring page.
  const stats =
    useData<Stats | null>(
      ['stats', 'local'],
      async signal => {
        const res = await fetch('/api/stats', { signal })
        if (!res.ok) throw new Error(String(res.status))
        return (await res.json()) as Stats
      },
      { always: (prefs.overview_refresh_interval || 5) * 1000, retry: false },
    ).data ?? null
  const { accounts: cliAccounts } = useCLIQuotas()
  const appState = useApplicationState()
  const hostLabel = useHostLabel()
  const isNonAdminUser = role === 'user'

  const handleRelease = async (hostId: string, sessionName: string) => {
    setOwnershipError(null)
    try {
      if (onReleaseSession) {
        await onReleaseSession(hostId, sessionName)
      } else {
        await releaseSession(hostId, sessionName)
      }
    } catch (err) {
      setOwnershipError(err instanceof Error ? err.message : 'Impossible de libérer cette session.')
    }
  }

  const reason = Object.values(appState.state.projection.health)
    .map(health => (health.facts as unknown as { summary?: string } | undefined)?.summary)
    .find(summary => summary && healthReasons[summary])
  const active = stats?.agents.active ?? 0
  const waiting = stats?.agents.waiting ?? pendingAlerts.filter(e => e.status === 'waiting').length
  const errors = stats?.agents.error ?? pendingAlerts.filter(e => e.status === 'error').length
  const total = stats?.sessions.total ?? sessions.length

  const readiness = useMemo(
    () => (cliAccounts.length > 0 ? summarizeCLIReadiness(cliAccounts) : []),
    [cliAccounts],
  )

  const filteredSessions = useMemo(() => {
    if (cliFilter === 'all') return sessions
    return sessions.filter(session => {
      const key = sessionKey(session)
      const agents = deriveSessionAgents(session, getSessionEvents(key))
      if (cliFilter === 'other') {
        return agents.length === 0 || agents.some(a => a !== 'claude' && a !== 'codex' && a !== 'agy')
      }
      return agents.includes(cliFilter)
    })
  }, [cliFilter, getSessionEvents, sessions])

  const grouped = useMemo(() => {
    if (groupBy === 'project') {
      const map = new Map<string, { id: string; title: string; subtitle?: string; sessions: Session[] }>()
      for (const session of filteredSessions) {
        const proj = sessionProject(session)
        const key = proj.path || '__none__'
        const existing = map.get(key)
        if (existing) existing.sessions.push(session)
        else
          map.set(key, {
            id: key,
            title: proj.name,
            subtitle: proj.path || undefined,
            sessions: [session],
          })
      }
      return [...map.values()].sort((a, b) => {
        if (a.id === '__none__') return 1
        if (b.id === '__none__') return -1
        return a.title.localeCompare(b.title)
      })
    }

    const map = new Map<string, Session[]>()
    filteredSessions.forEach(session => map.set(session.host, [...(map.get(session.host) || []), session]))
    return [...map.entries()].map(([id, group]) => ({
      id,
      title:
        hosts.length > 1
          ? hostLabel(id, group[0].host_name || hosts.find(h => h.id === id)?.name || 'Hôte')
          : 'Sessions',
      subtitle: hosts.length > 1 ? id : undefined,
      sessions: group,
    }))
  }, [filteredSessions, groupBy, hostLabel, hosts])

  const filterChips: Array<{ id: CLIFilter; label: string; color?: string }> = [
    { id: 'all', label: 'Tous' },
    { id: 'claude', label: 'Claude', color: getCLIMeta('claude').color },
    { id: 'codex', label: 'Codex', color: getCLIMeta('codex').color },
    { id: 'agy', label: 'AGY', color: getCLIMeta('agy').color },
    { id: 'other', label: 'Autres' },
  ]

  return (
    <main className="atlas-hero-glow flex-1 overflow-y-auto p-4 text-sm sm:p-6">
      <div className="mx-auto flex max-w-[1360px] flex-col gap-6">
        {/* V2 Command Center Hero + Telemetry Pill */}
        <div className="flex flex-wrap items-end justify-between gap-4">
          <div>
            <div className="text-[11px] font-semibold uppercase tracking-[0.12em] text-primary">
              Command Center
            </div>
            <h1 className="mt-1 text-2xl font-semibold tracking-tight text-foreground">
              Pilote tes projets & tes modèles CLI
            </h1>
          </div>

          <div className="atlas-surface flex flex-wrap items-center gap-3 rounded-2xl px-3.5 py-2">
            <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted-foreground tabular-nums">
              <span className="inline-flex items-center gap-1.5">
                <strong className="font-semibold text-foreground">{total}</strong> session{total === 1 ? '' : 's'}
              </span>
              {active > 0 && (
                <span className="inline-flex items-center gap-1.5 rounded-full bg-success/12 px-2 py-0.5 text-success">
                  <span className="atlas-live-dot bg-success" aria-hidden="true" />
                  <strong className="font-semibold">{active}</strong> agent{active === 1 ? ' actif' : 's actifs'}
                </span>
              )}
              {waiting > 0 && (
                <span className="inline-flex items-center gap-1.5 rounded-full bg-warning/14 px-2 py-0.5 text-warning">
                  <strong className="font-semibold">{waiting}</strong> en attente
                </span>
              )}
              {errors > 0 && (
                <span className="inline-flex items-center gap-1.5 rounded-full bg-destructive/14 px-2 py-0.5 text-destructive">
                  <strong className="font-semibold">{errors}</strong> erreur{errors === 1 ? '' : 's'}
                </span>
              )}
              <button
                type="button"
                onClick={onOpenMonitoring}
                className="ui-focus-ring inline-flex min-h-7 items-center rounded-md px-1.5 text-xs text-muted-foreground underline decoration-border underline-offset-4 transition-colors hover:text-foreground"
              >
                CPU {stats?.system?.cpu_percent != null ? `${Math.round(stats.system.cpu_percent)} %` : '—'} · Mémoire{' '}
                {stats?.system?.memory ? `${Math.round(stats.system.memory.percent)} %` : '—'}
              </button>
            </div>
            {onCreateSession && (
              <Button
                type="button"
                variant="primary"
                size="sm"
                onClick={() => onCreateSession()}
                leadingIcon={<Plus size={14} aria-hidden="true" />}
              >
                Nouvelle session
              </Button>
            )}
          </div>
        </div>

        {/* Live AI CLI Readiness Strip (% libre) */}
        {readiness.length > 0 && (
          <section aria-label="Disponibilité des modèles CLI" className="grid grid-cols-1 gap-3.5 md:grid-cols-3">
            {readiness.map(item => {
              const meta = getCLIMeta(item.cli)
              const remaining = item.bestQuota?.remainingPercent
              const tier = item.bestQuota?.tier
              const barColor =
                tier === 'critical'
                  ? 'var(--destructive)'
                  : tier === 'warning'
                    ? 'var(--warning)'
                    : meta.color
              const resetStr = item.bestQuota?.resetsAt
                ? formatResetCountdown(item.bestQuota.resetsAt)
                : item.nextResetAt
                  ? formatResetCountdown(item.nextResetAt)
                  : ''
              return (
                <div
                  key={item.cli}
                  className="atlas-surface flex flex-col justify-between gap-3 rounded-2xl p-4"
                  style={{
                    borderTop: `2px solid color-mix(in oklch, ${meta.color} 55%, transparent)`,
                  }}
                >
                  <div className="flex items-center justify-between gap-2">
                    <div className="flex min-w-0 items-center gap-2.5">
                      <span
                        className="grid h-8 w-8 shrink-0 place-items-center rounded-xl font-mono text-xs font-bold"
                        style={{
                          color: meta.color,
                          background: `color-mix(in oklch, ${meta.color} 14%, transparent)`,
                          border: `1px solid color-mix(in oklch, ${meta.color} 34%, transparent)`,
                        }}
                      >
                        {meta.monoCode}
                      </span>
                      <div className="min-w-0">
                        <div className="truncate text-sm font-semibold text-foreground">{meta.label}</div>
                        <div className="truncate text-[11px] text-muted-foreground tabular-nums">
                          {item.connected === 0
                            ? 'Aucun compte connecté'
                            : `${item.available}/${item.connected} comptes dispos${item.saturated > 0 ? ` · ${item.saturated} saturé` : ''}`}
                        </div>
                      </div>
                    </div>
                    {onCreateSession && (
                      <button
                        type="button"
                        onClick={() =>
                          onCreateSession({
                            agent: item.cli,
                            ...(item.bestAccount ? { profile: item.bestAccount.id } : {}),
                          })
                        }
                        className="ui-focus-ring inline-flex min-h-7 shrink-0 items-center gap-1 rounded-lg border border-border/80 bg-secondary/70 px-2.5 py-1 text-[11px] font-medium text-foreground transition-colors hover:border-primary/45 hover:bg-primary/15"
                        title={`Lancer une session ${meta.label}`}
                      >
                        <Sparkles size={11} aria-hidden style={{ color: meta.color }} />
                        Lancer
                      </button>
                    )}
                  </div>
                  {item.bestAccount && (
                    <div className="space-y-1.5">
                      <div className="flex items-baseline justify-between gap-2 text-xs">
                        <span className="truncate text-muted-foreground">
                          Optimal : <strong className="font-medium text-foreground">{item.bestAccount.name}</strong>
                        </span>
                        <span className="shrink-0 font-mono font-semibold tabular-nums text-foreground">
                          {remaining !== null && remaining !== undefined ? `${Math.round(remaining)} % libre` : 'Prêt'}
                        </span>
                      </div>
                      <div className="h-1.5 w-full overflow-hidden rounded-full bg-input">
                        <div
                          className="h-full rounded-full transition-all"
                          style={{
                            width: `${remaining !== null && remaining !== undefined ? (remaining === 0 ? 0 : Math.max(4, Math.min(100, remaining))) : 100}%`,
                            background: barColor,
                          }}
                        />
                      </div>
                      {resetStr && (
                        <div className="text-right text-[10px] text-muted-foreground tabular-nums">
                          Reset dans {resetStr}
                        </div>
                      )}
                    </div>
                  )}
                </div>
              )
            })}
          </section>
        )}

        {ownershipError && (
          <p
            role="alert"
            className="rounded-lg border border-destructive/40 bg-destructive/10 px-3 py-2 text-xs text-destructive"
          >
            {ownershipError}
          </p>
        )}

        {reason && (
          <button
            type="button"
            onClick={onOpenMonitoring}
            className="ui-focus-ring flex min-h-11 items-center gap-2 rounded-xl border border-warning/30 bg-warning/8 px-3.5 text-xs text-warning"
          >
            <TriangleAlert size={16} aria-hidden="true" />
            Santé d’un hôte dégradée : {healthReasons[reason]} · Voir le monitoring
          </button>
        )}

        {/* Asymmetric 2-Column Command Center: Projects/Hosts Hub (Left) + Unified Action Inbox (Right) */}
        <div className="grid grid-cols-1 gap-6 xl:grid-cols-[1fr_370px]">
          <div className="min-w-0">
            {sessions.length > 0 && (
              <div className="mb-4 flex flex-wrap items-center justify-between gap-2">
                <div className="flex flex-wrap items-center gap-1" role="group" aria-label="Filtrer par CLI">
                  {filterChips.map(chip => {
                    const activeChip = cliFilter === chip.id
                    return (
                      <button
                        key={chip.id}
                        type="button"
                        aria-pressed={activeChip}
                        onClick={() => setCliFilter(chip.id)}
                        className={`ui-focus-ring inline-flex min-h-7 items-center gap-1.5 rounded-full border px-2.5 text-xs font-medium transition-colors ${
                          activeChip
                            ? 'border-primary/40 bg-primary/14 text-primary'
                            : 'border-border/70 bg-card/70 text-muted-foreground hover:text-foreground'
                        }`}
                      >
                        {chip.color && (
                          <span className="h-1.5 w-1.5 rounded-full" style={{ background: chip.color }} aria-hidden="true" />
                        )}
                        {chip.label}
                      </button>
                    )
                  })}
                </div>
                <div className="inline-flex items-center rounded-lg border border-border/70 bg-input/70 p-0.5 text-2xs">
                  <button
                    type="button"
                    aria-pressed={groupBy === 'host'}
                    onClick={() => setGroupBy('host')}
                    className={`ui-focus-ring inline-flex min-h-6 items-center gap-1 rounded-md px-2 font-medium transition-colors ${
                      groupBy === 'host' ? 'bg-card text-foreground shadow-sm' : 'text-muted-foreground hover:text-foreground'
                    }`}
                  >
                    <Server size={11} aria-hidden />
                    Par hôte
                  </button>
                  <button
                    type="button"
                    aria-pressed={groupBy === 'project'}
                    onClick={() => setGroupBy('project')}
                    className={`ui-focus-ring inline-flex min-h-6 items-center gap-1 rounded-md px-2 font-medium transition-colors ${
                      groupBy === 'project' ? 'bg-card text-foreground shadow-sm' : 'text-muted-foreground hover:text-foreground'
                    }`}
                  >
                    <Layers size={11} aria-hidden />
                    Par projet
                  </button>
                </div>
              </div>
            )}

            {sessions.length === 0 && <p className="text-muted-foreground">Aucune session disponible.</p>}
            {sessions.length > 0 && filteredSessions.length === 0 && (
              <p className="text-muted-foreground">Aucune session ne correspond à ce filtre CLI.</p>
            )}

            {grouped.map(group => (
              <section key={group.id} className="mb-6">
                <div className="mb-2.5 flex flex-wrap items-center justify-between gap-2">
                  <h2 className="flex min-w-0 items-center gap-2 text-sm font-semibold tracking-tight" title={group.subtitle || group.id}>
                    {groupBy === 'project' && <FolderGit2 size={15} className="shrink-0 text-primary" aria-hidden />}
                    <span className="truncate">{group.title}</span>
                    <span className="shrink-0 text-xs font-normal text-muted-foreground tabular-nums">({group.sessions.length})</span>
                  </h2>
                  <div className="flex shrink-0 items-center gap-1.5">
                    {group.sessions.length >= 2 && onOpenWall && (
                      <button
                        type="button"
                        onClick={onOpenWall}
                        className="ui-focus-ring inline-flex items-center gap-1 rounded-md border border-border/70 bg-secondary/40 px-2 py-1 text-2xs font-medium text-foreground transition-colors hover:border-primary/40 hover:bg-primary/12"
                        title="Ouvrir plusieurs CLI côte à côte dans le Mur"
                      >
                        <Columns2 size={11} className="text-primary" aria-hidden />
                        Split / Mur
                      </button>
                    )}
                    {groupBy === 'project' && group.subtitle && onCreateSession && (
                      <button
                        type="button"
                        onClick={() => onCreateSession({ cwd: group.subtitle })}
                        className="ui-focus-ring inline-flex items-center gap-1 rounded-md px-2 py-1 text-2xs text-muted-foreground transition-colors hover:bg-secondary hover:text-foreground"
                      >
                        <Plus size={12} aria-hidden />
                        Ouvrir ici
                      </button>
                    )}
                  </div>
                </div>
                <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
                  {group.sessions.map(session => {
                    const key = sessionKey(session)
                    const ownerName = resolveOwnerName(session.owner, {
                      usersById,
                      currentUsername,
                      currentRole: role,
                    })
                    return (
                      <SessionCard
                        key={key}
                        session={session}
                        events={getSessionEvents(key)}
                        activity={getSessionActivity(key)}
                        sparklines={!!prefs.sparklines_visible}
                        ownerName={ownerName}
                        onSelect={() => onSessionSelect(session)}
                        onRelease={isNonAdminUser ? () => void handleRelease(session.host, session.name) : undefined}
                      />
                    )
                  })}
                </div>
              </section>
            ))}
          </div>

          <aside className={`space-y-4 ${pendingAlerts.length > 0 ? 'order-first xl:order-none' : ''}`}>
            <Inbox
              events={pendingAlerts}
              multipleHosts={hosts.length > 1}
              onOpen={e => onJumpToSession(e.host ? `${e.host}/${e.session}` : e.session, e.window, e.pane)}
              onDismiss={onDismissAlert}
            />

            {onOpenLoops && (
              <div className="atlas-surface rounded-2xl p-4">
                <div className="flex items-center justify-between gap-2">
                  <div className="flex items-center gap-2 text-xs font-semibold text-foreground">
                    <RefreshCw size={13} className="text-primary" aria-hidden />
                    Boucles · Relais multi-CLI
                  </div>
                  <button
                    type="button"
                    onClick={onOpenLoops}
                    className="ui-focus-ring text-2xs font-medium text-primary hover:underline"
                  >
                    Ouvrir →
                  </button>
                </div>
                <p className="mt-1.5 text-2xs leading-relaxed text-muted-foreground">
                  Supervise tes missions continues entre abonnements Claude, Codex et AGY avec revue et diff intégrés.
                </p>
              </div>
            )}
          </aside>
        </div>
      </div>
    </main>
  )
}
