import { useCallback, useEffect, useMemo, useState } from 'react'
import {
  CheckCircle2,
  Clock,
  FolderGit2,
  GitBranch,
  Infinity as InfinityIcon,
  Pause,
  Play,
  Plus,
  RefreshCw,
  RotateCcw,
  ShieldAlert,
  ShieldCheck,
  TriangleAlert,
} from 'lucide-react'
import type { Session } from '../../hooks/useSessions'
import { useCLIQuotas } from '../../hooks/useCLIQuotas'
import { getBrandStorage, setBrandStorage } from '../../lib/brandStorage'
import { getAccountQuotaSummary, getCLIMeta } from '../../lib/cliMeta'
import { Button, EmptyState } from '../ui'
import { LoopFormDialog } from './LoopFormDialog'
import { LoopInspectorDrawer } from './LoopInspectorDrawer'
import { ProposalBoard } from './ProposalBoard'
import { ProposalLoopDialog } from './ProposalLoopDialog'
import {
  cliMeta,
  deriveAvailableSubscriptions,
  formatCountdown,
  loopColumnOf,
  loopNeedsAttention,
  loopProjectName,
  matchQuotaAccount,
  statusMeta,
  type LoopColumnKey,
} from './loopHelpers'
import { errorText, queryClient, useData } from '../../lib/query'
import {
  LOOPS_LIST,
  LOOPS_META,
  loopLogKey,
  deleteLoop,
  fetchLoopLogs,
  fetchLoops,
  fetchLoopsMeta,
  openAccountLogin,
  openCliChat,
  pauseLoop,
  queueInstruction,
  reviewLoop,
  startLoop,
  stopLoop,
  workerAction,
  type CLIAvailability,
  type LoopCLI,
  type LoopItem,
  type LoopLogResponse,
  type LoopProfile,
  type LoopsMeta,
  type WorkerActionType,
} from './loopsApi'

interface LoopsPageProps {
  currentUsername?: string | null
  sessions: Session[]
  onOpenSession: (key: string) => void
  onRefreshSessions?: () => Promise<void> | void
}

const KANBAN_COLUMNS: { key: LoopColumnKey; title: string; subtitle: string; frameClass: string }[] = [
  {
    key: 'action',
    title: 'Action requise',
    subtitle: 'Décision, revue ou limite',
    frameClass: 'border-warning/35 bg-warning/[0.04]',
  },
  {
    key: 'running',
    title: 'En exécution',
    subtitle: 'Relais actif en cours',
    frameClass: 'border-primary/30 bg-primary/[0.03]',
  },
  {
    key: 'waiting',
    title: 'En attente / Pause',
    subtitle: 'Quota ou pause manuelle',
    frameClass: 'border-border/80 bg-card/35',
  },
  {
    key: 'achieved',
    title: 'Validées',
    subtitle: 'Approuvées après revue',
    frameClass: 'border-success/25 bg-success/[0.03]',
  },
]

/** Proposals waiting for the user, in progress and merged, on a Kanban card. */
function ProposalCounts({ loop }: { loop: LoopItem }) {
  const proposals = loop.proposals ?? []
  const waiting = proposals.filter(p => p.status === 'pending' && p.stage === 'decide').length
  const open = proposals.filter(p => p.status === 'pending' && p.stage !== 'decide').length
  const merged = proposals.filter(p => p.delivered).length
  return (
    <>
      {waiting > 0 && (
        <span className="rounded-full border border-warning/40 bg-warning/10 px-1.5 py-0.5 font-medium text-warning">
          {waiting} à décider
        </span>
      )}
      {open > 0 && (
        <span className="rounded-full border border-border bg-background/60 px-1.5 py-0.5 tabular-nums">{open} en cours</span>
      )}
      {merged > 0 && (
        <span className="rounded-full border border-success/30 bg-success/10 px-1.5 py-0.5 text-success">{merged} fusionnée{merged > 1 ? 's' : ''}</span>
      )}
      {loop.delivery?.state === 'failed' && (
        <span className="rounded-full border border-destructive/35 bg-destructive/10 px-1.5 py-0.5 text-destructive">Fusion en échec</span>
      )}
      {proposals.length === 0 && <span className="rounded-full border border-border bg-background/60 px-1.5 py-0.5">Propositions</span>}
    </>
  )
}

function uniquePeople(profiles: LoopProfile[] | undefined): string[] {
  if (!profiles) return []
  const seen = new Set<string>()
  const out: string[] = []
  for (const profile of profiles) {
    const person = profile.person?.trim()
    if (person && !seen.has(person.toLowerCase())) {
      seen.add(person.toLowerCase())
      out.push(person)
    }
  }
  return out
}

