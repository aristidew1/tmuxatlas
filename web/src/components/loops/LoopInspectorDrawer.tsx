import { useEffect, useState, type ReactNode } from 'react'
import {
  ArrowLeft,
  ArrowRight,
  CheckCircle2,
  Clock,
  Copy,
  GitBranch,
  Infinity as InfinityIcon,
  Pause,
  Pencil,
  Play,
  RotateCcw,
  Send,
  ShieldCheck,
  Square,
  Terminal as TerminalIcon,
  Trash2,
  TriangleAlert,
  X,
  XCircle,
} from 'lucide-react'
import { Button } from '../ui'
import { LoopPlan } from './LoopPlan'
import { SubscriptionPool } from './SubscriptionPool'
import {
  cliMeta,
  cliOrder,
  formatClockTime,
  formatCountdown,
  formatDuration,
  formatRelative,
  loopProjectName,
  statusMeta,
} from './loopHelpers'
import type {
  CLIAvailability,
  LoopCLI,
  LoopItem,
  LoopLogResponse,
  LoopWorker,
  ProjectEntry,
  WorkerActionType,
} from './loopsApi'

export type DrawerTab = 'Bilan' | 'Modifications' | 'Logs' | 'Historique' | 'Plan & Relais'

interface LoopInspectorDrawerProps {
  loop: LoopItem | null
  projects: ProjectEntry[]
  logData: LoopLogResponse | null
  selectedIter: number
  onSelectIter: (iter: number) => void
  availableSubscriptions: LoopWorker[]
  availabilityByCLI: Partial<Record<LoopCLI, CLIAvailability>>
  chatPersons: Record<LoopCLI, string>
  actionBusy: string | null
  nowMs: number
  canNavigate: boolean
  onPrev: () => void
  onNext: () => void
  onClose: () => void
  onLoopAction: (id: string, action: 'start' | 'pause' | 'stop' | 'delete') => void
  onWorkerAction: (
    loopId: string,
    payload: {
      worker_id?: string
      action: WorkerActionType
      cli?: LoopCLI
      person?: string
      label?: string
    },
  ) => void
  onReview: (id: string) => void
  onSendInstruction: (id: string, text: string) => Promise<void>
  onOpenEdit: (loop: LoopItem) => void
  /** The proposals board, shown instead of the tabs for a proposals loop. */
  proposalBoard?: ReactNode
  onOpenChat: (cli: LoopCLI, cwd?: string, person?: string) => void
  onPlanSaved: (updated: LoopItem) => void
  onError: (msg: string) => void
}

const TABS: DrawerTab[] = ['Bilan', 'Modifications', 'Logs', 'Historique', 'Plan & Relais']

function outcomeLabel(loop: LoopItem): string {
  if (loop.outcome === 'achieved') return 'Objectif validé par l’utilisateur'
  if (loop.outcome === 'blocked') return 'Bloquée — vérification ou décision nécessaire'
  if (loop.outcome === 'limit') {
    return `Limite de ${loop.limit_reason === 'time' ? 'temps' : 'passes'} atteinte — bilan à examiner`
  }
  if (loop.outcome === 'review') return 'Fin déclarée par l’agent — résultat à examiner'
  if (loop.outcome === 'waiting_work') return 'En attente de nouveau travail'
  return 'Progression de la boucle'
}

