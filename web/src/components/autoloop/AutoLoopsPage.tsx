import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { Check, ChevronDown, FolderGit2, GitMerge, History, ListOrdered, Pause, Play, Plus, RotateCcw, ShieldCheck, SlidersHorizontal, Trash2, TriangleAlert, X, XCircle } from 'lucide-react'
import { Button, EmptyState } from '../ui'
import { fetchLoopsMeta, type LoopsMeta } from '../loops/loopsApi'
import {
  CLI_LABEL,
  FAMILY_LABEL,
  addAgent,
  agentAction,
  agentLabel,
  configureAgent,
  deleteLoop,
  fetchAutoLoops,
  formatTokens,
  mergeAll,
  planAction,
  setProjectRunning,
  startLoop,
  stopLoop,
  taskAction,
  weighted,
  type AgentInput,
  type AgentView,
  type AutoLoop,
  type CLI,
  type Task,
  type TaskAction,
} from './autoloopApi'
import { AgentModelPicker, formatAgentModelBadge } from './AgentModelPicker'
import { NewLoopDialog } from './NewLoopDialog'
import { TaskDetail } from './TaskDetail'
import { CLI_COLOR, ContextBar, Dot, Empty, KindBadge, LiveLine, OutsideNote, PriorityBadge, SeenBy, StateMark, Switch, VerdictPill, formatClock, metricChange } from './parts'
import { LoopPanel } from './LoopPanel'
import { errorText, queryClient, useData, type Pending } from '../../lib/query'
import { AUTOLOOPS, LOOPS_META, applyAgentAction, applyAgentConfig, applyLoopRunning, applyTaskAction, autoloopWrite, dropLoop, putLoop, useAutoloopPending, type AutoloopResult } from './autoloopData'

const ALL_PROJECTS = '*'
const NO_LOOPS: AutoLoop[] = []

const ACTIVE_STATES = new Set(['running', 'budget'])

function isOn(l: AutoLoop) {
  return ACTIVE_STATES.has(l.state)
}

function pendingDecisions(loops: AutoLoop[]) {
  return loops.reduce((count, loop) => count + (loop.tasks ?? []).filter(t => t.state === 'lead' || t.state === 'ready' || t.state === 'failed').length, 0)
}

interface Selected {
  loopId: string
  taskId: string
}

