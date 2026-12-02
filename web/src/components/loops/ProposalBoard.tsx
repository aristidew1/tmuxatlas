import { useEffect, useMemo, useState, type ReactNode } from 'react'
import {
  ArrowDownWideNarrow,
  ArrowRight,
  Check,
  CheckCircle2,
  CircleDot,
  Clock,
  Eye,
  FileCode2,
  GitBranch,
  GitMerge,
  Hourglass,
  MessageSquareWarning,
  Pause,
  Play,
  RotateCcw,
  Search,
  ShieldCheck,
  Sparkles,
  TriangleAlert,
  Wrench,
  X,
} from 'lucide-react'
import { Button, Sheet, StatusPill } from '../ui'
import { cliMeta } from './loopHelpers'
import {
  deliverLoop,
  fetchProposalDiff,
  proposalAction,
  queueInstruction,
  updateProposalSettings,
  type Importance,
  type LoopItem,
  type Proposal,
  type ProposalActionType,
  type ProposalStage,
  type RunningAction,
} from './loopsApi'
import {
  autoApproves,
  boardStage,
  isWorking,
  runningOn,
  doneMeta,
  importanceMeta,
  kindMeta,
  sortForColumn,
  verificationFor,
  waitingCount,
  workerFor,
  workerLabel,
} from './proposalHelpers'

interface ProposalBoardProps {
  loop: LoopItem
  missionLabels: Record<string, string>
  onLoopUpdated: (loop: LoopItem) => void
  onError: (message: string) => void
  /** Opens the account launcher's login for a logged-out account. */
  onReconnect?: (cli: LoopItem['cli'], person: string) => void
}

const columns: { stage: ProposalStage; title: string; icon: typeof Search }[] = [
  { stage: 'found', title: 'Pistes repérées', icon: Search },
  { stage: 'fixing', title: 'Correctif en cours', icon: Wrench },
  { stage: 'review', title: 'Revue croisée', icon: ShieldCheck },
  { stage: 'decide', title: 'À toi de décider', icon: Eye },
  { stage: 'done', title: 'Terminé', icon: CircleDot },
]

const DONE_VISIBLE = 12

export function ImportanceMeter({
  value,
  onChange,
  disabled,
}: {
  value: Importance
  onChange?: (value: Importance) => void
  disabled?: boolean
}) {
  const meta = importanceMeta[value]
  return (
    <span className="inline-flex items-center gap-1.5" title={`Importance ${value} sur 5 · ${meta.label}`}>
      <span className="inline-flex items-end gap-0.5" role={onChange ? 'radiogroup' : undefined} aria-label={onChange ? 'Importance' : undefined}>
        {([1, 2, 3, 4, 5] as Importance[]).map(n => {
          const bar = (
            <span className={`block w-1.5 rounded-sm ${n <= value ? meta.bar : 'bg-secondary'}`} style={{ height: `${4 + n * 2}px` }} />
          )
          return onChange ? (
            <button
              key={n}
              type="button"
              role="radio"
              aria-checked={n === value}
              aria-label={`Importance ${n} sur 5`}
              disabled={disabled}
              onClick={e => {
                e.stopPropagation()
                if (n !== value) onChange(n)
              }}
              className="ui-focus-ring flex h-4 items-end rounded-sm px-px hover:opacity-80 disabled:cursor-wait"
            >
              {bar}
            </button>
          ) : (
            <span key={n} className="flex h-4 items-end px-px">
              {bar}
            </span>
          )
        })}
      </span>
      <span className={`text-2xs font-semibold tabular-nums ${meta.text}`}>{value}/5</span>
    </span>
  )
}

function AgentChip({ loop, id, active, suffix }: { loop: LoopItem; id?: string; active?: boolean; suffix?: string }) {
  if (!id) return null
  const w = workerFor(loop, id)
  const cli = (w?.cli ?? id.split(':')[0]) as keyof typeof cliMeta
  const meta = cliMeta[cli]
  return (
    <span
      className={`inline-flex shrink-0 items-center gap-1 rounded border px-1.5 py-0.5 text-2xs font-semibold ${meta?.badge ?? 'border-border'} ${
        active ? 'ring-1 ring-current' : ''
      }`}
    >
      {active && <span className="size-1.5 animate-pulse rounded-full bg-current" aria-hidden="true" />}
      {workerLabel(loop, id)}
      {suffix && <span className="font-normal opacity-80">{suffix}</span>}
    </span>
  )
}

function KindBadge({ p }: { p: Proposal }) {
  const meta = kindMeta[p.kind] ?? kindMeta.bug
  return <span className={`inline-flex shrink-0 items-center rounded-full border px-2 py-0.5 text-2xs font-medium ${meta.className}`}>{meta.label}</span>
}

function RelayStrip({ loop, onReconnect }: { loop: LoopItem; onReconnect?: ProposalBoardProps['onReconnect'] }) {
  const workers = (loop.workers ?? []).filter(w => w.enabled)
  return (
    <div className="flex min-w-0 flex-wrap items-center gap-1.5">
      <span className="mr-1 text-2xs font-medium uppercase tracking-wide text-muted-foreground">Relais</span>
      {workers.map((w, i) => {
        const active = isWorking(loop, w.id)
        const off = w.paused || w.status === 'rate_limited' || w.status === 'error' || w.status === 'disconnected'
        const suffix =
          w.status === 'rate_limited' ? '· quota' : w.paused ? '· pause' : w.status === 'disconnected' ? '· déconnecté' : w.status === 'error' ? '· erreur' : undefined
        return (
          <span key={w.id} className="flex items-center gap-1.5">
            <span className={off && !active ? 'opacity-60' : ''} title={w.status === 'rate_limited' ? 'Quota épuisé, revient plus tard' : w.paused ? 'En pause' : w.last_error || undefined}>
              <AgentChip loop={loop} id={w.id} active={active} suffix={suffix} />
            </span>
            {w.model && <span className="max-w-[10rem] truncate text-2xs text-muted-foreground" title={`Modèle : ${w.model}`}>{w.model}</span>}
            {w.status === 'disconnected' && w.person && onReconnect && (
              <button type="button" className="ui-focus-ring rounded text-2xs text-primary hover:underline" onClick={() => onReconnect(w.cli, w.person!)}>
                Reconnecter
              </button>
            )}
            {i < workers.length - 1 && <ArrowRight size={11} className="text-muted-foreground/60" aria-hidden="true" />}
          </span>
        )
      })}
      <RotateCcw size={11} className="ml-0.5 text-muted-foreground/60" aria-label={loop.rotation_mode === 'quota' ? 'Un agent garde la main jusqu’à sa limite' : 'Un agent différent à chaque passe'} />
    </div>
  )
}