export function LoopInspectorDrawer({
  loop,
  projects,
  logData,
  selectedIter,
  onSelectIter,
  availableSubscriptions,
  availabilityByCLI,
  chatPersons,
  actionBusy,
  nowMs,
  canNavigate,
  onPrev,
  onNext,
  onClose,
  onLoopAction,
  onWorkerAction,
  onReview,
  onSendInstruction,
  onOpenEdit,
  onOpenChat,
  onPlanSaved,
  onError,
  proposalBoard,
}: LoopInspectorDrawerProps) {
  const [tab, setTab] = useState<DrawerTab>('Bilan')
  const [instruction, setInstruction] = useState('')
  const [sendingInstruction, setSendingInstruction] = useState(false)
  const [copiedBranch, setCopiedBranch] = useState(false)

  useEffect(() => {
    setInstruction('')
    setCopiedBranch(false)
  }, [loop?.id])

  useEffect(() => {
    if (!loop) return
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault()
        onClose()
        return
      }
      const tag = (e.target as HTMLElement | null)?.tagName
      if (tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT') return
      if (!canNavigate) return
      if (e.key === 'ArrowLeft') {
        e.preventDefault()
        onPrev()
      } else if (e.key === 'ArrowRight') {
        e.preventDefault()
        onNext()
      }
    }
    window.addEventListener('keydown', onKeyDown)
    return () => window.removeEventListener('keydown', onKeyDown)
  }, [loop, canNavigate, onClose, onPrev, onNext])

  if (!loop) return null

  const boardMode = loop.mode === 'proposals' && Boolean(proposalBoard)
  const isActive = loop.status === 'running' || loop.status === 'waiting_reset'
  const status = statusMeta[loop.status] || statusMeta.idle
  const projectName = loopProjectName(loop, projects)
  const workers: LoopWorker[] =
    loop.workers && loop.workers.length > 0
      ? loop.workers
      : [
          {
            id: loop.person ? `${loop.cli}:${loop.person}` : loop.cli,
            cli: loop.cli,
            person: loop.person,
            enabled: true,
            paused: false,
            status: loop.status === 'running' ? 'running' : 'ready',
            run_count: loop.current_iteration,
          },
        ]

  const currentIterRecord =
    loop.iterations.find(it => it.number === selectedIter) ?? loop.iterations[loop.iterations.length - 1] ?? null

  const handleCopyBranch = async () => {
    const value = loop.branch || loop.work_dir || loop.project_dir
    try {
      await navigator.clipboard?.writeText(value)
      setCopiedBranch(true)
      window.setTimeout(() => setCopiedBranch(false), 1800)
    } catch {
      // ignore clipboard errors
    }
  }

  const handleSubmitInstruction = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!instruction.trim()) return
    setSendingInstruction(true)
    try {
      await onSendInstruction(loop.id, instruction.trim())
      setInstruction('')
    } finally {
      setSendingInstruction(false)
    }
  }

  return (
    <div
      className="fixed inset-0 z-50 flex justify-end bg-black/60 backdrop-blur-[2px]"
      onMouseDown={e => {
        if (e.target === e.currentTarget) onClose()
      }}
    >
      <aside
        role="dialog"
        aria-modal="true"
        aria-label={`Inspecteur : ${loop.name}`}
        className={`flex h-full w-full flex-col border-l border-border bg-card shadow-2xl ${boardMode ? 'max-w-[1280px]' : 'max-w-[740px]'}`}
      >
        {/* Header */}
        <header className="flex shrink-0 items-start justify-between gap-3 border-b border-border px-4 py-3.5 sm:px-5">
          <div className="min-w-0 space-y-1.5">
            <div className="flex flex-wrap items-center gap-2">
              <span className="text-xs font-semibold text-primary">{projectName}</span>
              <span className={`rounded-full border px-2 py-0.5 text-2xs font-medium ${status.className}`}>
                {status.label}
              </span>
              {loop.max_iterations === 0 ? (
                <span className="inline-flex items-center gap-1 rounded-full border border-primary/30 bg-primary/10 px-2 py-0.5 text-2xs font-medium text-primary">
                  <InfinityIcon size={11} />
                  Continu · Passe #{loop.current_iteration}
                </span>
              ) : (
                <span className="rounded-full border border-border bg-secondary/60 px-2 py-0.5 font-mono text-2xs tabular-nums text-muted-foreground">
                  Passe {loop.current_iteration}/{loop.max_iterations}
                </span>
              )}
            </div>

            <h2 className="truncate text-base font-semibold text-foreground">{loop.name}</h2>

            <div className="flex flex-wrap items-center gap-2 text-2xs text-muted-foreground">
              <button
                type="button"
                onClick={() => void handleCopyBranch()}
                title="Copier le nom de la branche"
                className="inline-flex items-center gap-1.5 rounded-full border border-border bg-background/60 px-2.5 py-0.5 font-mono text-2xs text-foreground transition-colors hover:border-primary/50"
              >
                <GitBranch size={11} className="text-primary" />
                <span>{loop.branch || loop.work_dir || loop.project_dir}</span>
                {loop.use_worktree && <span className="text-muted-foreground">· worktree</span>}
                <Copy size={10} className="opacity-65" />
                {copiedBranch && <span className="text-success">Copié</span>}
              </button>
              {loop.updated_at && <span>Mis à jour {formatRelative(loop.updated_at)}</span>}
              {loop.pause_requested && isActive && (
                <span className="text-warning">Pause demandée après cette passe…</span>
              )}
            </div>
          </div>

          <div className="flex shrink-0 items-center gap-1">
            <button
              type="button"
              onClick={onPrev}
              disabled={!canNavigate}
              aria-label="Boucle précédente"
              title="Boucle précédente (←)"
              className="rounded-lg border border-border bg-background/60 p-1.5 text-muted-foreground hover:text-foreground disabled:opacity-40"
            >
              <ArrowLeft size={14} />
            </button>
            <button
              type="button"
              onClick={onNext}
              disabled={!canNavigate}
              aria-label="Boucle suivante"
              title="Boucle suivante (→)"
              className="rounded-lg border border-border bg-background/60 p-1.5 text-muted-foreground hover:text-foreground disabled:opacity-40"
            >
              <ArrowRight size={14} />
            </button>
            <button
              type="button"
              onClick={onClose}
              aria-label="Fermer l’inspecteur"
              className="rounded-lg p-1.5 text-muted-foreground hover:bg-secondary hover:text-foreground"
            >
              <X size={16} />
            </button>
          </div>
        </header>

        {/* Action bar + Tabs */}
        <div className="flex shrink-0 flex-wrap items-center justify-between gap-2 border-b border-border bg-background/40 px-4 py-2.5 sm:px-5">
          <div className="flex flex-wrap items-center gap-1.5">
            {!boardMode && !isActive && loop.iterations.length > 0 && loop.outcome !== 'achieved' && (
              <Button
                size="sm"
                variant="primary"
                loading={actionBusy === `review-${loop.id}`}
                onClick={() => onReview(loop.id)}
                leadingIcon={<CheckCircle2 size={13} />}
              >
                Valider le résultat
              </Button>
            )}
            {isActive ? (
              <>
                {loop.status === 'waiting_reset' && (
                  <Button
                    variant="primary"
                    size="sm"
                    loading={actionBusy === 'wake'}
                    onClick={() => onWorkerAction(loop.id, { action: 'wake' })}
                    leadingIcon={<RotateCcw size={13} />}
                  >
                    Vérifier maintenant
                  </Button>
                )}
                <Button
                  variant="secondary"
                  size="sm"
                  disabled={loop.pause_requested || actionBusy === `pause-${loop.id}`}
                  onClick={() => onLoopAction(loop.id, 'pause')}
                  leadingIcon={<Pause size={13} />}
                >
                  Pause
                </Button>
                <Button
                  variant="destructive"
                  size="sm"
                  loading={actionBusy === `stop-${loop.id}`}
                  onClick={() => onLoopAction(loop.id, 'stop')}
                  leadingIcon={<Square size={12} />}
                >
                  Arrêter
                </Button>
              </>
            ) : (
              <>
                <Button
                  variant="secondary"
                  size="sm"
                  loading={actionBusy === `start-${loop.id}`}
                  onClick={() => onLoopAction(loop.id, 'start')}
                  leadingIcon={<Play size={13} />}
                >
                  {loop.status === 'paused' ? 'Reprendre' : 'Démarrer'}
                </Button>
                <Button
                  variant="secondary"
                  size="sm"
                  onClick={() => onOpenEdit(loop)}
                  leadingIcon={<Pencil size={13} />}
                >
                  Modifier
                </Button>
                <Button
                  variant="ghost"
                  size="sm"
                  loading={actionBusy === `delete-${loop.id}`}
                  onClick={() => onLoopAction(loop.id, 'delete')}
                  leadingIcon={<Trash2 size={13} />}
                >
                  Supprimer
                </Button>
              </>
            )}
          </div>

          <div
            hidden={boardMode}
            className="inline-flex flex-wrap gap-0.5 rounded-lg border border-border bg-input/80 p-0.5 text-2xs"
            role="tablist"
            aria-label="Détails de la boucle"
          >
            {TABS.map(t => (
              <button
                key={t}
                type="button"
                role="tab"
                aria-selected={tab === t}
                onClick={() => setTab(t)}
                className={`rounded-md px-2.5 py-1 font-medium transition-colors ${
                  tab === t ? 'bg-primary/18 text-primary shadow-sm' : 'text-muted-foreground hover:text-foreground'
                }`}
              >
                {t}
              </button>
            ))}
          </div>
        </div>

        {boardMode && <div className="min-h-0 flex-1 overflow-y-auto p-4 text-xs sm:p-5">{proposalBoard}</div>}

        {/* Body */}
        <div hidden={boardMode} className="flex-1 space-y-4 overflow-y-auto p-4 text-xs sm:p-5">
          {/* Contextual banners */}
          {loop.status === 'waiting_reset' && (
            <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-warning/45 bg-warning/10 px-3.5 py-2.5">
              <div className="flex items-start gap-2.5">
                <Clock size={15} className="mt-0.5 shrink-0 text-warning" />
                <div>
                  <div className="font-medium text-foreground">
                    Comptes temporairement indisponibles · prochaine tentative{' '}
                    {loop.next_reset_at
                      ? `à ${formatClockTime(loop.next_reset_at)} (dans ${formatCountdown(loop.next_reset_at, nowMs)})`
                      : 'après le délai de réessai'}
                  </div>
                  <div className="mt-0.5 text-2xs text-muted-foreground">
                    Activez ou réactivez un autre abonnement dans « Plan & Relais » pour reprendre immédiatement.
                  </div>
                </div>
              </div>
              <Button
                variant="secondary"
                size="sm"
                loading={actionBusy === 'wake'}
                onClick={() => onWorkerAction(loop.id, { action: 'wake' })}
                leadingIcon={<RotateCcw size={13} />}
              >
                Réessayer
              </Button>
            </div>
          )}

          {loop.status === 'paused' && loop.auto_paused && (
            <div className="flex items-center gap-2 rounded-xl border border-warning/40 bg-warning/10 px-3 py-2 text-foreground">
              <Pause size={14} className="shrink-0 text-warning" />
              <span>
                Boucle mise en pause car tous ses abonnements sont sur pause. Réactivez un abonnement dans « Plan & Relais » pour reprendre automatiquement.
              </span>
            </div>
          )}

          {loop.last_error && (
            <div className="flex items-start gap-2 rounded-xl border border-destructive/40 bg-destructive/10 px-3 py-2 text-destructive">
              <TriangleAlert size={14} className="mt-0.5 shrink-0" />
              <span>{loop.last_error}</span>
            </div>
          )}

          {/* Pass scrubber */}
          {(tab === 'Bilan' || tab === 'Modifications' || tab === 'Logs') && (
            <div className="flex flex-wrap items-center gap-1.5">
              <span className="text-2xs font-semibold uppercase tracking-wider text-muted-foreground">Passes :</span>
              {loop.iterations.length === 0 ? (
                <span className="text-2xs text-muted-foreground">Aucune passe exécutée pour le moment.</span>
              ) : (
                loop.iterations.map(iter => {
                  const who = iter.cli ? `${iter.cli}${iter.person ? `·${iter.person}` : ''}` : ''
                  const isSel = selectedIter === iter.number
                  return (
                    <button
                      key={iter.number}
                      type="button"
                      onClick={() => onSelectIter(iter.number)}
                      className={`rounded-lg border px-2 py-1 text-2xs tabular-nums transition-colors ${
                        isSel
                          ? 'border-primary/60 bg-primary/15 font-semibold text-primary'
                          : iter.rate_limited
                            ? 'border-warning/40 bg-warning/10 text-warning'
                            : 'border-border bg-background text-muted-foreground hover:text-foreground'
                      }`}
                    >
                      #{iter.number}
                      {who ? ` (${who})` : ''} ·{' '}
                      {iter.status === 'running'
                        ? 'en cours'
                        : iter.status === 'rate_limited'
                          ? 'indisponible'
                          : iter.status === 'completed'
                            ? `${formatDuration(iter.duration_ms)}${iter.changed_files ? ` · ${iter.changed_files}f` : ''}`
                            : iter.status}
                    </button>
                  )
                })
              )}
            </div>
          )}

          {/* Tab: Bilan */}
          {tab === 'Bilan' && (
            <div className="space-y-4">
              <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-border bg-background/50 px-3.5 py-2.5">
                <div>
                  <div className="font-semibold text-foreground">{outcomeLabel(loop)}</div>
                  <div className="text-2xs text-muted-foreground">
                    {loop.phase === 'verifying'
                      ? 'En vérification : exécution du contrôle configuré'
                      : loop.phase === 'waiting_account'
                        ? 'En attente d’un compte partagé disponible'
                        : loop.status === 'running'
                          ? 'Maintenant : passe en cours'
                          : loop.last_summary || 'Prête pour inspection ou reprise.'}
                  </div>
                </div>
              </div>

              {currentIterRecord && (
                <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
                  {/* Agent declaration */}
                  <div className="atlas-inset space-y-2 rounded-xl p-3.5">
                    <div className="flex items-center justify-between gap-2">
                      <span className="text-2xs font-semibold uppercase tracking-wider text-muted-foreground">
                        Bilan déclaré par l’agent
                      </span>
                      {currentIterRecord.cli && (
                        <span className={`rounded border px-1.5 py-0.5 text-2xs font-semibold ${cliMeta[currentIterRecord.cli].badge}`}>
                          {currentIterRecord.cli}
                          {currentIterRecord.person ? ` · ${currentIterRecord.person}` : ''}
                        </span>
                      )}
                    </div>
                    {currentIterRecord.result ? (
                      <div className="space-y-1.5 leading-relaxed">
                        {currentIterRecord.result.problem && (
                          <p>
                            <strong className="text-muted-foreground">Problème : </strong>
                            {currentIterRecord.result.problem}
                          </p>
                        )}
                        <p>
                          <strong className="text-muted-foreground">Accompli : </strong>
                          {currentIterRecord.result.change}
                        </p>
                        <p>
                          <strong className="text-muted-foreground">Vérifs déclarées : </strong>
                          {currentIterRecord.result.checks || 'Non renseignées'}
                        </p>
                        <p>
                          <strong className="text-muted-foreground">Limites : </strong>
                          {currentIterRecord.result.limitations || 'Non renseignées'}
                        </p>
                        <p>
                          <strong className="text-muted-foreground">Suite : </strong>
                          {currentIterRecord.result.next || 'Non renseignée'}
                        </p>
                        {currentIterRecord.result.decision && (
                          <p className="rounded-lg border border-warning/35 bg-warning/10 px-2.5 py-1.5 text-warning">
                            <strong>Décision demandée : </strong>
                            {currentIterRecord.result.decision}
                          </p>
                        )}
                      </div>
                    ) : (
                      <p className="text-muted-foreground">
                        Bilan structuré indisponible. Consultez les logs pour examiner cette passe.
                      </p>
                    )}
                  </div>

                  {/* Independent Atlas verification */}
                  <div className="atlas-inset space-y-2 rounded-xl p-3.5">
                    <div className="flex items-center justify-between gap-2">
                      <span className="text-2xs font-semibold uppercase tracking-wider text-muted-foreground">
                        Contrôle exécuté par Atlas
                      </span>
                      {currentIterRecord.verification && (
                        <span
                          className={`inline-flex items-center gap-1 rounded-full border px-2 py-0.5 text-2xs font-semibold ${
                            currentIterRecord.verification.passed
                              ? 'border-success/35 bg-success/15 text-success'
                              : 'border-destructive/35 bg-destructive/15 text-destructive'
                          }`}
                        >
                          {currentIterRecord.verification.passed ? <ShieldCheck size={12} /> : <XCircle size={12} />}
                          {currentIterRecord.verification.passed ? 'Réussi' : 'Échoué'}
                        </span>
                      )}
                    </div>
                    {currentIterRecord.verification ? (
                      <>
                        <p className="rounded-md bg-background/70 px-2 py-1 font-mono text-2xs text-primary">
                          $ {currentIterRecord.verification.command}
                        </p>
                        <pre className="max-h-40 overflow-auto whitespace-pre-wrap rounded-md bg-background/70 p-2 font-mono text-2xs text-foreground">
                          {currentIterRecord.verification.output}
                        </pre>
                      </>
                    ) : (
                      <p className="text-muted-foreground">
                        Aucune commande de vérification exécutée sur cette passe.
                      </p>
                    )}
                  </div>
                </div>
              )}

              {/* Objective & Contextual Chat */}
              <div className="atlas-inset space-y-2.5 rounded-xl p-3.5">
                <div className="text-2xs font-semibold uppercase tracking-wider text-muted-foreground">
                  Contrat de mission
                </div>
                <p className="whitespace-pre-wrap text-foreground">{loop.prompt}</p>
                {loop.scope && (
                  <p className="font-mono text-2xs text-muted-foreground">Périmètre : {loop.scope}</p>
                )}
                {loop.criteria && (
                  <p className="text-2xs text-muted-foreground">Critères : {loop.criteria}</p>
                )}
                <div className="flex flex-wrap items-center gap-2 border-t border-border/70 pt-2.5">
                  <span className="text-2xs text-muted-foreground">Discuter de cette boucle :</span>
                  {cliOrder.map(cli => (
                    <Button
                      key={cli}
                      variant="secondary"
                      size="sm"
                      loading={actionBusy === `chat-${cli}`}
                      onClick={() =>
                        onOpenChat(
                          cli,
                          loop.work_dir || loop.project_dir,
                          cli === loop.cli && loop.person ? loop.person : chatPersons[cli],
                        )
                      }
                      leadingIcon={<TerminalIcon size={12} />}
                    >
                      {cliMeta[cli].title}
                    </Button>
                  ))}
                </div>
              </div>

              <details className="atlas-inset rounded-xl p-3">
                <summary className="cursor-pointer font-medium text-foreground">Mémoire de la boucle</summary>
                <pre className="mt-2 max-h-48 overflow-auto whitespace-pre-wrap text-xs text-muted-foreground">
                  {loop.memory || 'Aucune mémoire enregistrée.'}
                </pre>
              </details>
            </div>
          )}

          {/* Tab: Modifications */}
          {tab === 'Modifications' && (
            <div className="space-y-3">
              {!logData?.git_status && !logData?.git_diff ? (
                <div className="atlas-inset rounded-xl p-4 text-muted-foreground">
                  Aucun diff Git enregistré pour cette passe (passe de diagnostic ou historique antérieur).
                </div>
              ) : (
                <>
                  {logData.git_status && (
                    <div className="atlas-inset rounded-xl p-3">
                      <div className="mb-1 text-2xs font-semibold uppercase tracking-wider text-muted-foreground">
                        Git status
                      </div>
                      <pre className="max-h-36 overflow-auto whitespace-pre-wrap font-mono text-2xs text-foreground">
                        {logData.git_status}
                      </pre>
                    </div>
                  )}
                  {logData.git_diff && (
                    <div className="atlas-inset rounded-xl p-3">
                      <div className="mb-1.5 flex items-center justify-between text-2xs font-semibold uppercase tracking-wider text-muted-foreground">
                        <span>Git diff</span>
                        {logData.truncated && <span className="text-warning">Tronqué à 128 Ko</span>}
                      </div>
                      <div className="max-h-72 overflow-auto font-mono text-2xs leading-5">
                        {logData.git_diff.split('\n').map((line, idx) => (
                          <div
                            key={idx}
                            className={
                              line.startsWith('+') && !line.startsWith('+++')
                                ? 'atlas-diff-add px-1.5 whitespace-pre-wrap'
                                : line.startsWith('-') && !line.startsWith('---')
                                  ? 'atlas-diff-del px-1.5 whitespace-pre-wrap'
                                  : line.startsWith('@@')
                                    ? 'atlas-diff-hunk px-1.5 whitespace-pre-wrap'
                                    : 'px-1.5 text-foreground whitespace-pre-wrap'
                            }
                          >
                            {line || '\u00A0'}
                          </div>
                        ))}
                      </div>
                    </div>
                  )}
                </>
              )}
              <p className="text-2xs text-muted-foreground">
                Examinez ces changements et les vérifications avant de valider le résultat. Branche :{' '}
                <span className="font-mono text-foreground">{loop.branch || 'dossier courant'}</span> ·{' '}
                <span className="font-mono">{loop.work_dir}</span>.
              </p>
            </div>
          )}

          {/* Tab: Logs */}
          {tab === 'Logs' && (
            <pre className="max-h-[420px] min-h-[180px] overflow-auto whitespace-pre-wrap rounded-xl border border-border bg-[#0c0f14] p-3.5 font-mono text-xs leading-relaxed text-[#e2e8f0]">
              {logData?.content ||
                (loop.status === 'running'
                  ? loop.live_output || 'Démarrage de l’itération en cours…'
                  : 'Lancez la boucle pour afficher les journaux d’exécution.')}
            </pre>
          )}

          {/* Tab: Historique */}
          {tab === 'Historique' && (
            <ol className="space-y-2">
              {loop.iterations.length === 0 ? (
                <li className="atlas-inset rounded-xl p-4 text-muted-foreground">Aucune passe exécutée.</li>
              ) : (
                loop.iterations.map(iter => (
                  <li key={iter.number} className="atlas-inset space-y-1 rounded-xl p-3">
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <div className="flex items-center gap-2">
                        <strong className="text-foreground">Passe #{iter.number}</strong>
                        <span className="text-2xs text-muted-foreground">· {iter.step_id || 'Diagnostic'}</span>
                        {iter.cli && (
                          <span className={`rounded border px-1.5 py-0.5 text-2xs font-semibold ${cliMeta[iter.cli].badge}`}>
                            {iter.cli}
                            {iter.person ? ` · ${iter.person}` : ''}
                          </span>
                        )}
                      </div>
                      <span className="font-mono text-2xs text-muted-foreground">
                        {formatDuration(iter.duration_ms)}
                      </span>
                    </div>
                    <p className="text-foreground">{iter.result?.change || iter.error || iter.status}</p>
                    <div className="flex flex-wrap items-center gap-3 text-2xs text-muted-foreground">
                      <span>Décision : {iter.decision || 'Historique antérieur'}</span>
                      {iter.verification && (
                        <span className={iter.verification.passed ? 'text-success' : 'text-destructive'}>
                          Contrôle Atlas : {iter.verification.passed ? 'réussi' : 'échoué'}
                        </span>
                      )}
                    </div>
                  </li>
                ))
              )}
            </ol>
          )}

          {/* Tab: Plan & Relais */}
          {tab === 'Plan & Relais' && (
            <div className="space-y-4">
              <SubscriptionPool
                mode="live"
                availableSubscriptions={availableSubscriptions}
                availabilityByCLI={availabilityByCLI}
                workers={workers}
                activeWorkerId={loop.active_worker_id}
                busyAction={actionBusy}
                nowMs={nowMs}
                onWorkerAction={payload => onWorkerAction(loop.id, payload)}
              />
              <LoopPlan loop={loop} onSaved={onPlanSaved} onError={onError} />
            </div>
          )}
        </div>

        {/* Sticky Footer: Next pass instruction (the board has its own) */}
        <footer hidden={boardMode} className="shrink-0 space-y-2 border-t border-border bg-card/95 px-4 py-3 sm:px-5">
          {loop.pending_instruction && (
            <div className="rounded-lg border border-primary/30 bg-primary/10 px-3 py-1.5 text-2xs text-primary">
              <strong>Consigne en attente : </strong>
              {loop.pending_instruction}
            </div>
          )}

          <div className="flex flex-wrap gap-1.5">
            {[
              'Concentre-toi sur les tests',
              'Diagnostic seul sans éditer',
              'Prépare la validation finale',
            ].map(chip => (
              <button
                key={chip}
                type="button"
                onClick={() => setInstruction(chip)}
                className="rounded-full border border-border bg-background/60 px-2.5 py-0.5 text-2xs text-muted-foreground transition-colors hover:border-primary/40 hover:text-foreground"
              >
                {chip}
              </button>
            ))}
          </div>

          <form onSubmit={e => void handleSubmitInstruction(e)} className="flex gap-2">
            <input
              type="text"
              aria-label="Consigne pour la prochaine passe"
              maxLength={8000}
              value={instruction}
              onChange={e => setInstruction(e.target.value)}
              placeholder="Consigne pour la prochaine passe…"
              className="min-w-0 flex-1 rounded-lg border border-border bg-input px-3 py-2 text-xs text-foreground placeholder:text-muted-foreground outline-none focus:border-primary"
            />
            <Button
              type="submit"
              variant="primary"
              size="sm"
              loading={sendingInstruction}
              disabled={!instruction.trim() || sendingInstruction}
              leadingIcon={<Send size={12} />}
            >
              Transmettre pour la prochaine passe
            </Button>
          </form>
        </footer>
      </aside>
    </div>
  )
}
