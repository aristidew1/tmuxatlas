import { apiFetch } from '../../lib/api'

export type CLI = 'claude' | 'codex' | 'agy'
export type LoopState = 'running' | 'stopped' | 'finished' | 'budget'
export type TaskState =
  | 'lead'
  | 'approved'
  | 'coding'
  | 'reviewing'
  | 'ready'
  | 'failed'
  | 'merged'
  | 'rejected'
  | 'dropped'

export interface Usage {
  input: number
  cache_write: number
  cache_read: number
  output: number
  reasoning?: number
}

export interface Quota {
  window: string
  used: number
  resets_at?: string
  blocked?: boolean
}

export interface ActionRun {
  kind: 'scout' | 'fix' | 'review'
  agent_id: string
  task_id?: string
  started: string
  resumed: boolean
  live: string[] | null
}

export interface AgentView {
  id: string
  cli: CLI
  person?: string
  model?: string
  effort?: string
  paused?: boolean
  family: string
  status: 'working' | 'idle' | 'paused' | 'limited' | 'retry'
  action?: ActionRun
  limited_until?: string
  /** The agent failed and waits until then before its next action. */
  retry_at?: string
  /** Account the agent was created with, when a Claude relay moved it. */
  home_person?: string
  /** Size of the session the current action resumed (tokens). */
  context?: number
  limit_reason?: string
  quotas?: Quota[]
}

export interface Check {
  command: string
  passed: boolean
  output?: string
  duration_ms: number
  at: string
}

export interface Review {
  agent_id: string
  family: string
  approve: boolean
  note?: string
  risks?: string
  same_family?: boolean
  round: number
  at: string
}

export interface Task {
  id: string
  number: number
  kind: string
  title: string
  problem: string
  proof?: string
  change?: string
  files?: string[] | null
  importance: number
  importance_why?: string
  seen_by: string[] | null
  found_by: string
  state: TaskState
  auto_approved?: boolean
  branch?: string
  coded_by?: string
  coder_family?: string
  attempts?: number
  version?: number
  review_rounds?: number
  /** Entries of `files` known to be outside the project (another repository, a host, a sentence). */
  outside?: string[] | null
  /** Nothing of the task is in the project: no agent is sent on it, it is the user's. */
  outside_all?: boolean
  /** Ready, but a reviewer refused this version: the user decides, never « Tout fusionner ». */
  disputed?: boolean
  /** Number of the disputed step this ready task builds on. */
  held_by?: number
  summary?: string
  risks?: string
  tests_run?: string
  prediction?: StrategyDecision
  human_decision?: string
  evaluation?: { expected: string; note?: string; reserved?: boolean; replays?: string[]; command?: string; decisions: StrategyDecision[]; replay?: Task['experiment'] }
  observations?: { outcome: string; note?: string; commit?: string; check?: Check; at: string }[]
  reverts?: string
  experiment_history?: NonNullable<Task['experiment']>[]
  experiment?: {
    command: string
    base: string
    candidate?: string
    before?: Check
    after?: Check
    outcome: string
    message?: string
  }
  delivery?: {
    base: string
    candidate: string
    numbers: number[]
    check?: Check
    objective?: Check
    metrics?: MetricResult[]
  }
  last_check?: Check
  base_red?: boolean
  reviews?: Review[] | null
  note?: string
  needs_sync?: boolean
  interrupted?: boolean
  reject_reason?: string
  diff_stat?: string
  merge_commit?: string
  verdict?: 'verified' | 'refuted' | 'unverified'
  violations?: string[] | null
  restored_tests?: string[] | null
  metrics?: MetricResult[] | null
  order?: number
  parent?: string
  coder_model?: string
  spent: Usage
  created: string
  updated: string
}

export interface StrategyDecision {
  strategy: 'review' | 'double_review'
  action: 'ask' | 'merge' | 'stop' | 'pending'
  proof?: Task['delivery']
  reason: string
  at: string
}

export interface Metric {
  min_gain?: number
  name: string
  command: string
  lower?: boolean
  max_regression?: number
  unit?: string
  samples?: number
}

export interface MetricResult {
  goal_met?: boolean
  name: string
  base: number
  value: number
  change: number
  absolute?: boolean
  unit?: string
  ok: boolean
  error?: string
}

export interface ModelStat {
  role: string
  cli: CLI
  model: string
  actions: number
  failed: number
  weighted: number
  resumed: number
  merged?: number
  rejected?: number
  verified?: number
}

export interface Decision {
  at: string
  kind: string
  text: string
  task?: number
}

export interface Spending {
  total: Usage
  day: string
  day_weighted: number
  actions: number
  resumed: number
}