function phaseBanner(loop: LoopItem, missionLabels: Record<string, string>): { tone: 'info' | 'warning' | 'error'; icon: ReactNode; text: string } | null {
  const max = loop.proposal?.max_waiting ?? 3
  const waiting = waitingCount(loop)
  const active = loop.status === 'running' || loop.status === 'waiting_reset'
  if (loop.status === 'error') return { tone: 'error', icon: <TriangleAlert size={14} />, text: loop.last_error || 'La boucle s’est arrêtée sur une erreur.' }
  if (!active) {
    if (loop.status === 'completed' && loop.outcome === 'waiting_work') {
      return { tone: 'info', icon: <CheckCircle2 size={14} />, text: 'Plus aucune piste sérieuse sur ces missions. La boucle repart d’elle-même si tu valides une piste ou demandes une retouche, ou avec « Démarrer ».' }
    }
    if (loop.status === 'paused') return { tone: 'warning', icon: <Pause size={14} />, text: 'Boucle en pause. Tes décisions restent possibles ; « Reprendre » relance le relais.' }
    if (loop.status === 'stopped' || loop.status === 'idle') return { tone: 'info', icon: <Clock size={14} />, text: 'Boucle à l’arrêt. Tes décisions restent possibles ; « Démarrer » relance le relais.' }
    return null
  }
  if (loop.pause_requested) return { tone: 'warning', icon: <Pause size={14} />, text: 'Pause demandée : l’agent termine son action puis le relais s’arrête.' }
  if (loop.status === 'waiting_reset') return { tone: 'warning', icon: <Hourglass size={14} />, text: 'Tous les agents du relais ont épuisé leur quota. Le relais reprend dès qu’un compte revient.' }
  if (loop.phase === 'waiting_decision') {
    if (waiting >= max) {
      return { tone: 'warning', icon: <Clock size={14} />, text: `${waiting} proposition${waiting > 1 ? 's' : ''} attend${waiting > 1 ? 'ent' : ''} ta décision (limite ${max}). Le relais reprend dès que tu en traites une.` }
    }
    return { tone: 'warning', icon: <Clock size={14} />, text: 'Le relais attend tes décisions sur les pistes et propositions en cours avant de chercher plus loin.' }
  }
  if (loop.phase === 'waiting_account') return { tone: 'info', icon: <Hourglass size={14} />, text: 'Les agents disponibles travaillent sur une autre boucle. Le relais reprend dès qu’un compte se libère.' }
  if (loop.phase === 'waiting_login') {
    return { tone: 'warning', icon: <TriangleAlert size={14} />, text: 'Aucun compte du relais n’est connecté. Reconnecte un compte (bouton Reconnecter ci-dessus) : le relais repart tout seul.' }
  }
  const running = loop.running ?? []
  if (running.length === 0) return null
  const describe = (r: RunningAction) => {
    const who = workerLabel(loop, r.worker_id)
    const p = loop.proposals?.find(x => x.id === r.proposal_id)
    if (r.action === 'discover') {
      const it = loop.iterations.find(i => i.number === r.iteration)
      const mission = it?.step_id ? missionLabels[it.step_id] || it.step_id : ''
      return `${who} cherche des pistes${mission ? ` (${mission})` : ''}`
    }
    if (r.action === 'integrate') {
      return r.phase === 'verifying'
        ? `Atlas teste la résolution du conflit avec ${loop.delivery?.target ?? 'la branche du projet'}`
        : `${who} résout le conflit avec ${loop.delivery?.target ?? 'la branche du projet'}`
    }
    if (r.phase === 'verifying') return `Atlas teste le correctif #${p?.number ?? '?'}`
    if (r.action === 'fix') return `${who} écrit le correctif #${p?.number ?? '?'}${running.length === 1 && p ? ` : ${p.title}` : ''}`
    return `${who} relit le correctif #${p?.number ?? '?'}`
  }
  const icon = running.some(r => r.action === 'fix') ? <Wrench size={14} className="animate-pulse" /> : running.some(r => r.action === 'review') ? <ShieldCheck size={14} className="animate-pulse" /> : <Search size={14} className="animate-pulse" />
  const head = running.length > 1 ? `${running.length} agents au travail : ` : ''
  return { tone: 'info', icon, text: head + running.map(describe).join(' · ') + '.' }
}