export function AutoLoopsPage({ onOpenLegacy }: { onOpenLegacy?: () => void }) {
  // The server announces each change of a loop: no polling while the connection is up. A
  // running loop keeps one slow check, for what moves with the clock alone (a quota window
  // that ends, a retry time).
  const runningInCache = queryClient.getQueryData<AutoLoop[]>(AUTOLOOPS)?.some(l => l.state === 'running') ?? false
  const loopsQuery = useData(AUTOLOOPS, fetchAutoLoops, {
    poll: runningInCache ? 2000 : 8000,
    always: runningInCache ? 60_000 : false,
  })
  const loops = loopsQuery.data ?? NO_LOOPS
  const loaded = !loopsQuery.isPending
  const meta = useData<LoopsMeta>(LOOPS_META, fetchLoopsMeta, { staleTime: 30_000 }).data ?? null
  const [actionError, setError] = useState<string | null>(null)
  const [hiddenLoadError, setHiddenLoadError] = useState(0)
  const loadError = loopsQuery.isError && loopsQuery.errorUpdatedAt !== hiddenLoadError ? errorText(loopsQuery.error, 'Impossible de charger les boucles.') : null
  const error = actionError ?? loadError
  const busy = useAutoloopPending()
  const [project, setProject] = useState('')
  const [selected, setSelected] = useState<Selected | null>(null)
  const [newOpen, setNewOpen] = useState(false)
  const [panelLoop, setPanelLoop] = useState<string | null>(null)
  const [, setClock] = useState(0)
  const chosenByUser = useRef(false)

  const anyRunning = loops.some(l => l.state === 'running')
  useEffect(() => {
    if (!anyRunning) return
    const timer = window.setInterval(() => setClock(c => c + 1), 1000)
    return () => window.clearInterval(timer)
  }, [anyRunning])

  const projects = useMemo(() => {
    const byPath = new Map<string, { path: string; name: string; loops: AutoLoop[] }>()
    for (const l of loops) {
      const p = byPath.get(l.project) ?? { path: l.project, name: l.project_name, loops: [] }
      p.loops.push(l)
      byPath.set(l.project, p)
    }
    return [...byPath.values()].sort((a, b) => a.name.localeCompare(b.name))
  }, [loops])

  // Open the decision queue when several projects are available.
  useEffect(() => {
    if (projects.length === 0) return
    if (chosenByUser.current && (project === ALL_PROJECTS || projects.some(p => p.path === project))) return
    if (projects.length > 1) {
      if (project !== ALL_PROJECTS) setProject(ALL_PROJECTS)
      return
    }
    if (projects[0].path !== project) setProject(projects[0].path)
  }, [projects, project])

  const projectsByAttention = [...projects].sort((a, b) => pendingDecisions(b.loops) - pendingDecisions(a.loops))
  const current = projects.find(p => p.path === project)
  const idx = projects.findIndex(p => p.path === project)
  const go = (d: -1 | 1) => {
    if (projects.length < 2) return
    chosenByUser.current = true
    setProject(projects[(idx + d + projects.length) % projects.length].path)
  }

  // The screen changes at once; the server's answer, or its refusal, follows.
  const run = (key: string, scope: string, send: () => Promise<AutoloopResult>, apply?: () => void) => {
    setError(null)
    return autoloopWrite({
      mark: key,
      // Only what shows at once is queued; a command is sent right away.
      scope: apply ? scope : undefined,
      send,
      apply,
      onWarning: setError,
      onFailed: err => setError(errorText(err, 'Action impossible.')),
    }).catch(() => undefined)
  }

  const setProjectOn = (path: string, on: boolean) =>
    run(`project-${path}`, `project-${path}`, () => setProjectRunning(path, on), applyLoopRunning(loops.filter(l => l.project === path).map(l => l.id), on))

  const onAgentAction = (l: AutoLoop, a: AgentView, action: 'pause' | 'resume' | 'remove') =>
    run(`agent-${l.id}-${a.id}`, `agent-${l.id}-${a.id}`, () => agentAction(l.id, a.id, action), applyAgentAction(l.id, a.id, action))

  const onTask = (loopId: string, taskId: string, action: TaskAction, note?: string, reserved?: boolean) =>
    run(`task-${taskId}-${action}`, `task-${taskId}`, () => taskAction(loopId, taskId, action, note, reserved), applyTaskAction(loopId, taskId, action, note))

  const allTasks = loops.flatMap(l => l.tasks ?? [])
  const toDecide = allTasks.filter(t => t.state === 'lead').length
  const toMerge = allTasks.filter(t => t.state === 'ready').length
  const today = loops.reduce((s, l) => s + l.spent_today, 0)
  const openLoop = selected ? loops.find(l => l.id === selected.loopId) : undefined
  const openTask = openLoop?.tasks?.find(t => t.id === selected?.taskId)

  return (
    <main className="flex flex-1 flex-col gap-3 overflow-hidden px-4 py-3 text-sm sm:px-6">
      <header className="flex shrink-0 flex-wrap items-end justify-between gap-3">
        <div className="min-w-0">
          <h1 className="text-xl font-semibold tracking-tight text-foreground">Boucles</h1>
          <p className="mt-0.5 text-xs text-muted-foreground">
            {toDecide > 0 ? <span className="font-medium text-warning">{toDecide} piste{toDecide > 1 ? 's' : ''} à décider</span> : 'Aucune piste à décider'}
            {toMerge > 0 && <span className="text-success"> · {toMerge} tâche{toMerge > 1 ? 's' : ''} à fusionner</span>}
            {today > 0 && <span> · {formatTokens(today)} tokens aujourd’hui</span>}
          </p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          {onOpenLegacy && (
            <Button size="sm" variant="ghost" leadingIcon={<History size={14} />} onClick={onOpenLegacy}>
              Anciennes boucles
            </Button>
          )}
          <Button size="sm" variant="primary" leadingIcon={<Plus size={14} />} onClick={() => setNewOpen(true)}>
            Nouvelle boucle
          </Button>
        </div>
      </header>

      {error && (
        <div role="alert" className="flex shrink-0 items-center gap-2 rounded-xl border border-destructive/40 bg-destructive/10 px-3 py-2 text-xs text-destructive">
          <TriangleAlert size={15} className="shrink-0" />
          <span className="flex-1">{error}</span>
          <button type="button" className="underline" onClick={() => { setError(null); setHiddenLoadError(loopsQuery.errorUpdatedAt) }}>
            Fermer
          </button>
        </div>
      )}

      <WorkingBar loops={loops} busy={busy} onStopAgent={(l, a) => void onAgentAction(l, a, 'pause')} onOpenProject={p => { chosenByUser.current = true; setProject(p) }} />

      {!loaded ? (
        <p className="text-xs text-muted-foreground">Chargement…</p>
      ) : projects.length === 0 ? (
        <div className="flex flex-1 items-center justify-center p-6">
          <div className="atlas-surface w-full max-w-xl rounded-2xl px-6 py-10">
            <EmptyState
              icon={<FolderGit2 size={24} />}
              title="Donne un objectif à tes agents"
              description="Ils cherchent des pistes, tu donnes le feu vert, ils codent, une autre IA relit, tu fusionnes."
              action={
                <Button variant="primary" onClick={() => setNewOpen(true)} leadingIcon={<Plus size={14} />}>
                  Nouvelle boucle
                </Button>
              }
            />
          </div>
        </div>
      ) : (
        <div className="flex min-h-0 flex-1 flex-col gap-3 md:flex-row">
          <nav aria-label="Projets" className="flex shrink-0 gap-2 overflow-x-auto md:w-[232px] md:flex-col md:overflow-y-auto md:overflow-x-visible">
            <div className="hidden px-1.5 pb-1 text-[10px] font-semibold uppercase tracking-wider text-muted-foreground md:block">Projets</div>
            {projects.length > 1 && (
              <Button size="sm" variant={project === ALL_PROJECTS ? 'secondary' : 'ghost'} onClick={() => {
                chosenByUser.current = true
                setProject(ALL_PROJECTS)
              }}>Tous les projets</Button>
            )}
            {projects.map(p => (
              <ProjectItem
                key={p.path}
                name={p.name}
                loops={p.loops}
                active={p.path === project}
                busy={busy.is(`project-${p.path}`)}
                onClick={() => {
                  chosenByUser.current = true
                  setProject(p.path)
                }}
                onToggle={on => void setProjectOn(p.path, on)}
              />
            ))}
          </nav>

          {project === ALL_PROJECTS && (
            <section aria-label="Décisions par projet" className="min-h-0 flex-1 space-y-3 overflow-y-auto">
              {projectsByAttention.map(p => (
                <section key={p.path} className="atlas-surface space-y-2 rounded-xl p-3">
                  <header className="flex flex-wrap items-center justify-between gap-2">
                    <button type="button" className="font-semibold hover:underline" onClick={() => {
                      chosenByUser.current = true
                      setProject(p.path)
                    }}>{p.name}</button>
                    <Button size="sm" variant="secondary" disabled={busy.is(`project-${p.path}`)} onClick={() => void setProjectOn(p.path, !p.loops.some(isOn))}>
                      {p.loops.some(isOn) ? 'Suspendre le projet' : 'Reprendre le projet'}
                    </Button>
                  </header>
                  {p.loops.map(l => {
                    const tasks = (l.tasks ?? []).filter(t => ['lead', 'ready', 'failed'].includes(t.state))
                    const gains = (l.tasks ?? []).filter(t => t.state === 'merged' && (
                      t.experiment?.outcome === 'gain' || t.metrics?.some(metric => metric.goal_met)
                    )).length
                    const regressions = (l.tasks ?? []).filter(t => t.observations?.some(ob => ob.outcome === 'regression' || ob.outcome === 'recheck_failed')).length
                    return (
                      <div key={l.id} className="border-t border-border/70 pt-2 text-xs">
                        <button type="button" className="font-medium hover:underline" onClick={() => setPanelLoop(l.id)}>{l.name}</button>
                        <p className="text-muted-foreground">{l.objective} · {l.state_note || (isOn(l) ? 'En cours' : 'À l’arrêt')} · {gains} gain(s) ciblé(s) livré(s)
                          {regressions > 0 && ` · ${regressions} livraison(s) à revoir`}
                        </p>
                        <p className="text-muted-foreground">{formatTokens(l.spent_today)} tokens aujourd’hui{l.daily_budget ? ` sur ${formatTokens(l.daily_budget)}` : ''}</p>
                        {tasks.map(t => (
                          <button key={t.id} type="button" onClick={() => setSelected({ loopId: l.id, taskId: t.id })} className="my-1 flex w-full items-center justify-between gap-2 rounded-lg bg-secondary/45 px-2 py-1.5 text-left hover:bg-secondary">
                            {t.title} <StateMark state={t.state} withLabel />
                          </button>
                        ))}
                      </div>
                    )
                  })}
                </section>
              ))}
            </section>
          )}

          {current && (
            <ProjectPanel
              name={current.name}
              path={current.path}
              loops={current.loops}
              position={`${idx + 1}/${projects.length}`}
              meta={meta}
              busy={busy}
              onPrev={() => go(-1)}
              onNext={() => go(1)}
              onToggleProject={on => void setProjectOn(current.path, on)}
              onNew={() => setNewOpen(true)}
              onLoop={(id, action) =>
                void run(
                  `loop-${id}-${action}`,
                  `loop-run-${id}`,
                  () => (action === 'delete' ? deleteLoop(id) : action === 'start' ? startLoop(id) : action === 'stop' ? stopLoop(id) : mergeAll(id)),
                  // A merge is a command: its result is the server's to tell.
                  action === 'delete' ? () => dropLoop(id) : action === 'merge-all' ? undefined : applyLoopRunning([id], action === 'start'),
                )
              }
              onAgent={(l, a, action) => void onAgentAction(l, a, action)}
              onAddAgent={(l, input) => void run(`add-${l.id}`, `loop-${l.id}`, () => addAgent(l.id, input))}
              onConfigureAgent={(l, a, cfg) => void run(`agent-${l.id}-${a.id}`, `agent-${l.id}-${a.id}`, () => configureAgent(l.id, a.id, cfg), applyAgentConfig(l.id, a.id, cfg))}
              onTask={(l, t, action, note) => void onTask(l.id, t.id, action, note)}
              onOpenTask={(l, t) => setSelected({ loopId: l.id, taskId: t.id })}
              onOpenLoop={id => setPanelLoop(id)}
              onPlan={(id, action, note) => void run(`plan-${id}`, `loop-${id}`, () => planAction(id, action, note))}
            />
          )}
        </div>
      )}

      {panelLoop && loops.find(l => l.id === panelLoop) && (
        <LoopPanel loop={loops.find(l => l.id === panelLoop)!} onClose={() => setPanelLoop(null)} onSaved={res => putLoop(res.loop)} />
      )}

      {openLoop && openTask && (
        <TaskDetail
          loop={openLoop}
          task={openTask}
          busy={busy.startsWith(`task-${openTask.id}`)}
          onAction={(action, note, reserved) => void onTask(openLoop.id, openTask.id, action, note, reserved)}
          onClose={() => setSelected(null)}
        />
      )}

      <NewLoopDialog
        open={newOpen}
        onOpenChange={setNewOpen}
        meta={meta}
        initialProject={project === ALL_PROJECTS ? '' : project}
        onCreated={loop => {
          putLoop(loop)
          chosenByUser.current = true
          setProject(loop.project)
        }}
      />
    </main>
  )
}