/** A check nobody typed: found in the project's files or proposed by an agent. */
export interface CheckProposal {
  command?: string
  /** Who proposed it, as shown to the user. */
  by?: string
  /** Found by Atlas in the project's files, not proposed by an agent. */
  detected?: boolean
  /** pending: being tried on the base; adopted: it passed; failed: set aside. */
  status: 'pending' | 'adopted' | 'failed'
  /** End of the output when it failed on the base. */
  output?: string
  head?: string
  at: string
}

export interface AutoLoop {
  id: string
  delivery_mode?: 'manual' | 'shadow' | 'auto'
  delivery_kind?: string
  delivery_strategy?: StrategyDecision['strategy']
  priority?: number
  global_budget?: number
  global_spent?: number
  name: string
  project: string
  project_name: string
  base: string
  objective: string
  expert?: LoopExpert
  objective_check?: string
  check_command?: string
  check_proposal?: CheckProposal
  parallel: number
  max_waiting: number
  auto_start: boolean
  daily_budget?: number
  mode: 'fix' | 'build'
  plan_status?: 'drafting' | 'proposed' | 'accepted'
  plan_summary?: string
  plan_note?: string
  allow_test_edits: boolean
  forbidden: string[] | null
  max_files?: number
  metrics: Metric[] | null
  models: ModelStat[] | null
  state: LoopState
  state_note?: string
  owner_name?: string
  agents: AgentView[] | null
  tasks: Task[] | null
  checking: boolean
  spent: Spending
  spent_today: number
  created: string
  updated: string
}

export interface AgentInput {
  cli: CLI
  person?: string
  model?: string
  effort?: string
}

/** What a loop keeps of the expert it was created with. */
export interface LoopExpert {
  id: string
  name: string
  domain: string
  mission: string
  scouts?: string[]
  review?: string[]
  rule?: string
}

export interface ExpertDomain {
  id: string
  name: string
  /** "vendre": makes the product sellable; "code": about the code itself. */
  group: 'code' | 'vendre'
  hint: string
}

/** A ready-made expert, with the defaults of its domain applied. */
export interface Expert {
  id: string
  domain: string
  name: string
  short: string
  mission: string
  scouts: string[]
  review: string[]
  rule?: string
  mode: 'fix' | 'build'
  needs_goal?: boolean
  forbidden: string[]
  max_files?: number
  auto_start: boolean
  allow_test_edits?: boolean
  max_waiting?: number
  human?: string
  keywords: string[]
}

/** What the caller's loops did with an expert ("" = loops without an expert). */
export interface ExpertStat {
  expert: string
  loops: number
  leads: number
  merged: number
  rejected: number
  failed: number
  /** Tasks a reviewer read; those never refused; those Atlas's check passed. */
  reviewed?: number
  first_pass?: number
  verified?: number
}

export interface ExpertsView {
  domains: ExpertDomain[]
  experts: Expert[]
  stats: ExpertStat[]
}

export interface CreateLoopInput {
  use_project_policy?: boolean
  name?: string
  project: string
  base?: string
  /** May be empty with an expert: the expert's mission is then the objective. */
  objective: string
  /** A check found in the project's files, never tried: adopted only if it passes on the base. */
  check_proposal?: string
  /** Id of a ready-made expert: it fills what the request leaves unset. */
  expert?: string
  objective_check?: string
  check_command?: string
  agents: AgentInput[]
  parallel?: number
  max_waiting?: number
  auto_start?: boolean
  daily_budget?: number
  mode?: 'fix' | 'build'
  allow_test_edits?: boolean
  forbidden?: string[]
  max_files?: number
  metrics?: Metric[]
  start: boolean
}

export type TaskAction = 'replay_evaluation' | 'confirmed' | 'regression' | 'recheck' | 'prepare_revert' | 'evaluation_ask' | 'evaluation_merge' | 'evaluation_stop' | 'approve' | 'reject' | 'merge' | 'rework' | 'retry' | 'restore'

async function parse<T>(res: Response): Promise<T> {
  const data = (await res.json().catch(() => null)) as (T & { error?: string }) | null
  if (!res.ok) throw new Error(data?.error || `Erreur HTTP ${res.status}`)
  return data as T
}

/** Lists are never null for the page, whatever the server sends. */
export function normalize(loop: AutoLoop): AutoLoop {
  return {
    ...loop,
    agents: loop.agents ?? [],
    forbidden: loop.forbidden ?? [],
    metrics: loop.metrics ?? [],
    models: loop.models ?? [],
    mode: loop.mode ?? 'fix',
    tasks: (loop.tasks ?? []).map(t => ({
      ...t,
      seen_by: t.seen_by ?? [],
      files: t.files ?? [],
      reviews: t.reviews ?? [],
      violations: t.violations ?? [],
      restored_tests: t.restored_tests ?? [],
      metrics: t.metrics ?? [],
    })),
  }
}