export function ProposalBoard({ loop, missionLabels, onLoopUpdated, onError, onReconnect }: ProposalBoardProps) {
  const [openId, setOpenId] = useState<string | null>(null)
  const [busy, setBusy] = useState<string | null>(null)
  const [showAllDone, setShowAllDone] = useState(false)
  const proposals = loop.proposals ?? []
  const cfg = loop.proposal
  const threshold = cfg?.auto_accept_leads ?? 0
  const opened = proposals.find(p => p.id === openId) ?? null

  const byStage = useMemo(() => {
    const map: Record<ProposalStage, Proposal[]> = { found: [], fixing: [], review: [], decide: [], done: [] }
    for (const p of proposals) map[boardStage(p)].push(p)
    for (const stage of Object.keys(map) as ProposalStage[]) map[stage] = sortForColumn(map[stage], stage)
    return map
  }, [proposals])

  const run = async (key: string, fn: () => Promise<LoopItem>): Promise<boolean> => {
    setBusy(key)
    try {
      onLoopUpdated(await fn())
      return true
    } catch (err) {
      onError(err instanceof Error ? err.message : 'Action impossible.')
      return false
    } finally {
      setBusy(null)
    }
  }
  const act = (p: Proposal, action: ProposalActionType, extra: { note?: string; importance?: number } = {}) =>
    run(`${action}-${p.id}`, () => proposalAction({ loop_id: loop.id, proposal_id: p.id, action, ...extra }))
  // A decision taken from the detail closes it: the card moves on the board.
  const decideFromDetail = async (p: Proposal, action: ProposalActionType, extra: { note?: string; importance?: number } = {}) => {
    const ok = await act(p, action, extra)
    if (ok && ['accept', 'reject', 'ignore', 'retouch', 'approve'].includes(action)) setOpenId(null)
    return ok
  }
  const setThreshold = (value: number) => run('settings', () => updateProposalSettings({ id: loop.id, auto_accept_leads: value }))
  const setMaxWaiting = (value: number) => run('settings', () => updateProposalSettings({ id: loop.id, max_waiting: value }))
  const setMaxParallel = (value: number) => run('settings', () => updateProposalSettings({ id: loop.id, max_parallel: value }))
  const enabledAgents = (loop.workers ?? []).filter(w => w.enabled).length

  const banner = phaseBanner(loop, missionLabels)
  const mode = threshold === 0 ? 'manual' : threshold === 1 ? 'all' : 'threshold'

  return (
    <section className="flex min-w-0 flex-col gap-3" aria-label="Tableau des propositions">
      <div className="grid gap-3 rounded-xl border border-border bg-card px-4 py-3 xl:grid-cols-[1fr_auto] xl:items-center">
        <RelayStrip loop={loop} onReconnect={onReconnect} />
        <div className="flex flex-wrap items-center gap-x-3 gap-y-2 text-xs">
          <span className="text-2xs font-medium uppercase tracking-wide text-muted-foreground">Pistes</span>
          <div className="flex rounded-lg border border-border p-0.5" role="radiogroup" aria-label="Acceptation des pistes">
            {(
              [
                ['manual', 'Je valide', 0],
                ['threshold', 'Auto dès', threshold > 1 ? threshold : 4],
                ['all', 'Tout auto', 1],
              ] as const
            ).map(([m, label, value]) => (
              <button
                key={m}
                type="button"
                role="radio"
                aria-checked={mode === m}
                disabled={busy === 'settings'}
                onClick={() => mode !== m && void setThreshold(value)}
                className={`ui-focus-ring rounded-md px-2 py-1 ${mode === m ? 'bg-primary/15 font-medium text-primary' : 'text-muted-foreground hover:text-foreground'}`}
              >
                {label}
              </button>
            ))}
          </div>
          {mode === 'threshold' && (
            <label className="flex items-center gap-1.5">
              <select
                aria-label="Seuil d’acceptation automatique"
                value={threshold}
                disabled={busy === 'settings'}
                onChange={e => void setThreshold(Number(e.target.value))}
                className="rounded border border-border bg-background px-1.5 py-1"
              >
                {[5, 4, 3, 2].map(n => (
                  <option key={n} value={n}>
                    {n}/5 · {importanceMeta[n as Importance].label}
                  </option>
                ))}
              </select>
              <span className="text-muted-foreground">et plus</span>
            </label>
          )}
          <label className="flex items-center gap-1.5 text-muted-foreground">
            Pause à
            <select
              aria-label="Propositions à décider avant la pause du relais"
              value={cfg?.max_waiting ?? 3}
              disabled={busy === 'settings'}
              onChange={e => void setMaxWaiting(Number(e.target.value))}
              className="rounded border border-border bg-background px-1.5 py-1 text-foreground"
            >
              {[1, 2, 3, 5, 8, 12].map(n => (
                <option key={n} value={n}>
                  {n}
                </option>
              ))}
            </select>
            à décider
          </label>
          <label className="flex items-center gap-1.5 text-muted-foreground">
            En parallèle
            <select
              aria-label="Agents qui travaillent en même temps"
              value={cfg?.max_parallel ?? 0}
              disabled={busy === 'settings'}
              onChange={e => void setMaxParallel(Number(e.target.value))}
              className="rounded border border-border bg-background px-1.5 py-1 text-foreground"
            >
              <option value={0}>tous ({enabledAgents})</option>
              {Array.from({ length: Math.max(0, enabledAgents - 1) }, (_, i) => i + 1).map(n => (
                <option key={n} value={n}>
                  {n}
                </option>
              ))}
            </select>
          </label>
        </div>
      </div>

      <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-2xs text-muted-foreground">
        <span className="inline-flex items-center gap-1">
          <ArrowDownWideNarrow size={12} className="text-primary" />
          Chaque colonne est triée par importance : les agents prennent toujours la plus importante d’abord.
        </span>
        {cfg?.integration_branch && (
          <span className="inline-flex items-center gap-1">
            <GitMerge size={12} />
            Accepter fusionne dans <span className="font-mono text-foreground">{cfg.integration_branch}</span>. Rien n’est poussé ni déployé.
          </span>
        )}
      </div>

      <Directives loop={loop} busy={busy === 'directive'} onSend={text => run('directive', () => queueInstruction(loop.id, text))} />

      <DeliveryBar loop={loop} busy={busy === 'deliver'} onDeliver={() => run('deliver', () => deliverLoop(loop.id))} />

      {banner && (
        <div
          role="status"
          className={`flex items-start gap-2 rounded-lg border px-3 py-2 text-xs text-foreground ${
            banner.tone === 'error'
              ? 'border-destructive/40 bg-destructive/10'
              : banner.tone === 'warning'
                ? 'border-warning/45 bg-warning/10'
                : 'border-primary/30 bg-primary/5'
          }`}
        >
          <span className={`mt-0.5 shrink-0 ${banner.tone === 'error' ? 'text-destructive' : banner.tone === 'warning' ? 'text-warning' : 'text-primary'}`}>{banner.icon}</span>
          <span>{banner.text}</span>
        </div>
      )}

      <div className="md:overflow-x-auto md:pb-2">
        <div className="grid grid-cols-1 gap-3 md:min-w-[68rem] md:grid-cols-5">
          {columns.map(col => {
            const all = byStage[col.stage]
            const items = col.stage === 'done' && !showAllDone ? all.slice(0, DONE_VISIBLE) : all
            const Icon = col.icon
            const highlight = (col.stage === 'decide' && all.length > 0) || (col.stage === 'found' && all.some(p => !p.paused))
            let queuePos = 0
            return (
              <section
                key={col.stage}
                aria-label={col.title}
                className={`flex min-w-0 flex-col gap-2 rounded-xl border p-2.5 ${highlight ? 'border-warning/45 bg-warning/5' : 'border-border bg-card'}`}
              >
                <header className="flex items-start justify-between gap-2 px-1">
                  <div className="min-w-0">
                    <h3 className="flex items-center gap-1.5 text-xs font-medium text-foreground">
                      <Icon size={13} className={highlight ? 'text-warning' : 'text-muted-foreground'} />
                      {col.title}
                    </h3>
                    <p className="text-2xs text-muted-foreground">
                      {col.stage === 'found'
                        ? mode === 'manual'
                          ? 'Tu valides chaque piste'
                          : mode === 'all'
                            ? 'Toutes partent seules en correction'
                            : `Parties seules dès ${threshold}/5`
                        : col.stage === 'fixing'
                          ? 'Un agent écrit, Atlas teste'
                          : col.stage === 'review'
                            ? 'Un autre agent relit'
                            : col.stage === 'decide'
                              ? 'Accepter, retoucher ou refuser'
                              : 'Acceptées, refusées, abandonnées'}
                    </p>
                  </div>
                  <span className="rounded-full bg-secondary px-1.5 text-2xs tabular-nums text-muted-foreground">{all.length}</span>
                </header>
                {items.map(p => {
                  const action = runningOn(loop, p.id)
                  const working = !!action
                  const inFlight = col.stage === 'fixing' || col.stage === 'review'
                  const pos = inFlight && !p.paused && !working ? ++queuePos : null
                  return (
                    <ProposalCard
                      key={p.id}
                      loop={loop}
                      p={p}
                      stage={col.stage}
                      working={working}
                      action={action}
                      queuePosition={pos}
                      threshold={threshold}
                      busy={busy}
                      onOpen={() => setOpenId(p.id)}
                      onAction={(action, extra) => void act(p, action, extra)}
                      onDeliver={() => void run('deliver', () => deliverLoop(loop.id))}
                    />
                  )
                })}
                {all.length === 0 && <p className="px-1 py-4 text-center text-2xs text-muted-foreground">Rien ici pour l’instant.</p>}
                {col.stage === 'done' && all.length > DONE_VISIBLE && (
                  <button type="button" className="ui-focus-ring rounded px-1 py-1 text-2xs text-primary hover:underline" onClick={() => setShowAllDone(v => !v)}>
                    {showAllDone ? 'Afficher moins' : `Afficher les ${all.length - DONE_VISIBLE} autres`}
                  </button>
                )}
              </section>
            )
          })}
        </div>
      </div>

      <Sheet
        open={!!opened}
        onOpenChange={open => !open && setOpenId(null)}
        side="right"
        title={opened ? `Proposition #${opened.number}` : ''}
        description={opened ? opened.title : undefined}
        className="[inline-size:min(46rem,100%)]"
      >
        {opened && (
          <ProposalDetail
            key={opened.id}
            loop={loop}
            p={opened}
            busy={busy}
            threshold={threshold}
            missionLabels={missionLabels}
            onAction={(action, extra) => decideFromDetail(opened, action, extra)}
          />
        )}
      </Sheet>
    </section>
  )
}