/* ---------- Au travail ---------- */

function WorkingBar({
  loops,
  busy,
  onStopAgent,
  onOpenProject,
}: {
  loops: AutoLoop[]
  busy: Pending
  onStopAgent: (l: AutoLoop, a: AgentView) => void
  onOpenProject: (project: string) => void
}) {
  const working = loops.flatMap(l => (l.agents ?? []).filter(a => a.status === 'working').map(a => ({ l, a })))
  const waiting = loops.filter(l => l.state === 'running' && l.state_note === 'attend tes choix')
  const accounts = new Map<string, AgentView>()
  for (const l of loops) for (const a of l.agents ?? []) {
    const key = `${a.cli}:${a.person ?? ''}`
    const prev = accounts.get(key)
    if (!prev || (a.quotas?.length ?? 0) > (prev.quotas?.length ?? 0) || a.limited_until) accounts.set(key, a)
  }
  return (
    <section aria-label="Au travail" className="flex shrink-0 flex-wrap items-center gap-2">
      <span className="flex items-center gap-1.5 pr-1 text-xs font-semibold text-foreground">
        <Dot color={working.length ? 'var(--success)' : 'var(--border)'} pulse={working.length > 0} />
        Au travail · {working.length}
      </span>
      {working.length === 0 && <span className="text-xs text-muted-foreground">Aucun agent ne travaille.</span>}
      {waiting.length > 0 && (
        <button
          type="button"
          onClick={() => onOpenProject(waiting[0].project)}
          title="Ces boucles ont fait leurs propositions et ne dépensent plus rien tant que tu n’as pas choisi."
          className="ui-focus-ring rounded-full border border-warning/40 bg-warning/10 px-2.5 py-1 text-[11px] text-warning hover:bg-warning/20"
        >
          {waiting.length} boucle{waiting.length > 1 ? 's' : ''} attend{waiting.length > 1 ? 'ent' : ''} tes choix
        </button>
      )}
      {working.map(({ l, a }) => {
        const task = a.action?.task_id ? (l.tasks ?? []).find(t => t.id === a.action?.task_id) : undefined
        const what = a.action?.kind === 'scout' ? 'cherche des pistes' : a.action?.kind === 'review' ? `relit « ${task?.title ?? ''} »` : `code « ${task?.title ?? ''} »`
        return (
          <div key={`${l.id}-${a.id}`} className="flex min-w-0 max-w-full items-center gap-2 rounded-full border border-border/80 bg-card/70 py-1 pl-2.5 pr-1">
            <button type="button" onClick={() => onOpenProject(l.project)} className="ui-focus-ring flex min-w-0 items-center gap-1.5 rounded-full text-left text-[11px]">
              <Dot color={CLI_COLOR[a.cli]} />
              <span className="shrink-0 font-medium text-foreground">{agentLabel(a)}</span>
              <span className="shrink-0 text-muted-foreground">{l.project_name}</span>
              <span className="min-w-0 max-w-[240px] truncate text-muted-foreground">{what}</span>
            </button>
            <button
              type="button"
              disabled={busy.is(`agent-${l.id}-${a.id}`)}
              onClick={() => onStopAgent(l, a)}
              aria-label={`Arrêter ${agentLabel(a)} sur ${l.name}`}
              title="Arrêter cet agent"
              className="ui-focus-ring flex h-6 w-6 shrink-0 items-center justify-center rounded-full text-muted-foreground hover:bg-destructive/15 hover:text-destructive"
            >
              <Pause size={12} />
            </button>
          </div>
        )
      })}
      {accounts.size > 0 && (
        <span className="ml-auto flex flex-wrap items-center gap-x-3 gap-y-1 text-[11px] text-muted-foreground">
          {[...accounts.values()].map(a => {
            const worst = (a.quotas ?? []).reduce((m, q) => Math.max(m, q.used), -1)
            return (
              <span key={`${a.cli}:${a.person ?? ''}`} className="inline-flex items-center gap-1.5">
                <Dot color={CLI_COLOR[a.cli]} className="h-1.5 w-1.5" />
                {agentLabel(a)}
                {a.limited_until ? (
                  <span className="text-warning">épuisé → {formatClock(a.limited_until)}</span>
                ) : worst >= 0 ? (
                  <span className={`tabular-nums ${worst >= 0.85 ? 'text-warning' : ''}`}>{Math.round(worst * 100)} %</span>
                ) : null}
              </span>
            )
          })}
        </span>
      )}
    </section>
  )
}

/* ---------- Liste des projets ---------- */

function loopDotColor(l: AutoLoop): string {
  if (l.state === 'running') return (l.agents ?? []).some(a => a.status === 'working') ? 'var(--success)' : 'var(--warning)'
  if (l.state === 'budget') return 'var(--warning)'
  return 'var(--border)'
}

function ProjectItem({
  name,
  loops,
  active,
  busy,
  onClick,
  onToggle,
}: {
  name: string
  loops: AutoLoop[]
  active: boolean
  busy: boolean
  onClick: () => void
  onToggle: (on: boolean) => void
}) {
  const tasks = loops.flatMap(l => l.tasks ?? [])
  const todo = tasks.filter(t => t.state === 'lead').length
  const toMerge = tasks.filter(t => t.state === 'ready').length
  const working = loops.flatMap(l => l.agents ?? []).filter(a => a.status === 'working').length
  const on = loops.some(isOn)
  return (
    <div
      role="button"
      tabIndex={0}
      onClick={onClick}
      onKeyDown={e => (e.key === 'Enter' || e.key === ' ') && (e.preventDefault(), onClick())}
      aria-current={active ? 'true' : undefined}
      className={`ui-focus-ring flex min-w-[210px] shrink-0 cursor-pointer flex-col gap-1.5 rounded-xl border px-3 py-2.5 transition-colors md:min-w-0 ${
        active ? 'border-primary/50 bg-primary/[0.08]' : 'border-border/70 bg-card/50 hover:border-border hover:bg-card'
      }`}
    >
      <span className="flex items-center justify-between gap-2">
        <span className="flex min-w-0 items-center gap-1.5 text-[13px] font-semibold text-foreground">
          <FolderGit2 size={14} className={active ? 'text-primary' : 'text-muted-foreground'} />
          <span className="truncate">{name}</span>
        </span>
        <Switch size="sm" on={on} disabled={busy} onChange={onToggle} label={on ? `Arrêter les agents de ${name}` : `Lancer les agents de ${name}`} />
      </span>
      <span className="flex items-center gap-1" aria-hidden="true">
        {loops.map(l => (
          <span key={l.id} className={`h-1.5 w-3 rounded-full ${l.state === 'running' ? 'autoloop-pulse' : ''}`} style={{ background: loopDotColor(l) }} />
        ))}
      </span>
      <span className="flex flex-wrap gap-x-2 text-[11px]">
        {todo > 0 && <span className="text-warning">{todo} à décider</span>}
        {toMerge > 0 && <span className="text-success">{toMerge} à fusionner</span>}
        <span className="text-muted-foreground">{working > 0 ? `${working} agent${working > 1 ? 's' : ''} au travail` : on ? 'en attente' : 'à l’arrêt'}</span>
      </span>
    </div>
  )
}