export interface LoopResponse {
  loop: AutoLoop
  warning?: string
}

async function post(path: string, body: unknown): Promise<LoopResponse> {
  const res = await apiFetch(path, { method: 'POST', body: JSON.stringify(body) })
  const data = await parse<LoopResponse>(res)
  return { ...data, loop: normalize(data.loop) }
}

export async function fetchAutoLoops(signal?: AbortSignal): Promise<AutoLoop[]> {
  const res = await apiFetch('/api/autoloop', { signal, cache: 'no-store' })
  const data = await parse<{ loops?: AutoLoop[] | null }>(res)
  return (data.loops ?? []).map(normalize)
}

export const createLoop = (input: CreateLoopInput) => post('/api/autoloop/create', input)

/** The catalogue of experts. An older server has none: the form then works without. */
export async function fetchExperts(signal?: AbortSignal): Promise<ExpertsView> {
  const res = await apiFetch('/api/autoloop/experts', { signal, cache: 'no-store' })
  const data = await parse<Partial<ExpertsView> | null>(res)
  const domains = Array.isArray(data?.domains) ? data.domains : []
  const known = new Set(domains.map(d => d.id))
  const experts = (Array.isArray(data?.experts) ? data.experts : [])
    .filter(e => known.has(e.domain))
    .map(e => ({ ...e, scouts: e.scouts ?? [], review: e.review ?? [], forbidden: e.forbidden ?? [], keywords: e.keywords ?? [] }))
  return { domains: domains.filter(d => experts.some(e => e.domain === d.id)), experts, stats: Array.isArray(data?.stats) ? data.stats : [] }
}
export const startLoop = (id: string) => post('/api/autoloop/start', { id })
export const stopLoop = (id: string) => post('/api/autoloop/stop', { id })
export const mergeAll = (id: string) => post('/api/autoloop/merge-all', { id })
export const updateLoop = (input: {
  id: string
  delivery_mode?: AutoLoop['delivery_mode']
  delivery_kind?: string
  delivery_strategy?: AutoLoop['delivery_strategy']
  priority?: number
  global_budget?: number
  name?: string
  objective?: string
  objective_check?: string
  check_command?: string
  parallel?: number
  max_waiting?: number
  auto_start?: boolean
  daily_budget?: number
  allow_test_edits?: boolean
  forbidden?: string[]
  max_files?: number
  metrics?: Metric[]
}) => post('/api/autoloop/update', input)

export const planAction = (id: string, action: 'accept' | 'revise', note?: string) =>
  post('/api/autoloop/plan', { id, action, ...(note ? { note } : {}) })

export async function fetchJournal(loopId: string, signal?: AbortSignal): Promise<Decision[]> {
  const res = await apiFetch(`/api/autoloop/journal?loop=${encodeURIComponent(loopId)}`, { signal, cache: 'no-store' })
  const data = await parse<{ decisions?: Decision[] | null }>(res)
  return data.decisions ?? []
}

export async function fetchNotes(loopId: string, signal?: AbortSignal): Promise<{ notes: string; memory: string }> {
  const res = await apiFetch(`/api/autoloop/notes?loop=${encodeURIComponent(loopId)}`, { signal, cache: 'no-store' })
  return parse<{ notes: string; memory: string }>(res)
}

export const taskAction = (loopId: string, taskId: string, action: TaskAction, note?: string, reserved?: boolean) =>
  post('/api/autoloop/task', { loop_id: loopId, task_id: taskId, action, ...(note ? { note } : {}), ...(reserved ? { reserved } : {}) })

export const agentAction = (loopId: string, agentId: string, action: 'pause' | 'resume' | 'remove') =>
  post('/api/autoloop/agent', { loop_id: loopId, agent_id: agentId, action })

export const addAgent = (loopId: string, agent: AgentInput) =>
  post('/api/autoloop/agent', { loop_id: loopId, action: 'add', ...agent })

export const configureAgent = (loopId: string, agentId: string, config: { model?: string; effort?: string }) =>
  post('/api/autoloop/agent', {
    loop_id: loopId,
    agent_id: agentId,
    action: 'configure',
    model: config.model ?? '',
    effort: config.effort ?? '',
  })

export async function deleteLoop(id: string): Promise<void> {
  const res = await apiFetch('/api/autoloop/delete', { method: 'POST', body: JSON.stringify({ id }) })
  await parse<{ ok: boolean }>(res)
}