/** Standing instructions every agent of the relay receives. */
function Directives({ loop, busy, onSend }: { loop: LoopItem; busy: boolean; onSend: (text: string) => Promise<boolean> }) {
  const [text, setText] = useState('')
  const list = loop.directives ?? []
  return (
    <details className="rounded-lg border border-border bg-card px-3 py-2 text-xs">
      <summary className="cursor-pointer font-medium text-foreground">Consignes pour les agents ({list.length})</summary>
      <div className="mt-2 flex flex-col gap-2">
        {list.length > 0 ? (
          <ul className="flex flex-col gap-1 text-muted-foreground">
            {list.slice(-8).map(d => (
              <li key={d.at + d.text}>· {d.text}</li>
            ))}
          </ul>
        ) : (
          <p className="text-muted-foreground">Aucune consigne. Exemple : « Ne touche pas au dossier server/ ».</p>
        )}
        <form
          className="flex flex-col gap-2 sm:flex-row"
          onSubmit={async e => {
            e.preventDefault()
            if (text.trim() && (await onSend(text.trim()))) setText('')
          }}
        >
          <label htmlFor={`directive-${loop.id}`} className="sr-only">
            Nouvelle consigne pour les agents
          </label>
          <input
            id={`directive-${loop.id}`}
            value={text}
            maxLength={8000}
            onChange={e => setText(e.target.value)}
            placeholder="Consigne transmise à chaque recherche, correctif et relecture"
            className="min-w-0 flex-1 rounded border border-border bg-background px-2 py-1.5"
          />
          <Button type="submit" size="sm" variant="secondary" loading={busy} disabled={!text.trim()}>
            Ajouter
          </Button>
        </form>
      </div>
    </details>
  )
}