/* ---------- Projet ---------- */

type LoopAction = 'start' | 'stop' | 'merge-all' | 'delete'

function ProjectPanel({
  name,
  path,
  loops,
  position,
  meta,
  busy,
  onPrev,
  onNext,
  onToggleProject,
  onNew,
  onLoop,
  onAgent,
  onAddAgent,
  onConfigureAgent,
  onTask,
  onOpenTask,
  onOpenLoop,
  onPlan,
}: {
  name: string
  path: string
  loops: AutoLoop[]
  position: string
  meta: LoopsMeta | null
  busy: Pending
  onPrev: () => void
  onNext: () => void
  onToggleProject: (on: boolean) => void
  onNew: () => void
  onLoop: (id: string, action: LoopAction) => void
  onAgent: (l: AutoLoop, a: AgentView, action: 'pause' | 'resume' | 'remove') => void
  onAddAgent: (l: AutoLoop, input: AgentInput) => void
  onConfigureAgent: (l: AutoLoop, a: AgentView, config: { model: string; effort: string }) => void
  onTask: (l: AutoLoop, t: Task, action: TaskAction, note?: string) => void
  onOpenTask: (l: AutoLoop, t: Task) => void
  onOpenLoop: (id: string) => void
  onPlan: (id: string, action: 'accept' | 'revise', note?: string) => void
}) {
  const [showRejected, setShowRejected] = useState(false)
  const [showMerged, setShowMerged] = useState(false)
  const on = loops.some(isOn)
  const items = loops.flatMap(l => (l.tasks ?? []).map(t => ({ l, t })))
  const byImportance = (a: { t: Task }, b: { t: Task }) => b.t.importance - a.t.importance || a.t.number - b.t.number
  const leads = items.filter(x => x.t.state === 'lead').sort(byImportance)
  const approved = items.filter(x => x.t.state === 'approved').sort(byImportance)
  const doing = items.filter(x => x.t.state === 'coding' || x.t.state === 'reviewing').sort(byImportance)
  const done = items.filter(x => x.t.state === 'ready' || x.t.state === 'failed').sort((a, b) => a.t.number - b.t.number)
  const merged = items.filter(x => x.t.state === 'merged')
  const closed = items.filter(x => x.t.state === 'rejected' || x.t.state === 'dropped')
  // A task a reviewer refused is "ready" for the user to decide: it stays out of the
  // lot, with the steps built on it. The server applies the same rule.
  const inLot = (t: Task) => t.state === 'ready' && !t.disputed && !t.held_by
  const readyLoops = loops.filter(l => (l.tasks ?? []).some(inLot))
  const readyCount = items.filter(x => inLot(x.t)).length
  const heldCount = items.filter(x => x.t.state === 'ready' && !inLot(x.t)).length
  const bases = [...new Set(loops.map(l => l.base))].join(', ')

  const actionOf = (l: AutoLoop, t: Task) => (l.agents ?? []).find(a => a.action?.task_id === t.id)

  return (
    <section aria-label={`Projet ${name}`} className="flex min-h-0 min-w-0 flex-1 flex-col gap-3 rounded-xl border border-border/70 bg-card/25 p-3">
      <header className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex min-w-0 items-center gap-2">
          <button type="button" onClick={onPrev} aria-label="Projet précédent" className="ui-focus-ring rounded-md p-1 text-muted-foreground hover:bg-secondary hover:text-foreground">
            <ChevronDown size={16} className="rotate-90" />
          </button>
          <div className="min-w-0">
            <h2 className="flex items-center gap-2 text-base font-semibold text-foreground">
              <FolderGit2 size={16} className="text-primary" />
              {name}
              <span className="font-mono text-[11px] font-normal text-muted-foreground">{position}</span>
            </h2>
            <p className="truncate text-[11px] text-muted-foreground">
              <span className="font-mono">{path}</span> · fusion dans {bases}
            </p>
          </div>
          <button type="button" onClick={onNext} aria-label="Projet suivant" className="ui-focus-ring rounded-md p-1 text-muted-foreground hover:bg-secondary hover:text-foreground">
            <ChevronDown size={16} className="-rotate-90" />
          </button>
        </div>
        <div className="flex items-center gap-3">
          <span className="flex items-center gap-2 rounded-lg border border-border/80 bg-background/50 py-1.5 pl-3 pr-2 text-xs">
            <span className={on ? 'font-medium text-success' : 'text-muted-foreground'}>{on ? 'Agents en marche' : 'Agents à l’arrêt'}</span>
            <Switch on={on} disabled={busy.is(`project-${path}`)} onChange={onToggleProject} label={on ? `Arrêter tous les agents de ${name}` : `Lancer les agents de ${name}`} />
          </span>
          <Button size="sm" variant="secondary" leadingIcon={<Plus size={13} />} onClick={onNew}>
            Boucle
          </Button>
        </div>
      </header>

      <div className="shrink-0 rounded-lg border border-border/70 bg-background/40">
        {loops.map(l => (
          <LoopRow key={l.id} loop={l} meta={meta} busy={busy} onLoop={onLoop} onAgent={onAgent} onAddAgent={onAddAgent} onConfigureAgent={onConfigureAgent} onOpen={() => onOpenLoop(l.id)} />
        ))}
      </div>

      {loops
        .filter(l => l.mode === 'build' && (l.plan_status === 'drafting' || l.plan_status === 'proposed'))
        .map(l => (
          <PlanBanner key={l.id} loop={l} busy={busy.is(`plan-${l.id}`)} onPlan={onPlan} />
        ))}

      <div className="grid min-h-0 flex-1 auto-cols-[minmax(min(270px,82vw),1fr)] grid-flow-col gap-3 overflow-x-auto">
        <Column
          title="À décider"
          hint="Rien n’est codé sans feu vert"
          count={leads.length}
          accent
          footer={
            closed.length > 0 && (
              <Fold open={showRejected} onToggle={() => setShowRejected(s => !s)} label={`${closed.length} refusée${closed.length > 1 ? 's' : ''} ou abandonnée${closed.length > 1 ? 's' : ''}`}>
                {closed.map(({ l, t }) => (
                  <MiniRow key={t.id} task={t} onOpen={() => onOpenTask(l, t)} />
                ))}
              </Fold>
            )
          }
        >
          {leads.length === 0 && <Empty>Aucune piste en attente.</Empty>}
          {leads.map(({ l, t }) => (
            <TaskCard key={t.id} loop={l} task={t} busy={busy} onTask={onTask} onOpen={() => onOpenTask(l, t)} />
          ))}
        </Column>

        <Column title="Acceptées" hint="Codées par priorité, dès qu’un agent est libre" count={approved.length}>
          {approved.length === 0 && <Empty>Vide</Empty>}
          {approved.map(({ l, t }, i) => (
            <TaskCard key={t.id} loop={l} task={t} position={i + 1} busy={busy} onTask={onTask} onOpen={() => onOpenTask(l, t)} />
          ))}
        </Column>

        <Column title="En cours" hint="Codées, contrôlées, puis relues par une autre IA" count={doing.length}>
          {doing.length === 0 && <Empty>Rien en cours.</Empty>}
          {doing.map(({ l, t }) => (
            <TaskCard key={t.id} loop={l} task={t} agent={actionOf(l, t)} busy={busy} onTask={onTask} onOpen={() => onOpenTask(l, t)} />
          ))}
        </Column>

        <Column
          title="Faites"
          hint="La fusion est vérifiée avant application."
          count={done.length}
          action={
            readyCount > 1 ? (
              <Button
                size="sm"
                variant="primary"
                className="whitespace-nowrap"
                title={
                  (readyLoops.length > 1 ? 'Un lot vérifié par boucle. Les lots sont appliqués successivement.' : 'Toutes les tâches de cette boucle sont vérifiées ensemble.') +
                  (heldCount > 0 ? ` ${heldCount} tâche${heldCount > 1 ? 's' : ''} contestée${heldCount > 1 ? 's' : ''} par un relecteur, ou construite${heldCount > 1 ? 's' : ''} dessus, reste${heldCount > 1 ? 'nt' : ''} à décider une par une.` : '')
                }
                leadingIcon={<GitMerge size={13} />}
                disabled={busy.endsWith('merge-all')}
                onClick={() => readyLoops.forEach(l => onLoop(l.id, 'merge-all'))}
              >
                Tout fusionner ({readyCount})
              </Button>
            ) : null
          }
          footer={
            merged.length > 0 && (
              <Fold open={showMerged} onToggle={() => setShowMerged(s => !s)} label={`${merged.length} fusionnée${merged.length > 1 ? 's' : ''}`}>
                {merged.map(({ l, t }) => (
                  <MiniRow key={t.id} task={t} onOpen={() => onOpenTask(l, t)} />
                ))}
              </Fold>
            )
          }
        >
          {done.length === 0 && <Empty>Vide</Empty>}
          {done.map(({ l, t }) => (
            <TaskCard key={t.id} loop={l} task={t} busy={busy} onTask={onTask} onOpen={() => onOpenTask(l, t)} />
          ))}
        </Column>
      </div>
    </section>
  )
}