export async function setProjectRunning(project: string, running: boolean): Promise<AutoLoop[]> {
  const res = await apiFetch('/api/autoloop/project', { method: 'POST', body: JSON.stringify({ project, running }) })
  const data = await parse<{ loops?: AutoLoop[] | null }>(res)
  return (data.loops ?? []).map(normalize)
}

export interface TaskDiff {
  stat: string
  patch: string
  truncated: boolean
}

export async function fetchDiff(loopId: string, taskId: string, signal?: AbortSignal): Promise<TaskDiff> {
  const params = new URLSearchParams({ loop: loopId, task: taskId })
  const res = await apiFetch(`/api/autoloop/diff?${params}`, { signal, cache: 'no-store' })
  return parse<TaskDiff>(res)
}

/* ---------- Libellés ---------- */

/** Priority shown to the user (1 to 3), from the agent's importance (1 to 5). */
export function priorityOf(importance: number): 1 | 2 | 3 {
  if (importance >= 4) return 1
  if (importance === 3) return 2
  return 3
}

export const PRIORITY_HINT: Record<1 | 2 | 3, string> = {
  1: 'Priorité 1 : à faire d’abord',
  2: 'Priorité 2 : utile',
  3: 'Priorité 3 : peut attendre',
}

export const FAMILY_LABEL: Record<string, string> = {
  anthropic: 'Claude',
  openai: 'Codex',
  google: 'Gemini',
  atlas: 'Atlas',
}

export const CLI_LABEL: Record<CLI, string> = { claude: 'Claude', codex: 'Codex', agy: 'AGY' }

export function agentLabel(a: { cli: CLI; person?: string; model?: string }): string {
  return `${CLI_LABEL[a.cli]}${a.person ? ` · ${a.person}` : ''}`
}

export function weighted(u: Usage | undefined): number {
  if (!u) return 0
  return u.input + u.cache_write + u.output + Math.floor(u.cache_read / 10)
}

export function formatTokens(n: number): string {
  if (n < 1000) return `${n}`
  if (n < 1_000_000) return `${Math.round(n / 1000)} k`
  return `${(n / 1_000_000).toFixed(1).replace('.', ',')} M`
}

/* ---------- Chemins des projets ---------- */

export interface ProjectEntry {
  name: string
  path: string
  is_git: boolean
  branch?: string
}

export interface ProjectProfile {
  delivery_mode?: AutoLoop['delivery_mode']
  delivery_kind?: string
  delivery_strategy?: AutoLoop['delivery_strategy']
  base: string
  check_command: string
  daily_budget: number
}

export interface ProjectsView {
  profiles?: Record<string, ProjectProfile>
  added: ProjectEntry[]
  hidden: string[]
}

export async function fetchProjects(signal?: AbortSignal): Promise<ProjectsView> {
  const res = await apiFetch('/api/autoloop/projects', { signal, cache: 'no-store' })
  const data = await parse<ProjectsView>(res)
  return { ...data, added: data.added ?? [], hidden: data.hidden ?? [] }
}

/** Thrown when the folder is missing or not a repository: the user confirms the creation. */
export class NeedsCreation extends Error {
  constructor(
    message: string,
    public missing: boolean,
  ) {
    super(message)
  }
}

export async function projectPath(action: 'add' | 'remove', path: string, create = false): Promise<{ projects: ProjectsView; project?: ProjectEntry }> {
  const res = await apiFetch('/api/autoloop/projects', { method: 'POST', body: JSON.stringify({ action, path, ...(create ? { create } : {}) }) })
  const data = (await res.json().catch(() => null)) as { error?: string; missing?: boolean; needs_git?: boolean; projects?: ProjectsView; project?: ProjectEntry } | null
  if (res.status === 409 && (data?.missing || data?.needs_git)) throw new NeedsCreation(data.error || '', Boolean(data.missing))
  if (!res.ok || !data?.projects) throw new Error(data?.error || `Erreur HTTP ${res.status}`)
  return { projects: { ...data.projects, added: data.projects.added ?? [], hidden: data.projects.hidden ?? [] }, project: data.project }
}

export async function previewProject(project: string, base: string, command: string) {
  const res = await apiFetch('/api/autoloop/preview', {
    method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ project, base, command }),
  })
  return parse<{ base: string; head: string; suggestion?: string; check?: Check }>(res)
}

export async function saveProjectProfile(path: string, profile: ProjectProfile) {
  const res = await apiFetch('/api/autoloop/projects', {
    method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ action: 'save_profile', path, profile }),
  })
  const data = await parse<{ projects: ProjectsView }>(res)
  return data.projects
}