/** Accepted work not yet in the project branch, and the merge into it. */
function DeliveryBar({ loop, busy, onDeliver }: { loop: LoopItem; busy: boolean; onDeliver: () => Promise<boolean> }) {
  const target = loop.delivery?.target || loop.proposal?.base_ref || ''
  const pending = (loop.proposals ?? []).filter(p => p.status === 'accepted' && !p.delivered)
  const state = loop.delivery?.state
  if (!target || (pending.length === 0 && !state)) return null
  if (state === 'resolving') {
    const conflicts = loop.delivery?.conflicts ?? []
    return (
      <div role="status" className="flex flex-wrap items-center gap-2 rounded-lg border border-warning/45 bg-warning/10 px-3 py-2 text-xs text-foreground">
        <GitMerge size={14} className="shrink-0 animate-pulse text-warning" />
        <span className="flex-1">
          Conflit avec <span className="font-mono">{target}</span>{conflicts.length > 0 ? ` (${conflicts.join(', ')})` : ''} : un agent le résout dans un dossier à part, puis Atlas teste et fusionne. Ton dossier n’est pas touché.
        </span>
      </div>
    )
  }
  return (
    <div className={`flex flex-wrap items-center gap-2 rounded-lg border px-3 py-2 text-xs text-foreground ${state === 'failed' ? 'border-destructive/40 bg-destructive/10' : 'border-success/35 bg-success/5'}`}>
      <GitMerge size={14} className={`shrink-0 ${state === 'failed' ? 'text-destructive' : 'text-success'}`} />
      <span className="min-w-0 flex-1">
        {state === 'failed'
          ? `La fusion dans ${target} n’a pas abouti : ${loop.delivery?.message || 'erreur inconnue'}`
          : `${pending.length} proposition${pending.length > 1 ? 's acceptées ne sont' : ' acceptée n’est'} pas encore dans ${target}.`}
      </span>
      {pending.length > 0 && (
        <Button size="sm" variant="primary" loading={busy} leadingIcon={<GitMerge size={13} />} onClick={() => void onDeliver()}>
          {state === 'failed' ? 'Réessayer la fusion' : `Fusionner dans ${target}`}
        </Button>
      )}
    </div>
  )
}