function loopPhrase(l: AutoLoop): string {
  const working = (l.agents ?? []).filter(a => a.status === 'working').length
  switch (l.state) {
    case 'running':
      if (l.state_note) return l.state_note.charAt(0).toUpperCase() + l.state_note.slice(1)
      return working > 0 ? `${working} agent${working > 1 ? 's' : ''} au travail` : l.checking ? 'Atlas lance le contrôle' : 'Prépare la suite'
    case 'budget':
      return 'Budget du jour atteint : reprise demain'
    case 'finished':
      return 'Terminée : plus rien à trouver'
    default:
      return 'Arrêtée'
  }
}

function usePopoverDismiss(open: boolean, ref: React.RefObject<HTMLElement | null>, onClose: () => void) {
  useEffect(() => {
    if (!open) return
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose()
    }
    const onDown = (e: MouseEvent) => {
      if (ref.current && !ref.current.contains(e.target as Node)) onClose()
    }
    window.addEventListener('keydown', onKey)
    document.addEventListener('mousedown', onDown)
    return () => {
      window.removeEventListener('keydown', onKey)
      document.removeEventListener('mousedown', onDown)
    }
  }, [open, ref, onClose])
}

function LoopRow({
  loop,
  meta,
  busy,
  onLoop,
  onAgent,
  onAddAgent,
  onConfigureAgent,
  onOpen,
}: {
  loop: AutoLoop
  meta: LoopsMeta | null
  busy: Pending
  onLoop: (id: string, action: LoopAction) => void
  onAgent: (l: AutoLoop, a: AgentView, action: 'pause' | 'resume' | 'remove') => void
  onAddAgent: (l: AutoLoop, input: AgentInput) => void
  onConfigureAgent: (l: AutoLoop, a: AgentView, config: { model: string; effort: string }) => void
  onOpen: () => void
}) {
  const [adding, setAdding] = useState(false)
  const [confirmDelete, setConfirmDelete] = useState(false)
  const [selectedFreeKey, setSelectedFreeKey] = useState('')
  const [newModel, setNewModel] = useState('')
  const [newEffort, setNewEffort] = useState('')
  const addWrapRef = useRef<HTMLSpanElement>(null)
  const closeAdding = useCallback(() => setAdding(false), [])
  usePopoverDismiss(adding, addWrapRef, closeAdding)

  const on = isOn(loop)
  const agents = loop.agents ?? []
  const free: { cli: CLI; person: string }[] = []
  for (const cli of ['claude', 'codex', 'agy'] as CLI[]) {
    for (const p of meta?.accounts[cli] ?? []) {
      const person = p.person?.trim() || ''
      if (p.connected === false || agents.some(a => a.cli === cli && (a.person ?? '') === person) || free.some(f => f.cli === cli && f.person === person)) continue
      free.push({ cli, person })
    }
  }
  const chosenFree = free.find(f => `${f.cli}:${f.person}` === selectedFreeKey) ?? free[0]

  return (
    <div className="space-y-1.5 border-b border-border/50 px-3 py-2 last:border-b-0">
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
        <Switch size="sm" on={on} disabled={busy.is(`loop-${loop.id}-start`) || busy.is(`loop-${loop.id}-stop`)} onChange={v => onLoop(loop.id, v ? 'start' : 'stop')} label={on ? `Arrêter ${loop.name}` : `Lancer ${loop.name}`} />
        <Dot color={loopDotColor(loop)} pulse={loop.state === 'running'} />
        <div className="min-w-0 flex-1 basis-[260px]">
          <div className="flex items-baseline gap-2 text-xs">
            <span className="shrink-0 font-medium text-foreground">{loop.name}</span>
            <span className="min-w-0 truncate text-muted-foreground" title={loop.objective}>
              {loop.objective}
            </span>
          </div>
        </div>
        <span className={`min-w-0 truncate text-[11px] ${loop.state_note === 'attend tes choix' ? 'text-warning' : 'text-muted-foreground'}`}>{loopPhrase(loop)}</span>
        <span className="shrink-0 font-mono text-[10px] tabular-nums text-muted-foreground" title={`Tokens pondérés aujourd’hui · ${loop.spent.actions} actions, dont ${loop.spent.resumed} en session reprise`}>
          {formatTokens(loop.spent_today)}
          {loop.daily_budget ? ` / ${formatTokens(loop.daily_budget)}` : ''}
        </span>
        {confirmDelete ? (
          <span className="flex items-center gap-1">
            <Button size="sm" variant="destructive" onClick={() => onLoop(loop.id, 'delete')}>
              Supprimer la boucle
            </Button>
            <Button size="sm" variant="ghost" onClick={() => setConfirmDelete(false)}>
              Annuler
            </Button>
          </span>
        ) : (
          <button type="button" onClick={onOpen} aria-label={`Détails de ${loop.name}`} title="Activité, consommation, notes et réglages" className="ui-focus-ring rounded-md p-1 text-muted-foreground hover:bg-secondary hover:text-foreground">
            <SlidersHorizontal size={13} />
          </button>
        )}
        {!confirmDelete && (
          <button type="button" onClick={() => setConfirmDelete(true)} aria-label={`Supprimer ${loop.name}`} title="Supprimer la boucle" className="ui-focus-ring rounded-md p-1 text-muted-foreground hover:bg-destructive/15 hover:text-destructive">
            <Trash2 size={13} />
          </button>
        )}
      </div>
      <div className="flex flex-wrap items-center gap-1.5 pl-[52px]">
        {agents.map(a => (
          <AgentChip key={a.id} loop={loop} agent={a} busy={busy.is(`agent-${loop.id}-${a.id}`)} canRemove={agents.length > 1} onAgent={onAgent} onConfigureAgent={onConfigureAgent} />
        ))}
        {free.length > 0 && (
          <span ref={addWrapRef} className="relative">
            <button
              type="button"
              onClick={() => {
                setAdding(v => {
                  const next = !v
                  if (next && free[0]) {
                    setSelectedFreeKey(`${free[0].cli}:${free[0].person}`)
                    setNewModel('')
                    setNewEffort('')
                  }
                  return next
                })
              }}
              aria-expanded={adding}
              className="ui-focus-ring inline-flex items-center gap-1 rounded-full border border-dashed border-border px-2 py-0.5 text-[11px] text-muted-foreground hover:border-primary/50 hover:text-foreground"
            >
              <Plus size={11} />
              Agent
            </button>
            {adding && chosenFree && (
              <div role="dialog" aria-label={`Ajouter un agent sur ${loop.name}`} className="absolute left-0 top-full z-20 mt-1 flex w-80 max-w-[calc(100vw-2rem)] flex-col gap-2 rounded-lg border border-border bg-popover p-2.5 shadow-lg">
                <div className="text-[11px] font-medium text-foreground">Ajouter un agent sur « {loop.name} »</div>
                <select
                  aria-label="Compte à ajouter"
                  value={`${chosenFree.cli}:${chosenFree.person}`}
                  onChange={e => {
                    setSelectedFreeKey(e.target.value)
                    setNewModel('')
                    setNewEffort('')
                  }}
                  className="w-full rounded-md border border-border bg-input px-2 py-1 text-xs text-foreground outline-none focus:border-primary"
                >
                  {free.map(f => (
                    <option key={`${f.cli}:${f.person}`} value={`${f.cli}:${f.person}`}>
                      {CLI_LABEL[f.cli]}
                      {f.person ? ` · ${f.person}` : ''}
                    </option>
                  ))}
                </select>
                <AgentModelPicker
                  cli={chosenFree.cli}
                  person={chosenFree.person}
                  agentLabelText={`${CLI_LABEL[chosenFree.cli]}${chosenFree.person ? ` · ${chosenFree.person}` : ''}`}
                  model={newModel}
                  effort={newEffort}
                  onChange={next => {
                    setNewModel(next.model)
                    setNewEffort(next.effort)
                  }}
                />
                <div className="flex justify-end gap-1.5 pt-0.5">
                  <Button size="sm" variant="ghost" onClick={() => setAdding(false)}>
                    Annuler
                  </Button>
                  <Button
                    size="sm"
                    variant="primary"
                    disabled={busy.is(`add-${loop.id}`)}
                    onClick={() => {
                      setAdding(false)
                      onAddAgent(loop, {
                        cli: chosenFree.cli,
                        ...(chosenFree.person ? { person: chosenFree.person } : {}),
                        ...(newModel ? { model: newModel } : {}),
                        ...(newEffort ? { effort: newEffort } : {}),
                      })
                    }}
                  >
                    Ajouter
                  </Button>
                </div>
              </div>
            )}
          </span>
        )}
      </div>
    </div>
  )
}