function defaultPersonFor(profiles: LoopProfile[] | undefined, saved?: string): string {
  const people = uniquePeople(profiles)
  if (saved && people.some(p => p.toLowerCase() === saved.toLowerCase())) {
    return people.find(p => p.toLowerCase() === saved.toLowerCase()) || ''
  }
  return people[0] || ''
}

const NO_LOOPS: LoopItem[] = []

export function LoopsPage({ onOpenSession, onRefreshSessions, currentUsername }: LoopsPageProps) {
  // The server announces each save of a loop: no polling while the connection is up. An active
  // loop keeps a slower check, for what its agents change without a save.
  const activeInCache =
    queryClient.getQueryData<LoopItem[]>(LOOPS_LIST)?.some(l => l.status === 'running' || l.status === 'waiting_reset') ?? false
  const loopsQuery = useData<LoopItem[]>(LOOPS_LIST, fetchLoops, {
    poll: activeInCache ? 2000 : 10000,
    always: activeInCache ? 10_000 : false,
  })
  const metaQuery = useData<LoopsMeta>(LOOPS_META, signal => fetchLoopsMeta(signal), { staleTime: 30_000 })
  const loops = loopsQuery.data ?? NO_LOOPS
  const meta = metaQuery.data ?? null
  const loading = loopsQuery.isPending || metaQuery.isPending
  const setLoops = useCallback((next: LoopItem[] | ((previous: LoopItem[]) => LoopItem[])) => {
    queryClient.setQueryData<LoopItem[]>(LOOPS_LIST, previous => (typeof next === 'function' ? next(previous ?? []) : next))
  }, [])
  const setMeta = useCallback((next: LoopsMeta) => queryClient.setQueryData(LOOPS_META, next), [])
  const [actionError, setError] = useState<string | null>(null)
  const loadFailure = loopsQuery.error ?? metaQuery.error
  const error = actionError ?? (loadFailure ? errorText(loadFailure, 'Impossible de charger les boucles.') : null)
  const [actionBusy, setActionBusy] = useState<string | null>(null)
  const [nowMs, setNowMs] = useState(() => Date.now())

  const { accounts: quotaAccounts } = useCLIQuotas()

  // Project context & filter
  const [selectedProject, setSelectedProject] = useState(() => getBrandStorage('loops-chat-project') || '')
  const [projectFilter, setProjectFilter] = useState<string>('all')

  // Default account for contextual chats
  const [chatPersons, setChatPersons] = useState<Record<LoopCLI, string>>(() => ({
    claude: getBrandStorage('loops-person-claude') || '',
    codex: getBrandStorage('loops-person-codex') || '',
    agy: getBrandStorage('loops-person-agy') || '',
  }))

  // Slide-over inspector drawer state
  const [drawerLoopId, setDrawerLoopId] = useState<string | null>(null)
  const [selectedIter, setSelectedIter] = useState<number>(0)

  // Proposals loop dialog: the default way to create a loop
  const [proposalDialog, setProposalDialog] = useState<{ open: boolean; editing: LoopItem | null }>({ open: false, editing: null })

  // Create / Edit modal state (classic loops)
  const [modalOpen, setModalOpen] = useState(false)
  const [editingLoop, setEditingLoop] = useState<LoopItem | null>(null)
  const [modalInitialProject, setModalInitialProject] = useState('')

  const [lastVisit] = useState(() => getBrandStorage(`loops-last-visit:${currentUsername || 'local'}`) || '')
  useEffect(() => {
    setBrandStorage(`loops-last-visit:${currentUsername || 'local'}`, new Date().toISOString())
  }, [currentUsername])

  const loadAll = useCallback(() => {
    setError(null)
    void loopsQuery.refetch()
    void metaQuery.refetch()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [loopsQuery.refetch, metaQuery.refetch])

  // The first answer picks the project and the accounts of the quick chats.
  useEffect(() => {
    if (!meta) return
    setSelectedProject(current => {
      if (current) return current
      const first = meta.projects[0]?.path || ''
      if (first) setBrandStorage('loops-chat-project', first)
      return first
    })
    setChatPersons(prev => {
      const next = {
        claude: defaultPersonFor(meta.accounts.claude, prev.claude),
        codex: defaultPersonFor(meta.accounts.codex, prev.codex),
        agy: defaultPersonFor(meta.accounts.agy, prev.agy),
      }
      return next.claude === prev.claude && next.codex === prev.codex && next.agy === prev.agy ? prev : next
    })
  }, [meta])

  const hasActiveLoop = loops.some(l => l.status === 'running' || l.status === 'waiting_reset')
  const hasWaitingTimer = loops.some(
    l => l.status === 'waiting_reset' || l.workers?.some(w => w.status === 'rate_limited'),
  )

  useEffect(() => {
    if (!hasWaitingTimer) return
    setNowMs(Date.now())
    const timer = window.setInterval(() => setNowMs(Date.now()), 1000)
    return () => window.clearInterval(timer)
  }, [hasWaitingTimer])

  const availableSubscriptions = useMemo(() => deriveAvailableSubscriptions(meta), [meta])

  const availabilityByCLI = useMemo(() => {
    const map: Partial<Record<LoopCLI, CLIAvailability>> = {}
    for (const item of meta?.clis ?? []) map[item.cli] = item
    return map
  }, [meta])

  const visibleLoops = useMemo(() => {
    const rank = (l: LoopItem) =>
      l.outcome === 'blocked' || l.status === 'error'
        ? 0
        : l.outcome === 'review' || l.outcome === 'limit'
          ? 1
          : l.status === 'running'
            ? 2
            : 3
    const list = projectFilter === 'all' ? [...loops] : loops.filter(l => l.project_dir === projectFilter)
    return list.sort((a, b) => rank(a) - rank(b))
  }, [loops, projectFilter])

  const drawerLoop = useMemo(
    () => (drawerLoopId ? loops.find(l => l.id === drawerLoopId) ?? null : null),
    [loops, drawerLoopId],
  )

  useEffect(() => {
    setSelectedIter(0)
  }, [drawerLoop?.id])

  useEffect(() => {
    if (!drawerLoop) {
      setSelectedIter(0)
      return
    }
    const latest = drawerLoop.iterations[drawerLoop.iterations.length - 1]?.number ?? 0
    setSelectedIter(prev => {
      if (prev > 0 && drawerLoop.iterations.some(i => i.number === prev)) return prev
      return latest
    })
  }, [drawerLoop?.id, drawerLoop?.iterations.length])

  // The output of a running iteration is a stream: read every 2 s while it runs.
  const logQuery = useData<LoopLogResponse>(
    loopLogKey(drawerLoop?.id ?? '', selectedIter),
    signal => fetchLoopLogs(drawerLoop!.id, selectedIter || undefined, signal),
    { enabled: Boolean(drawerLoop), always: drawerLoop?.status === 'running' ? 2000 : false, retry: false },
  )
  const logData = drawerLoop ? (logQuery.data ?? null) : null

  const handleSelectProject = (path: string) => {
    setSelectedProject(path)
    if (path.trim()) setBrandStorage('loops-chat-project', path.trim())
  }

  const handleProjectFilterChange = (next: string) => {
    setProjectFilter(next)
    if (next !== 'all') {
      handleSelectProject(next)
    }
  }

  const handleOpenChat = async (cli: LoopCLI, cwdOverride?: string, personOverride?: string) => {
    const cwd = (cwdOverride || selectedProject).trim()
    if (!cwd) {
      setError('Choisissez un dossier projet avant d’ouvrir un chat.')
      return
    }
    const person = personOverride !== undefined ? personOverride : chatPersons[cli]
    setActionBusy(`chat-${cli}`)
    setError(null)
    try {
      const res = await openCliChat({
        cli,
        cwd,
        ...(person && { person }),
        ...(cwdOverride && drawerLoop
          ? {
              prompt: `Discussion de la boucle ${drawerLoop.name}\nObjectif : ${drawerLoop.prompt}\nCritères : ${drawerLoop.criteria || ''}\nMémoire : ${drawerLoop.memory || drawerLoop.last_summary || ''}\nCette discussion ne modifie pas les consignes du moteur.`,
            }
          : {}),
      })
      if (!cwdOverride) {
        setBrandStorage('loops-chat-project', cwd)
      }
      await onRefreshSessions?.()
      onOpenSession(res.key)
    } catch (err) {
      setError(err instanceof Error ? err.message : `Impossible d’ouvrir le chat ${cli}.`)
    } finally {
      setActionBusy(null)
    }
  }

  const openCreateModal = (projectOverride?: string) => {
    setEditingLoop(null)
    setModalInitialProject(
      projectOverride || (projectFilter !== 'all' ? projectFilter : selectedProject || meta?.projects[0]?.path || ''),
    )
    setModalOpen(true)
  }

  const openProposalDialog = (editing: LoopItem | null = null) => setProposalDialog({ open: true, editing })

  const openEditModal = (loop: LoopItem) => {
    if (loop.mode === 'proposals') {
      openProposalDialog(loop)
      return
    }
    setEditingLoop(loop)
    setModalInitialProject(loop.project_dir)
    setModalOpen(true)
  }

  const runLoopAction = async (id: string, action: 'start' | 'pause' | 'stop' | 'delete') => {
    setActionBusy(`${action}-${id}`)
    setError(null)
    try {
      if (action === 'delete') {
        await deleteLoop(id)
        setLoops(prev => prev.filter(item => item.id !== id))
        if (drawerLoopId === id) setDrawerLoopId(null)
        return
      }
      const updated =
        action === 'start' ? await startLoop(id) : action === 'pause' ? await pauseLoop(id) : await stopLoop(id)
      setLoops(prev => prev.map(item => (item.id === updated.id ? updated : item)))
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Action impossible.')
    } finally {
      setActionBusy(null)
    }
  }

  const runWorkerAction = async (
    loopId: string,
    payload: {
      worker_id?: string
      action: WorkerActionType
      cli?: LoopCLI
      person?: string
      label?: string
    },
  ) => {
    const busyKey = payload.worker_id ? `${payload.action}-${payload.worker_id}` : payload.action
    setActionBusy(busyKey)
    setError(null)
    try {
      const updated = await workerAction({ loop_id: loopId, ...payload })
      setLoops(prev => prev.map(item => (item.id === updated.id ? updated : item)))
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Impossible de modifier cet abonnement.')
    } finally {
      setActionBusy(null)
    }
  }

  const handleReview = async (id: string) => {
    setActionBusy(`review-${id}`)
    setError(null)
    try {
      const updated = await reviewLoop(id)
      setLoops(prev => prev.map(l => (l.id === updated.id ? updated : l)))
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Impossible de valider cette boucle.')
    } finally {
      setActionBusy(null)
    }
  }

  const handleSendInstruction = async (id: string, text: string) => {
    setError(null)
    try {
      const updated = await queueInstruction(id, text)
      setLoops(prev => prev.map(l => (l.id === updated.id ? updated : l)))
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Impossible de transmettre la consigne.')
    }
  }

  const handleLoopUpdated = (updated: LoopItem) => setLoops(prev => prev.map(item => (item.id === updated.id ? updated : item)))

  // Reconnects a logged-out account: the launcher's login opens in a terminal.
  const handleReconnect = async (cli: LoopCLI, person: string) => {
    setError(null)
    try {
      const res = await openAccountLogin(cli, person)
      setProposalDialog(prev => ({ ...prev, open: false }))
      await onRefreshSessions?.()
      onOpenSession(res.key)
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Impossible d’ouvrir la connexion du compte.')
    }
  }

  const refreshAccounts = async () => {
    try {
      setMeta(await fetchLoopsMeta(undefined, true))
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Impossible de vérifier les comptes.')
    }
  }

  const missionLabels = useMemo(() => {
    const map: Record<string, string> = { free: 'Choix libre' }
    for (const m of meta?.missions ?? []) map[m.id] = m.label
    return map
  }, [meta])

  const recentUpdates = useMemo(
    () => loops.filter(l => !lastVisit || l.updated_at > lastVisit).slice(0, 6),
    [loops, lastVisit],
  )

  const actionCount = loops.filter(loopNeedsAttention).length
  const runningCount = loops.filter(l => l.status === 'running').length

  const drawerIndex = drawerLoop ? visibleLoops.findIndex(l => l.id === drawerLoop.id) : -1
  const navigateDrawer = (delta: -1 | 1) => {
    if (visibleLoops.length <= 1) return
    const base = drawerIndex >= 0 ? drawerIndex : 0
    const next = (base + delta + visibleLoops.length) % visibleLoops.length
    setDrawerLoopId(visibleLoops[next].id)
  }

  return (
    <main className="atlas-hero-glow flex flex-1 flex-col overflow-hidden text-sm">
      {/* Fleet Header + Global Shared Account Pool */}
      <header className="shrink-0 space-y-3 border-b border-border/80 bg-card/30 px-4 py-3.5 sm:px-6">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div>
            <div className="flex flex-wrap items-center gap-2.5">
              <h1 className="text-xl font-semibold tracking-tight text-foreground">Boucles</h1>
              {loops.length > 0 && (
                <span className="rounded-full border border-border bg-background/70 px-2.5 py-0.5 text-2xs tabular-nums text-muted-foreground">
                  {loops.length} boucle{loops.length > 1 ? 's' : ''} · {actionCount} à décider · {runningCount} en cours
                </span>
              )}
            </div>
            <p className="mt-0.5 text-xs text-muted-foreground">
              Pipeline multi-CLI et disponibilité des comptes partagés à l’échelle du serveur.
            </p>
          </div>

          <div className="flex flex-wrap items-center gap-2">
            {(meta?.projects.length ?? 0) > 0 && (
              <select
                aria-label="Filtrer par projet"
                value={projectFilter}
                onChange={e => handleProjectFilterChange(e.target.value)}
                className="rounded-lg border border-border bg-input px-2.5 py-1.5 text-xs text-foreground outline-none focus:border-primary"
              >
                <option value="all">Tous les projets ({loops.length})</option>
                {meta?.projects.map(p => (
                  <option key={p.path} value={p.path}>
                    {p.name}
                  </option>
                ))}
              </select>
            )}
            <Button
              variant="secondary"
              size="sm"
              onClick={() => loadAll()}
              leadingIcon={<RefreshCw size={14} />}
              disabled={loading}
            >
              Actualiser
            </Button>
            <Button variant="primary" size="sm" onClick={() => openProposalDialog()} leadingIcon={<Plus size={14} />}>
              Nouvelle boucle
            </Button>
          </div>
        </div>

        {error && (
          <div
            role="alert"
            className="flex items-center gap-2 rounded-xl border border-destructive/40 bg-destructive/10 px-3 py-2 text-xs text-destructive"
          >
            <TriangleAlert size={15} className="shrink-0" />
            <span className="flex-1">{error}</span>
            <button type="button" className="underline" onClick={() => setError(null)}>
              Fermer
            </button>
          </div>
        )}

        {/* Global Shared Account Pool Bar */}
        {availableSubscriptions.length > 0 && (
          <div className="grid grid-cols-2 gap-2 sm:grid-cols-3 xl:grid-cols-6">
            {availableSubscriptions.map(sub => {
              const cliBrand = getCLIMeta(sub.cli)
              const quotaAcc = matchQuotaAccount(sub, quotaAccounts)
              const quotaSummary = quotaAcc ? getAccountQuotaSummary(quotaAcc, Math.floor(nowMs / 1000)) : null

              const activeLoop = loops.find(
                l =>
                  l.status === 'running' &&
                  (l.active_worker_id === sub.id ||
                    (l.workers ?? []).some(w => w.id === sub.id && w.status === 'running')),
              )

              const limitedLoops = loops.filter(l =>
                (l.workers ?? []).some(w => w.id === sub.id && w.status === 'rate_limited'),
              )
              const limitedWorker = limitedLoops
                .flatMap(l => l.workers ?? [])
                .find(w => w.id === sub.id && w.status === 'rate_limited')

              const isLimited = Boolean(limitedWorker) || quotaSummary?.tier === 'critical'
              const usedPercent =
                limitedWorker ? 100 : quotaSummary?.maxUsedPercent !== null && quotaSummary?.maxUsedPercent !== undefined ? quotaSummary.maxUsedPercent : null
              const remainingLabel = limitedWorker?.reset_at
                ? formatCountdown(limitedWorker.reset_at, nowMs)
                : quotaSummary?.remainingPercent !== null && quotaSummary?.remainingPercent !== undefined
                  ? `${Math.round(quotaSummary.remainingPercent)}%`
                  : 'Prêt'

              const barColor = isLimited
                ? 'var(--destructive)'
                : usedPercent !== null && usedPercent >= 75
                  ? 'var(--warning)'
                  : cliBrand.color

              const displayTitle = sub.person ? `${cliBrand.shortLabel} · ${sub.person}` : sub.label || cliBrand.label

              return (
                <div
                  key={sub.id}
                  className={`rounded-xl border px-2.5 py-2 text-2xs transition-colors ${
                    isLimited
                      ? 'border-warning/35 bg-warning/[0.06]'
                      : activeLoop
                        ? 'border-primary/45 bg-primary/[0.08]'
                        : 'border-border/70 bg-input/70'
                  }`}
                >
                  <div className="flex items-center justify-between gap-1">
                    <span className="flex min-w-0 items-center gap-1.5 font-medium text-foreground">
                      <span
                        className="h-1.5 w-1.5 shrink-0 rounded-full"
                        style={{ background: isLimited ? 'var(--warning)' : cliBrand.color }}
                      />
                      <span className="truncate">{displayTitle}</span>
                    </span>
                    <span className="shrink-0 font-mono text-[10px] tabular-nums text-muted-foreground">
                      {remainingLabel}
                    </span>
                  </div>

                  <div className="mt-1.5 h-1 w-full overflow-hidden rounded-full bg-border/60">
                    <div
                      className="h-full rounded-full transition-all duration-300"
                      style={{
                        width: `${usedPercent === null ? 24 : usedPercent === 0 ? 0 : Math.max(4, usedPercent)}%`,
                        background: barColor,
                        opacity: usedPercent === null ? 0.35 : 1,
                      }}
                    />
                  </div>

                  <div className="mt-1 flex items-center justify-between gap-1 text-[10px]">
                    {activeLoop ? (
                      <button
                        type="button"
                        onClick={() => setDrawerLoopId(activeLoop.id)}
                        className="truncate text-left font-medium text-primary hover:underline"
                      >
                        Réservé : {activeLoop.name}
                      </button>
                    ) : isLimited && limitedLoops[0] ? (
                      <>
                        <span className="text-warning">Limité</span>
                        <button
                          type="button"
                          onClick={() =>
                            void runWorkerAction(limitedLoops[0].id, {
                              worker_id: sub.id,
                              action: 'wake',
                            })
                          }
                          className="font-semibold text-warning hover:underline"
                        >
                          Réveiller
                        </button>
                      </>
                    ) : (
                      <span className="text-success/90">Disponible</span>
                    )}
                  </div>
                </div>
              )
            })}
          </div>
        )}

        {/* Discreet single-line recent activity strip */}
        {loops.length > 0 && recentUpdates.length > 0 && (
          <div className="flex flex-wrap items-center gap-1.5 text-2xs text-muted-foreground">
            <span className="font-semibold uppercase tracking-wider">
              {lastVisit ? 'Depuis ta dernière visite :' : 'Activité récente :'}
            </span>
            {recentUpdates.map(l => (
              <button
                key={l.id}
                type="button"
                onClick={() => {
                  handleSelectProject(l.project_dir)
                  setDrawerLoopId(l.id)
                }}
                className="inline-flex max-w-[240px] items-center gap-1.5 rounded-full border border-border/70 bg-background/60 px-2.5 py-0.5 text-foreground transition-colors hover:border-primary/45"
              >
                <span className="truncate font-medium">{l.name}</span>
                {l.outcome === 'review' && <span className="shrink-0 text-warning">· À examiner</span>}
              </button>
            ))}
          </div>
        )}
      </header>

      {/* Main Content */}
      {loops.length === 0 ? (
        <div className="flex flex-1 items-center justify-center overflow-y-auto p-6">
          <div className="atlas-surface w-full max-w-2xl rounded-2xl px-6 py-12">
            <EmptyState
              icon={<FolderGit2 size={24} />}
              title="Quel objectif veux-tu faire avancer ?"
              description={
                selectedProject
                  ? `Crée une mission pour ce projet : ${selectedProject}`
                  : 'Choisis un projet et confie un objectif à tes agents.'
              }
              action={
                <Button
                  variant="primary"
                  onClick={() => openProposalDialog()}
                  leadingIcon={<Plus size={14} />}
                >
                  Créer une boucle
                </Button>
              }
            />
          </div>
        </div>
      ) : visibleLoops.length === 0 ? (
        <div className="flex flex-1 items-center justify-center overflow-y-auto p-6">
          <div className="atlas-surface w-full max-w-xl rounded-2xl px-6 py-10 text-center">
            <p className="font-medium text-foreground">Aucune boucle sur ce projet pour le moment.</p>
            <div className="mt-3 flex flex-wrap justify-center gap-2">
              <Button variant="secondary" size="sm" onClick={() => setProjectFilter('all')}>
                Afficher tous les projets
              </Button>
              <Button variant="primary" size="sm" onClick={() => openProposalDialog()} leadingIcon={<Plus size={13} />}>
                Nouvelle boucle
              </Button>
            </div>
          </div>
        </div>
      ) : (
        <div className="grid min-h-0 flex-1 grid-cols-1 gap-3.5 overflow-y-auto p-4 sm:p-5 md:grid-cols-2 xl:grid-cols-4">
          {KANBAN_COLUMNS.map(col => {
            const colLoops = visibleLoops.filter(l => loopColumnOf(l) === col.key)
            return (
              <section
                key={col.key}
                aria-label={col.title}
                className={`flex min-h-0 flex-col rounded-2xl border p-3 ${col.frameClass}`}
              >
                <div className="mb-3 flex items-center justify-between px-1">
                  <div>
                    <h2 className="text-xs font-semibold text-foreground">{col.title}</h2>
                    <p className="text-[10px] text-muted-foreground">{col.subtitle}</p>
                  </div>
                  <span className="rounded-full bg-background/70 px-2 py-0.5 font-mono text-2xs font-semibold text-foreground">
                    {colLoops.length}
                  </span>
                </div>

                <div className="flex-1 space-y-2.5 overflow-y-auto pr-0.5">
                  {colLoops.length === 0 ? (
                    <div className="rounded-xl border border-dashed border-border/60 px-3 py-6 text-center text-2xs text-muted-foreground">
                      Aucune boucle ici
                    </div>
                  ) : (
                    colLoops.map(loop => {
                      const status = statusMeta[loop.status] || statusMeta.idle
                      const projectName = loopProjectName(loop, meta?.projects ?? [])
                      const workers = loop.workers ?? []
                      const activeWorker = workers.find(w => w.id === loop.active_worker_id)
                      const lastIter = loop.iterations[loop.iterations.length - 1]
                      const displayCLI = activeWorker?.cli || lastIter?.cli || loop.cli
                      const displayPerson = activeWorker?.person || lastIter?.person || loop.person
                      const isActive = loop.status === 'running' || loop.status === 'waiting_reset'

                      return (
                        <div
                          key={loop.id}
                          role="button"
                          tabIndex={0}
                          data-testid={`loop-card-${loop.id}`}
                          onClick={() => setDrawerLoopId(loop.id)}
                          onKeyDown={e => {
                            if (e.key === 'Enter' || e.key === ' ') {
                              e.preventDefault()
                              setDrawerLoopId(loop.id)
                            }
                          }}
                          className="atlas-surface atlas-card-interactive cursor-pointer space-y-2.5 rounded-xl p-3.5 text-left"
                        >
                          <div className="flex items-start justify-between gap-2">
                            <div className="min-w-0">
                              <div className="text-[10px] font-semibold uppercase tracking-wider text-primary">
                                {projectName}
                              </div>
                              <h3 className="mt-0.5 truncate text-xs font-semibold text-foreground">{loop.name}</h3>
                            </div>
                            <span
                              className={`shrink-0 rounded-full border px-2 py-0.5 text-[10px] font-medium ${status.className}`}
                            >
                              {loop.outcome === 'review'
                                ? 'À examiner'
                                : loop.outcome === 'blocked'
                                  ? 'Bloquée'
                                  : loop.outcome === 'limit'
                                    ? 'Limite'
                                    : loop.outcome === 'achieved'
                                      ? 'Validée'
                                      : status.label}
                            </span>
                          </div>

                          <div className="flex flex-wrap items-center gap-1.5 text-[10px] text-muted-foreground">
                            {loop.branch && (
                              <span className="inline-flex items-center gap-1 font-mono text-foreground/80">
                                <GitBranch size={10} className="text-primary" />
                                {loop.branch}
                              </span>
                            )}
                            {loop.mode === 'proposals' ? (
                              <ProposalCounts loop={loop} />
                            ) : loop.max_iterations === 0 ? (
                              <span className="inline-flex items-center gap-1 rounded-full border border-primary/30 bg-primary/10 px-1.5 py-0.5 font-medium text-primary">
                                <InfinityIcon size={10} />
                                Continu · Passe #{loop.current_iteration}
                              </span>
                            ) : (
                              <span className="rounded-full border border-border bg-background/60 px-1.5 py-0.5 font-mono tabular-nums">
                                Passe {loop.current_iteration}/{loop.max_iterations}
                              </span>
                            )}
                          </div>

                          <p className="line-clamp-2 text-2xs leading-relaxed text-muted-foreground">
                            {loop.last_summary || loop.prompt}
                          </p>

                          {lastIter?.result?.decision && (
                            <div className="flex items-start gap-1.5 rounded-lg border border-destructive/35 bg-destructive/10 px-2 py-1.5 text-[10px] text-destructive">
                              <ShieldAlert size={12} className="mt-0.5 shrink-0" />
                              <span className="line-clamp-2">{lastIter.result.decision}</span>
                            </div>
                          )}

                          {lastIter?.verification && (
                            <div
                              className={`flex items-center justify-between gap-2 rounded-lg border px-2 py-1 text-[10px] font-medium ${
                                lastIter.verification.passed
                                  ? 'border-success/30 bg-success/10 text-success'
                                  : 'border-destructive/35 bg-destructive/10 text-destructive'
                              }`}
                            >
                              <span className="inline-flex items-center gap-1">
                                <ShieldCheck size={11} />
                                Contrôle Atlas {lastIter.verification.passed ? 'OK' : 'Échoué'}
                              </span>
                              {lastIter.changed_files > 0 && (
                                <span className="font-mono tabular-nums">{lastIter.changed_files}f</span>
                              )}
                            </div>
                          )}

                          {loop.status === 'waiting_reset' && loop.next_reset_at && (
                            <div className="flex items-center gap-1.5 rounded-lg border border-warning/35 bg-warning/10 px-2 py-1 font-mono text-[10px] text-warning">
                              <Clock size={11} />
                              Reprise dans {formatCountdown(loop.next_reset_at, nowMs)}
                            </div>
                          )}

                          <div
                            className="flex items-center justify-between gap-2 border-t border-border/60 pt-2"
                            onClick={e => e.stopPropagation()}
                          >
                            <span className={`rounded border px-1.5 py-0.5 text-[10px] font-semibold ${cliMeta[displayCLI].badge}`}>
                              {displayCLI}
                              {displayPerson ? ` · ${displayPerson}` : ''}
                            </span>

                            <div className="flex items-center gap-1">
                              {col.key === 'action' && loop.mode !== 'proposals' && !isActive && loop.iterations.length > 0 && (
                                <button
                                  type="button"
                                  onClick={() => void handleReview(loop.id)}
                                  className="rounded-md bg-success px-2 py-1 text-[10px] font-semibold text-primary-foreground hover:brightness-110"
                                >
                                  Valider
                                </button>
                              )}
                              {loop.status === 'running' && (
                                <button
                                  type="button"
                                  disabled={loop.pause_requested || actionBusy === `pause-${loop.id}`}
                                  onClick={() => void runLoopAction(loop.id, 'pause')}
                                  className="inline-flex items-center gap-1 rounded-md border border-border bg-background/70 px-2 py-1 text-[10px] font-medium text-foreground hover:bg-secondary disabled:opacity-50"
                                >
                                  <Pause size={10} />
                                  Pause
                                </button>
                              )}
                              {loop.status === 'waiting_reset' && (
                                <button
                                  type="button"
                                  onClick={() => void runWorkerAction(loop.id, { action: 'wake' })}
                                  className="inline-flex items-center gap-1 rounded-md bg-primary px-2 py-1 text-[10px] font-semibold text-primary-foreground"
                                >
                                  <RotateCcw size={10} />
                                  Réveiller
                                </button>
                              )}
                              {!isActive && loop.outcome !== 'achieved' && (
                                <button
                                  type="button"
                                  onClick={() => void runLoopAction(loop.id, 'start')}
                                  className="inline-flex items-center gap-1 rounded-md border border-primary/35 bg-primary/10 px-2 py-1 text-[10px] font-medium text-primary hover:bg-primary/20"
                                >
                                  <Play size={10} />
                                  {loop.status === 'paused' ? 'Reprendre' : 'Démarrer'}
                                </button>
                              )}
                              {col.key === 'achieved' && (
                                <span className="inline-flex items-center gap-1 text-[10px] text-success">
                                  <CheckCircle2 size={11} />
                                  Prête
                                </span>
                              )}
                            </div>
                          </div>
                        </div>
                      )
                    })
                  )}
                </div>
              </section>
            )
          })}
        </div>
      )}

      <LoopInspectorDrawer
        loop={drawerLoop}
        projects={meta?.projects ?? []}
        logData={logData}
        selectedIter={selectedIter}
        onSelectIter={setSelectedIter}
        availableSubscriptions={availableSubscriptions}
        availabilityByCLI={availabilityByCLI}
        chatPersons={chatPersons}
        actionBusy={actionBusy}
        nowMs={nowMs}
        canNavigate={visibleLoops.length > 1}
        onPrev={() => navigateDrawer(-1)}
        onNext={() => navigateDrawer(1)}
        onClose={() => setDrawerLoopId(null)}
        onLoopAction={(id, action) => void runLoopAction(id, action)}
        onWorkerAction={(loopId, payload) => void runWorkerAction(loopId, payload)}
        onReview={id => void handleReview(id)}
        onSendInstruction={handleSendInstruction}
        onOpenEdit={openEditModal}
        onOpenChat={(cli, cwd, person) => void handleOpenChat(cli, cwd, person)}
        onPlanSaved={updated => setLoops(prev => prev.map(l => (l.id === updated.id ? updated : l)))}
        onError={setError}
        proposalBoard={
          drawerLoop?.mode === 'proposals' ? (
            <ProposalBoard
              loop={drawerLoop}
              missionLabels={missionLabels}
              onLoopUpdated={handleLoopUpdated}
              onError={setError}
              onReconnect={(cli, person) => void handleReconnect(cli, person)}
            />
          ) : undefined
        }
      />

      <ProposalLoopDialog
        open={proposalDialog.open}
        onOpenChange={open => setProposalDialog(prev => ({ ...prev, open }))}
        meta={meta}
        loops={loops}
        defaultProject={projectFilter !== 'all' ? projectFilter : selectedProject}
        editing={proposalDialog.editing}
        onSaved={saved => {
          setLoops(prev => [saved, ...prev.filter(item => item.id !== saved.id)])
          handleSelectProject(saved.project_dir)
          setDrawerLoopId(saved.id)
        }}
        onReconnect={(cli, person) => void handleReconnect(cli, person)}
        onRefreshAccounts={refreshAccounts}
        onClassic={() => {
          setProposalDialog({ open: false, editing: null })
          openCreateModal()
        }}
      />

      <LoopFormDialog
        open={modalOpen}
        onOpenChange={setModalOpen}
        editingLoop={editingLoop}
        initialProject={modalInitialProject}
        meta={meta}
        loops={loops}
        availableSubscriptions={availableSubscriptions}
        availabilityByCLI={availabilityByCLI}
        onSaved={(saved, projDir) => {
          setLoops(prev => [saved, ...prev.filter(item => item.id !== saved.id)])
          handleSelectProject(projDir)
          setDrawerLoopId(saved.id)
        }}
      />
    </main>
  )
}