function ProposalCard({
  loop,
  p,
  stage,
  working,
  action,
  queuePosition,
  threshold,
  busy,
  onOpen,
  onAction,
  onDeliver,
}: {
  loop: LoopItem
  p: Proposal
  stage: ProposalStage
  working: boolean
  action?: RunningAction
  queuePosition: number | null
  threshold: number
  busy: string | null
  onOpen: () => void
  onAction: (action: ProposalActionType, extra?: { note?: string; importance?: number }) => void
  onDeliver?: () => void
}) {
  const inFlight = stage === 'fixing' || stage === 'review'
  const done = stage === 'done'
  const isBusy = (action: string) => busy === `${action}-${p.id}`
  const failing = p.checks && !p.checks.passed
  const reserve = p.reviews?.find(r => r.verdict !== 'ok')
  return (
    <article
      className={`flex flex-col gap-2 rounded-lg border p-2.5 ${
        p.paused ? 'border-dashed border-border bg-background/30' : working ? 'border-primary/50 bg-primary/5' : 'border-border bg-background/70'
      }`}
    >
      <div className="flex items-center justify-between gap-2">
        <ImportanceMeter value={p.importance} disabled={busy !== null} onChange={done ? undefined : v => onAction('importance', { importance: v })} />
        <span className="font-mono text-2xs tabular-nums text-muted-foreground">#{p.number}</span>
      </div>
      <button type="button" onClick={onOpen} className="ui-focus-ring flex flex-col gap-1.5 rounded text-left">
        <span className="flex flex-wrap items-center gap-1.5">
          <KindBadge p={p} />
          {p.auto_approved && !done && <span className="rounded-full border border-success/35 bg-success/10 px-1.5 py-0.5 text-2xs text-success">piste acceptée seule</span>}
          {failing && <span className="rounded-full border border-destructive/40 bg-destructive/10 px-1.5 py-0.5 text-2xs text-destructive">tests en échec</span>}
          {reserve && stage === 'decide' && (
            <span className="rounded-full border border-warning/45 bg-warning/10 px-1.5 py-0.5 text-2xs text-warning">{reserve.verdict === 'reject' ? 'relecture défavorable' : 'réserve en relecture'}</span>
          )}
          {p.needs_sync && !done && <span className="rounded-full border border-warning/45 bg-warning/10 px-1.5 py-0.5 text-2xs text-warning">conflit à résoudre</span>}
        </span>
        <span className="text-xs font-medium leading-snug text-foreground">{p.title}</span>
      </button>
      <div className="flex flex-wrap items-center gap-1">
        <AgentChip loop={loop} id={p.found_by} active={action?.worker_id === p.found_by} />
        {p.fixed_by && p.fixed_by !== p.found_by && <AgentChip loop={loop} id={p.fixed_by} active={action?.worker_id === p.fixed_by} />}
        {(stage === 'review' || stage === 'decide' || done) && p.reviews?.map(r => <AgentChip key={r.by + r.at} loop={loop} id={r.by} />)}
        {action && action.worker_id !== p.found_by && action.worker_id !== p.fixed_by && (
          <AgentChip loop={loop} id={action.worker_id} active />
        )}
      </div>

      {inFlight && (
        <div className="flex items-center gap-2">
          {p.paused ? (
            <>
              <span className="min-w-0 flex-1 text-2xs text-warning">
                {p.paused_reason === 'failures' ? `En pause après ${p.failures ?? 3} échecs` : 'En pause, branche conservée'}
              </span>
              <Button size="sm" variant="secondary" loading={isBusy('resume')} leadingIcon={<Play size={12} />} onClick={() => onAction('resume')}>
                Reprendre
              </Button>
            </>
          ) : (
            <>
              {working ? (
                <span className="flex min-w-0 flex-1 items-center gap-1.5 text-2xs text-muted-foreground">
                  <span className="h-1 flex-1 overflow-hidden rounded-full bg-secondary">
                    <span className="block h-full w-3/5 animate-pulse bg-primary" />
                  </span>
                  {action?.phase === 'verifying' ? 'tests' : stage === 'fixing' ? 'écrit' : 'relit'}
                </span>
              ) : (
                <span className="min-w-0 flex-1 text-2xs text-muted-foreground">
                  {queuePosition ? `en file · n° ${queuePosition}` : 'en file'}
                  {p.retouch_note ? ' · retouche' : ''}
                  {p.fix_attempts ? ` · essai ${p.fix_attempts + 1}` : ''}
                </span>
              )}
              <Button size="sm" variant="ghost" loading={isBusy('pause')} leadingIcon={<Pause size={12} />} onClick={() => onAction('pause')}>
                Pause
              </Button>
            </>
          )}
        </div>
      )}

      {stage === 'found' &&
        (p.paused ? (
          <div className="flex items-center gap-2">
            <span className="flex-1 text-2xs text-warning">Mise de côté</span>
            <Button size="sm" variant="secondary" loading={isBusy('resume')} leadingIcon={<Play size={12} />} onClick={() => onAction('resume')}>
              Reprendre
            </Button>
          </div>
        ) : (
          !autoApproves(threshold, p.importance) && (
            <div className="flex flex-wrap gap-1.5">
              <Button size="sm" variant="primary" loading={isBusy('approve')} leadingIcon={<Check size={12} />} onClick={() => onAction('approve')}>
                Corrige
              </Button>
              <Button size="sm" variant="ghost" loading={isBusy('ignore')} leadingIcon={<X size={12} />} onClick={() => onAction('ignore')}>
                Ignore
              </Button>
            </div>
          )
        ))}

      {stage === 'decide' && (
        <div className="flex flex-wrap gap-1.5">
          <Button size="sm" variant="primary" loading={isBusy('accept')} leadingIcon={<Check size={12} />} onClick={() => onAction('accept')}>
            Accepter
          </Button>
          <Button size="sm" variant="secondary" onClick={onOpen}>
            Voir
          </Button>
        </div>
      )}

      {done && (
        <div className="flex flex-wrap items-center gap-1.5">
          <StatusPill status={doneMeta[p.status]?.status ?? 'idle'}>{doneMeta[p.status]?.label ?? p.status}</StatusPill>
          {p.status === 'accepted' && p.delivered && (
            <span className="inline-flex items-center gap-1 rounded-full border border-success/40 bg-success/10 px-1.5 py-0.5 text-2xs text-success">
              <GitMerge size={10} />
              dans {loop.delivery?.target || loop.proposal?.base_ref || 'la branche'}
            </span>
          )}
          {p.status === 'accepted' && !p.delivered && onDeliver && (
            <Button size="sm" variant="secondary" loading={busy === 'deliver'} disabled={loop.delivery?.state === 'resolving'} leadingIcon={<GitMerge size={12} />} onClick={onDeliver}>
              Fusionner dans {loop.proposal?.base_ref || 'la branche'}
            </Button>
          )}
        </div>
      )}
    </article>
  )
}

function Section({ title, icon, children }: { title: string; icon: ReactNode; children: ReactNode }) {
  return (
    <section className="flex min-w-0 flex-col gap-1.5">
      <h4 className="flex items-center gap-1.5 text-2xs font-medium uppercase tracking-wide text-muted-foreground">
        {icon}
        {title}
      </h4>
      {children}
    </section>
  )
}

function DiffView({ loopId, p }: { loopId: string; p: Proposal }) {
  const [diff, setDiff] = useState<string | null>(null)
  const [truncated, setTruncated] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const version = `${p.head_commit ?? ''}|${p.merge_commit ?? ''}`
  useEffect(() => {
    const controller = new AbortController()
    setError(null)
    fetchProposalDiff(loopId, p.id, controller.signal)
      .then(res => {
        setDiff(res.diff)
        setTruncated(!!res.truncated)
      })
      .catch(err => {
        if (!controller.signal.aborted) setError(err instanceof Error ? err.message : 'Diff indisponible.')
      })
    return () => controller.abort()
  }, [loopId, p.id, version])
  if (error) return <p className="text-xs text-destructive">{error}</p>
  if (diff === null) return <p className="text-xs text-muted-foreground">Chargement du diff…</p>
  if (!diff.trim()) return <p className="text-xs text-muted-foreground">Aucun changement à afficher.</p>
  return (
    <div className="overflow-x-auto rounded-lg border border-border bg-[#0c0f14]">
      <pre className="min-w-max py-2 font-mono text-2xs leading-5 text-[#e2e8f0]">
        {diff.split('\n').map((line, i) => {
          const cls = line.startsWith('+++') || line.startsWith('---') || line.startsWith('diff ') || line.startsWith('index ')
            ? 'text-muted-foreground'
            : line.startsWith('@@')
              ? 'text-primary'
              : line.startsWith('+')
                ? 'bg-success/10 text-success'
                : line.startsWith('-')
                  ? 'bg-destructive/10 text-destructive'
                  : ''
          return (
            <div key={i} className={`px-3 ${cls}`}>
              {line || ' '}
            </div>
          )
        })}
      </pre>
      {truncated && <p className="border-t border-border px-3 py-1.5 text-2xs text-muted-foreground">Diff tronqué : ouvre la branche pour tout voir.</p>}
    </div>
  )
}