function agentPhrase(loop: AutoLoop, a: AgentView): string {
  if (a.status === 'paused') return 'arrêté'
  if (a.status === 'limited') return a.limited_until ? `épuisé → ${formatClock(a.limited_until)}` : 'quota épuisé'
  if (a.status === 'retry') return a.retry_at ? `en erreur, nouvel essai à ${formatClock(a.retry_at)}` : 'en erreur'
  if (a.status !== 'working' || !a.action) return isOn(loop) ? 'attend' : 'arrêté'
  const task = a.action.task_id ? (loop.tasks ?? []).find(t => t.id === a.action?.task_id) : undefined
  if (a.action.kind === 'scout') return `cherche des pistes${a.action.live?.length ? ` · ${a.action.live[a.action.live.length - 1]}` : ''}`
  if (a.action.kind === 'review') return `relit « ${task?.title ?? ''} »`
  return `code « ${task?.title ?? ''} »`
}

function AgentChip({
  loop,
  agent,
  busy,
  canRemove,
  onAgent,
  onConfigureAgent,
}: {
  loop: AutoLoop
  agent: AgentView
  busy: boolean
  canRemove: boolean
  onAgent: (l: AutoLoop, a: AgentView, action: 'pause' | 'resume' | 'remove') => void
  onConfigureAgent: (l: AutoLoop, a: AgentView, config: { model: string; effort: string }) => void
}) {
  const working = agent.status === 'working'
  const [editing, setEditing] = useState(false)
  const [draftModel, setDraftModel] = useState(agent.model ?? '')
  const [draftEffort, setDraftEffort] = useState(agent.effort ?? '')
  const wrapRef = useRef<HTMLSpanElement>(null)
  const closeEditing = useCallback(() => setEditing(false), [])
  usePopoverDismiss(editing, wrapRef, closeEditing)

  const badge = formatAgentModelBadge(agent.cli, agent.model, agent.effort)

  return (
    <span ref={wrapRef} className="relative inline-flex max-w-full">
      <span className={`inline-flex max-w-full items-center gap-1.5 rounded-full border py-0.5 pl-2 pr-0.5 text-[11px] ${working ? 'border-success/35 bg-success/[0.06]' : 'border-border/80 bg-card/50'}`}>
        <Dot color={CLI_COLOR[agent.cli]} className="h-1.5 w-1.5" />
        <span className="shrink-0 text-foreground">{agentLabel(agent)}</span>
        {badge && (
          <span className="shrink-0 rounded bg-secondary/80 px-1.5 py-px font-mono text-[10px] text-foreground/85" title="Modèle et effort configurés">
            {badge}
          </span>
        )}
        {agent.home_person && <span className="shrink-0 text-[10px] text-primary" title="Son compte était épuisé : la conversation a suivi">relais de {agent.home_person}</span>}
        <span className="min-w-0 max-w-[260px] truncate text-muted-foreground">{agentPhrase(loop, agent)}</span>
        <button
          type="button"
          disabled={busy}
          onClick={() => {
            setEditing(v => {
              const next = !v
              if (next) {
                setDraftModel(agent.model ?? '')
                setDraftEffort(agent.effort ?? '')
              }
              return next
            })
          }}
          aria-expanded={editing}
          aria-label={`Configurer le modèle et l’effort de ${agentLabel(agent)}`}
          title="Modèle et effort"
          className="ui-focus-ring flex h-5 w-5 shrink-0 items-center justify-center rounded-full text-muted-foreground hover:bg-secondary hover:text-foreground"
        >
          <SlidersHorizontal size={11} />
        </button>
        <button
          type="button"
          disabled={busy}
          onClick={() => onAgent(loop, agent, agent.paused ? 'resume' : 'pause')}
          aria-label={agent.paused ? `Relancer ${agentLabel(agent)}` : `Arrêter ${agentLabel(agent)}`}
          title={agent.paused ? 'Relancer cet agent' : 'Arrêter cet agent'}
          className={`ui-focus-ring flex h-5 w-5 shrink-0 items-center justify-center rounded-full ${agent.paused ? 'text-success hover:bg-success/15' : 'text-muted-foreground hover:bg-destructive/15 hover:text-destructive'}`}
        >
          {agent.paused ? <Play size={11} /> : <Pause size={11} />}
        </button>
        {canRemove && (
          <button
            type="button"
            disabled={busy}
            onClick={() => onAgent(loop, agent, 'remove')}
            aria-label={`Retirer ${agentLabel(agent)} de la boucle`}
            title="Retirer cet agent de la boucle"
            className="ui-focus-ring flex h-5 w-5 shrink-0 items-center justify-center rounded-full text-muted-foreground hover:bg-secondary hover:text-foreground"
          >
            <X size={11} />
          </button>
        )}
      </span>
      {editing && (
        <div role="dialog" aria-label={`Modèle et effort de ${agentLabel(agent)}`} className="absolute left-0 top-full z-20 mt-1 flex w-80 max-w-[calc(100vw-2rem)] flex-col gap-2 rounded-lg border border-border bg-popover p-2.5 shadow-lg">
          <div className="flex items-center justify-between gap-2">
            <span className="text-[11px] font-medium text-foreground">{agentLabel(agent)}</span>
            {working && <span className="text-[10px] text-muted-foreground">Action en cours : appliqué dès la prochaine étape.</span>}
          </div>
          <AgentModelPicker
            cli={agent.cli}
            person={agent.person ?? ''}
            agentLabelText={agentLabel(agent)}
            model={draftModel}
            effort={draftEffort}
            onChange={next => {
              setDraftModel(next.model)
              setDraftEffort(next.effort)
            }}
          />
          <div className="flex justify-end gap-1.5 pt-0.5">
            <Button size="sm" variant="ghost" onClick={() => setEditing(false)}>
              Annuler
            </Button>
            <Button
              size="sm"
              variant="primary"
              disabled={busy}
              onClick={() => {
                setEditing(false)
                onConfigureAgent(loop, agent, { model: draftModel, effort: draftEffort })
              }}
            >
              Appliquer
            </Button>
          </div>
        </div>
      )}
    </span>
  )
}

/* ---------- Kanban ---------- */

function Column({
  title,
  hint,
  count,
  accent,
  action,
  footer,
  children,
}: {
  title: string
  hint: string
  count: number
  accent?: boolean
  action?: ReactNode
  footer?: ReactNode
  children: ReactNode
}) {
  return (
    <div role="region" aria-label={title} className="flex min-h-0 flex-col rounded-xl bg-background/40 p-2">
      <div className="flex items-start justify-between gap-2 px-1.5 pb-2 pt-1">
        <div>
          <h3 className={`text-sm font-semibold ${accent && count ? 'text-warning' : 'text-foreground'}`}>
            {title} <span className="ml-1 font-mono text-xs tabular-nums text-muted-foreground">{count}</span>
          </h3>
          <p className="text-[11px] text-muted-foreground">{hint}</p>
        </div>
        {action}
      </div>
      <div className="min-h-0 flex-1 space-y-2 overflow-y-auto">
        {children}
        {footer}
      </div>
    </div>
  )
}

function Fold({ open, onToggle, label, children }: { open: boolean; onToggle: () => void; label: string; children: ReactNode }) {
  return (
    <div className="pt-1">
      <button type="button" onClick={onToggle} aria-expanded={open} className="ui-focus-ring flex w-full items-center gap-1.5 rounded-md px-1.5 py-1 text-left text-[11px] text-muted-foreground hover:text-foreground">
        <ChevronDown size={13} className={`transition-transform ${open ? 'rotate-180' : ''}`} />
        {label}
      </button>
      {open && <div className="space-y-1 pt-1">{children}</div>}
    </div>
  )
}

function MiniRow({ task, onOpen }: { task: Task; onOpen: () => void }) {
  return (
    <button type="button" onClick={onOpen} className="ui-focus-ring flex w-full items-center gap-2 rounded-md px-2 py-1 text-left text-[11px] text-muted-foreground hover:bg-secondary hover:text-foreground">
      {task.state === 'merged' ? <GitMerge size={12} className="shrink-0 text-success" /> : <X size={12} className="shrink-0" />}
      <span className="min-w-0 flex-1 truncate">{task.title}</span>
      {task.reject_reason && <span className="max-w-[40%] truncate italic">{task.reject_reason}</span>}
    </button>
  )
}