function ProposalDetail({
  loop,
  p,
  busy,
  threshold,
  missionLabels,
  onAction,
}: {
  loop: LoopItem
  p: Proposal
  busy: string | null
  threshold: number
  missionLabels: Record<string, string>
  onAction: (action: ProposalActionType, extra?: { note?: string; importance?: number }) => Promise<boolean>
}) {
  const [mode, setMode] = useState<null | 'reject' | 'retouch'>(null)
  const [note, setNote] = useState('')
  const stage = boardStage(p)
  const isBusy = (action: string) => busy === `${action}-${p.id}`
  const add = (p.files ?? []).reduce((s, f) => s + f.add, 0)
  const del = (p.files ?? []).reduce((s, f) => s + f.del, 0)
  const working = !!runningOn(loop, p.id)
  const submit = async () => {
    if (!mode) return
    if (await onAction(mode, { note: note.trim() })) {
      setMode(null)
      setNote('')
    }
  }
  return (
    <article className="flex min-w-0 flex-col gap-4 text-xs">
      <header className="flex flex-col gap-2">
        <div className="flex flex-wrap items-center gap-2 text-2xs text-muted-foreground">
          <KindBadge p={p} />
          {p.mission && <span>{missionLabels[p.mission] || (p.mission === 'free' ? 'Choix libre' : p.mission)}</span>}
          {stage === 'done' && <StatusPill status={doneMeta[p.status]?.status ?? 'idle'}>{doneMeta[p.status]?.label ?? p.status}</StatusPill>}
          {p.paused && <StatusPill status="waiting">En pause</StatusPill>}
          {working && <StatusPill status="running">En cours</StatusPill>}
        </div>
        <div className="flex flex-wrap items-center gap-1.5 text-2xs text-muted-foreground">
          Trouvé par <AgentChip loop={loop} id={p.found_by} />
          {p.fixed_by && (
            <>
              corrigé par <AgentChip loop={loop} id={p.fixed_by} />
            </>
          )}
          {p.branch && stage !== 'done' && (
            <span className="inline-flex items-center gap-1 font-mono text-primary">
              <GitBranch size={11} />
              {p.branch}
            </span>
          )}
        </div>
      </header>

      <section className="flex flex-col gap-1.5 rounded-lg border border-border bg-background/60 p-3">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <span className="font-medium text-foreground">Importance</span>
          <ImportanceMeter value={p.importance} disabled={busy !== null} onChange={stage === 'done' ? undefined : v => void onAction('importance', { importance: v })} />
        </div>
        <p className="text-2xs text-muted-foreground">
          {p.importance_by_user ? 'Changée par toi.' : `Donnée par ${workerLabel(loop, p.found_by) || 'l’agent'}${p.importance_why ? ` : ${p.importance_why}` : '.'}`}
        </p>
        <p className="text-2xs text-muted-foreground">{verificationFor(loop, p.importance)}</p>
      </section>

      <div className="grid gap-4 md:grid-cols-2">
        <Section title="Le problème" icon={<TriangleAlert size={12} />}>
          <p className="whitespace-pre-wrap leading-relaxed text-foreground">{p.problem || 'Non décrit.'}</p>
          {p.proof && <p className="whitespace-pre-wrap text-2xs text-muted-foreground">Preuve : {p.proof}</p>}
        </Section>
        <Section title="Le correctif" icon={<Sparkles size={12} />}>
          <p className="whitespace-pre-wrap leading-relaxed text-foreground">{p.fix?.change || p.change || 'Pas encore écrit.'}</p>
          {p.fix?.limitations && <p className="whitespace-pre-wrap text-2xs text-muted-foreground">Limites : {p.fix.limitations}</p>}
          {(p.files?.length ?? 0) > 0 && (
            <ul className="flex flex-col gap-0.5">
              {p.files!.map(f => (
                <li key={f.path} className="flex items-center gap-1.5 font-mono text-2xs text-muted-foreground">
                  <FileCode2 size={11} className="shrink-0" />
                  <span className="min-w-0 truncate">{f.path}</span>
                  <span className="text-success">+{f.add}</span>
                  <span className="text-destructive">−{f.del}</span>
                </li>
              ))}
            </ul>
          )}
        </Section>
      </div>

      {(p.checks || (p.reviews?.length ?? 0) > 0) && (
        <div className="grid gap-2 sm:grid-cols-2">
          {p.checks && (
            <div className={`flex items-start gap-2 rounded-lg border px-3 py-2 ${p.checks.passed ? 'border-success/35 bg-success/5' : 'border-destructive/40 bg-destructive/10'}`}>
              <CheckCircle2 size={14} className={`mt-0.5 shrink-0 ${p.checks.passed ? 'text-success' : 'text-destructive'}`} />
              <div className="min-w-0">
                <div className="font-medium text-foreground">Tests lancés par Atlas : {p.checks.passed ? 'réussis' : 'en échec'}</div>
                <div className="truncate font-mono text-2xs text-muted-foreground">{p.checks.command}</div>
                {p.fix?.checks && <div className="text-2xs text-muted-foreground">L’agent déclare : {p.fix.checks}</div>}
                {p.checks.output && (
                  <details className="mt-1">
                    <summary className="cursor-pointer text-2xs text-primary">Sortie des tests</summary>
                    <pre className="mt-1 max-h-48 overflow-auto whitespace-pre-wrap font-mono text-2xs text-muted-foreground">{p.checks.output}</pre>
                  </details>
                )}
              </div>
            </div>
          )}
          {p.reviews?.map(r => (
            <div
              key={r.by + r.at}
              className={`flex items-start gap-2 rounded-lg border px-3 py-2 ${r.verdict === 'ok' ? 'border-success/35 bg-success/5' : 'border-warning/45 bg-warning/10'}`}
            >
              {r.verdict === 'ok' ? <ShieldCheck size={14} className="mt-0.5 shrink-0 text-success" /> : <MessageSquareWarning size={14} className="mt-0.5 shrink-0 text-warning" />}
              <div className="min-w-0">
                <div className="font-medium text-foreground">
                  Relecture de {workerLabel(loop, r.by)} : {r.verdict === 'ok' ? 'd’accord' : r.verdict === 'reserve' ? 'avec réserve' : 'à reprendre'}
                </div>
                {r.same_agent && <div className="text-2xs text-warning">Aucun autre agent disponible : l’agent a relu son propre correctif.</div>}
                <div className="text-2xs text-muted-foreground">{r.note}</div>
              </div>
            </div>
          ))}
        </div>
      )}

      {p.last_error && stage !== 'done' && (
        <div className="rounded-lg border border-destructive/40 bg-destructive/10 px-3 py-2 text-destructive">Dernier échec : {p.last_error}</div>
      )}
      {p.retouch_note && stage !== 'done' && (
        <div className="rounded-lg border border-primary/30 bg-primary/5 px-3 py-2 text-foreground">À reprendre : {p.retouch_note}</div>
      )}

      {(p.branch || p.merge_commit) && (p.files?.length ?? 0) > 0 && (
        <Section title={`Modifications · ${p.files!.length} fichier${p.files!.length > 1 ? 's' : ''} · +${add} −${del}`} icon={<FileCode2 size={12} />}>
          <DiffView loopId={loop.id} p={p} />
        </Section>
      )}

      {stage === 'done' && (
        <div className="flex items-start gap-2 rounded-lg border border-border bg-secondary/40 px-3 py-2 text-foreground">
          {p.status === 'accepted' ? <GitMerge size={14} className="mt-0.5 shrink-0 text-success" /> : <X size={14} className="mt-0.5 shrink-0 text-muted-foreground" />}
          <span>
            {p.status === 'accepted'
              ? p.delivered
                ? `Fusionnée dans ${loop.proposal?.integration_branch}, puis dans ${loop.delivery?.target || loop.proposal?.base_ref}.`
                : `Fusionnée dans ${loop.proposal?.integration_branch}. « Fusionner dans ${loop.proposal?.base_ref || 'la branche'} » l’amène dans ta branche.`
              : p.status === 'dropped'
                ? p.last_error || 'L’agent n’a rien trouvé à changer.'
                : `Refusée${p.reject_reason ? ` : « ${p.reject_reason} »` : ''}. Les agents ne reproposeront pas la même chose.`}
          </span>
        </div>
      )}

      {stage !== 'done' && (
        <div className="flex flex-col gap-2 border-t border-border pt-3">
          <div className="flex flex-wrap items-center gap-2">
            {stage === 'found' && !p.paused && (
              <Button variant="primary" size="sm" loading={isBusy('approve')} leadingIcon={<Check size={13} />} onClick={() => void onAction('approve')}>
                Corrige
              </Button>
            )}
            {stage === 'decide' && (
              <>
                <Button variant="primary" size="sm" loading={isBusy('accept')} leadingIcon={<Check size={13} />} onClick={() => void onAction('accept')}>
                  Accepter
                </Button>
                <Button variant="secondary" size="sm" leadingIcon={<RotateCcw size={13} />} onClick={() => setMode(mode === 'retouch' ? null : 'retouch')}>
                  Retoucher
                </Button>
              </>
            )}
            {stage !== 'decide' &&
              (p.paused ? (
                <Button variant="secondary" size="sm" loading={isBusy('resume')} leadingIcon={<Play size={13} />} onClick={() => void onAction('resume')}>
                  Reprendre
                </Button>
              ) : (
                <Button variant="secondary" size="sm" loading={isBusy('pause')} leadingIcon={<Pause size={13} />} onClick={() => void onAction('pause')}>
                  {working ? 'Mettre cette action en pause' : stage === 'found' ? 'Mettre de côté' : 'Pause'}
                </Button>
              ))}
            <Button variant="ghost" size="sm" leadingIcon={<X size={13} />} onClick={() => setMode(mode === 'reject' ? null : 'reject')}>
              {stage === 'found' ? 'Ignorer' : stage === 'decide' ? 'Refuser' : 'Abandonner'}
            </Button>
          </div>
          {stage === 'found' && autoApproves(threshold, p.importance) && !p.paused && (
            <p className="text-2xs text-muted-foreground">Cette piste partira seule en correction : son importance atteint le seuil réglé.</p>
          )}
          {mode && (
            <form
              className="flex flex-col gap-2 rounded-lg border border-border bg-background/60 p-2.5"
              onSubmit={e => {
                e.preventDefault()
                void submit()
              }}
            >
              <label htmlFor={`proposal-note-${p.id}`} className="text-muted-foreground">
                {mode === 'reject'
                  ? 'Pourquoi ? Facultatif. Les agents s’en souviendront pour ne pas reproposer la même chose.'
                  : 'Qu’est-ce qui doit changer ? Le prochain agent du relais reprend la branche avec ta remarque.'}
              </label>
              <textarea
                id={`proposal-note-${p.id}`}
                rows={3}
                maxLength={4000}
                value={note}
                onChange={e => setNote(e.target.value)}
                className="w-full rounded border border-border bg-background p-2"
              />
              <div className="flex gap-2">
                <Button type="submit" size="sm" variant={mode === 'reject' ? 'destructive' : 'primary'} loading={isBusy(mode)}>
                  {mode === 'reject' ? (stage === 'found' ? 'Ignorer la piste' : 'Refuser la proposition') : 'Renvoyer en retouche'}
                </Button>
                <Button size="sm" variant="ghost" onClick={() => setMode(null)}>
                  Annuler
                </Button>
              </div>
            </form>
          )}
        </div>
      )}
    </article>
  )
}