function TaskCard({
  loop,
  task,
  agent,
  position,
  busy,
  onTask,
  onOpen,
}: {
  loop: AutoLoop
  task: Task
  agent?: AgentView
  position?: number
  busy: Pending
  onTask: (l: AutoLoop, t: Task, action: TaskAction, note?: string) => void
  onOpen: () => void
}) {
  const reviews = (task.reviews ?? []).filter(r => r.round === (task.version ?? 0))
  const spent = weighted(task.spent)
  const isBusy = busy.startsWith(`task-${task.id}`)
  const stop = (fn: () => void) => (e: React.MouseEvent) => {
    e.stopPropagation()
    fn()
  }
  return (
    <article
      role="button"
      tabIndex={0}
      onClick={onOpen}
      onKeyDown={e => (e.key === 'Enter' || e.key === ' ') && e.target === e.currentTarget && (e.preventDefault(), onOpen())}
      data-tone={task.state === 'failed' ? 'error' : undefined}
      className="atlas-surface atlas-card-interactive ui-focus-ring cursor-pointer space-y-2 p-3"
      data-testid={`autoloop-task-${task.number}`}
    >
      <div className="flex items-center justify-between gap-2">
        <span className="flex min-w-0 items-center gap-1.5">
          <StateMark state={task.state} />
          <KindBadge kind={task.kind} />
          {task.order ? <span className="text-[10px] text-muted-foreground">étape {task.order}</span> : null}
        </span>
        <span className="flex items-center gap-1.5">
          {position !== undefined && <span className="text-[10px] text-muted-foreground">n° {position}</span>}
          {task.auto_approved && <span className="text-[10px] text-muted-foreground" title="Partie seule : priorité 1 confirmée par deux IA ou par le contrôle d’Atlas">auto</span>}
          <PriorityBadge importance={task.importance} why={task.importance_why} />
        </span>
      </div>
      <h4 className="text-[13px] font-semibold leading-snug text-foreground">{task.title}</h4>

      {task.state === 'lead' && (
        <div className="space-y-1 text-[11px] leading-snug">
          <p className="line-clamp-2 text-muted-foreground">{task.problem}</p>
          {task.change && (
            <p className="line-clamp-2 text-foreground/85">
              <span className="text-muted-foreground">→ </span>
              {task.change}
            </p>
          )}
          <OutsideNote task={task} />
        </div>
      )}
      {task.experiment?.outcome === 'gain' && <p className="text-xs text-success">Gain démontré sur le scénario</p>}
      {task.experiment?.outcome === 'no_gain' && <p className="text-xs text-warning">Le scénario échoue encore</p>}
      {(task.delivery?.check?.passed === false || task.delivery?.objective?.passed === false || task.delivery?.metrics?.some(m => !m.ok || m.goal_met === false)) && (
        <p className="text-xs text-destructive">Le dernier essai de fusion a échoué</p>
      )}
      {task.state === 'approved' && task.note && <p className="line-clamp-2 text-[11px] text-primary">{task.note}</p>}
      {task.state === 'coding' && agent?.action && (
        <>
          <LiveLine action={agent.action} />
          <ContextBar agent={agentLabel(agent)} model={agent.model} started={agent.action.started} context={agent.context} spent={weighted(task.spent)} />
        </>
      )}
      {task.state === 'reviewing' && (
        <p className="text-[11px] text-muted-foreground">
          {agent?.action?.kind === 'review' ? `${FAMILY_LABEL[agent.family] ?? agentLabel(agent)} relit le changement…` : 'Attend une relecture par une autre famille d’IA.'}
        </p>
      )}
      {(task.state === 'ready' || task.state === 'failed' || task.state === 'reviewing') && (
        <div className="space-y-1 text-[11px]">
          <div className="flex flex-wrap items-center gap-1.5">
            <VerdictPill verdict={task.verdict} />
            {(task.restored_tests ?? []).length > 0 && (
              <span className="inline-flex h-5 items-center rounded-full border border-warning/40 bg-warning/10 px-1.5 text-[10px] text-warning" title={`Atlas a remis : ${(task.restored_tests ?? []).join(', ')}`}>
                tests remis par Atlas
              </span>
            )}
            {(task.metrics ?? []).map(mr => (
              <span key={mr.name} className={`text-[10px] tabular-nums ${mr.ok ? 'text-success' : 'text-destructive'}`} title={`${mr.name} : ${mr.base} → ${mr.value}`}>
{mr.name} {mr.absolute ? `${mr.base} → ${mr.value}` : metricChange(mr.change)}
              </span>
            ))}
          </div>
          {task.last_check && (
            <p className={`flex items-center gap-1.5 ${task.last_check.passed ? 'text-success' : task.base_red ? 'text-warning' : 'text-destructive'}`}>
              {task.last_check.passed ? <ShieldCheck size={13} /> : <XCircle size={13} />}
              <span className="truncate font-mono">{task.last_check.command}</span>
              <span className="shrink-0">{task.last_check.passed ? 'vert' : task.base_red ? `déjà rouge sur ${loop.base}` : 'échoué'}</span>
            </p>
          )}
          {reviews.map((r, i) => (
            <p key={i} className={`flex items-center gap-1.5 ${r.approve ? 'text-success' : 'text-warning'}`}>
              {r.approve ? <Check size={12} /> : <RotateCcw size={12} />}
              {FAMILY_LABEL[r.family] ?? r.family} {r.approve ? 'approuve' : 'n’est pas d’accord'}
            </p>
          ))}
          {task.state === 'ready' && task.disputed && (
            <p role="note" className="rounded-md border border-warning/40 bg-warning/10 px-1.5 py-1 text-warning">
              Refusée en relecture : à toi de décider. Elle n’est pas dans « Tout fusionner ».
            </p>
          )}
          {task.state === 'ready' && !!task.held_by && (
            <p role="note" className="rounded-md border border-warning/40 bg-warning/10 px-1.5 py-1 text-warning">
              Construite sur la tâche #{task.held_by}, refusée en relecture : décide d’abord celle-ci.
            </p>
          )}
        </div>
      )}

      <div className="flex flex-wrap items-center justify-between gap-x-2 gap-y-1 text-[10px] text-muted-foreground">
        <span className="min-w-0 truncate">
          {loop.name}
          {spent > 0 ? ` · ${formatTokens(spent)} tokens` : ''}
          {task.diff_stat && task.state !== 'lead' ? ` · ${task.diff_stat.replace(/ files? changed/, ' fichier(s)').replace(/ insertions?\(\+\)/, ' +').replace(/ deletions?\(-\)/, ' −')}` : ''}
        </span>
        {task.state === 'lead' && <SeenBy families={task.seen_by ?? []} />}
      </div>

      {task.state === 'lead' && task.order ? (
        <p className="border-t border-border/60 pt-2 text-[10px] text-muted-foreground">Étape du plan : accepte le plan en entier, ou demande une révision.</p>
      ) : null}
      {task.state === 'lead' && !task.order && (
        <div className="flex justify-end gap-1.5 border-t border-border/60 pt-2">
          <Button size="sm" variant="ghost" disabled={isBusy} onClick={stop(() => onTask(loop, task, 'reject'))} leadingIcon={<X size={13} />}>
            Refuser
          </Button>
          {!task.outside_all && (
            <Button size="sm" variant="primary" disabled={isBusy} onClick={stop(() => onTask(loop, task, 'approve'))} leadingIcon={<Check size={13} />}>
              Feu vert
            </Button>
          )}
        </div>
      )}
      {task.state === 'ready' && (
        <div className="flex justify-end border-t border-border/60 pt-2">
          <Button size="sm" variant="secondary" disabled={isBusy} onClick={stop(() => onTask(loop, task, 'merge'))} leadingIcon={<GitMerge size={13} />}>
            Fusionner
          </Button>
        </div>
      )}
      {task.state === 'failed' && !task.outside_all && (
        <div className="flex justify-end border-t border-border/60 pt-2">
          <Button size="sm" variant="secondary" disabled={isBusy} onClick={stop(() => onTask(loop, task, 'retry'))} leadingIcon={<RotateCcw size={13} />}>
            Recoder
          </Button>
        </div>
      )}
    </article>
  )
}

function PlanBanner({ loop, busy, onPlan }: { loop: AutoLoop; busy: boolean; onPlan: (id: string, action: 'accept' | 'revise', note?: string) => void }) {
  const [note, setNote] = useState('')
  const steps = (loop.tasks ?? []).filter(t => t.order && t.state === 'lead').sort((a, b) => (a.order ?? 0) - (b.order ?? 0))
  if (loop.plan_status === 'drafting') {
    return (
      <div className="flex shrink-0 items-center gap-2 rounded-lg border border-primary/30 bg-primary/[0.06] px-3 py-2 text-xs text-foreground">
        <ListOrdered size={14} className="autoloop-pulse shrink-0 text-primary" />
        <span>
          <strong>{loop.name}</strong> : {loop.plan_note ? 'le planificateur revoit le plan' : 'le planificateur prépare le plan'}…
        </span>
      </div>
    )
  }
  return (
    <section aria-label={`Plan de ${loop.name}`} className="shrink-0 space-y-2 rounded-lg border border-warning/40 bg-warning/[0.06] px-3 py-2.5 text-xs">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h3 className="flex items-center gap-1.5 font-semibold text-foreground">
          <ListOrdered size={14} className="text-warning" />
          Plan proposé pour « {loop.name} » · {steps.length} étape{steps.length > 1 ? 's' : ''}
        </h3>
        <Button size="sm" variant="primary" loading={busy} onClick={() => onPlan(loop.id, 'accept')} leadingIcon={<Check size={13} />}>
          Accepter le plan
        </Button>
      </div>
      {loop.plan_summary && <p className="text-foreground/90">{loop.plan_summary}</p>}
      <ol className="space-y-0.5 pl-1">
        {steps.map(t => (
          <li key={t.id} className="flex gap-2 text-foreground/90">
            <span className="w-4 shrink-0 text-right font-mono text-muted-foreground">{t.order}.</span>
            <span className="min-w-0">{t.title}</span>
            <PriorityBadge importance={t.importance} />
          </li>
        ))}
      </ol>
      <form
        className="flex gap-2"
        onSubmit={e => {
          e.preventDefault()
          if (note.trim()) {
            onPlan(loop.id, 'revise', note.trim())
            setNote('')
          }
        }}
      >
        <input
          aria-label="Ce qu’il faut changer dans le plan"
          value={note}
          onChange={e => setNote(e.target.value)}
          placeholder="Ce qu’il faut changer dans le plan…"
          className="min-w-0 flex-1 rounded-lg border border-border bg-input px-3 py-1.5 text-xs text-foreground outline-none placeholder:text-muted-foreground focus:border-primary"
        />
        <Button type="submit" size="sm" variant="secondary" disabled={!note.trim() || busy}>
          Revoir le plan
        </Button>
      </form>
    </section>
  )
}
