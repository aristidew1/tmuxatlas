import { apiFetch } from '../../lib/api'

export type LoopCLI = 'claude' | 'codex' | 'agy'

export type LoopStatus = 'idle' | 'running' | 'waiting_reset' | 'paused' | 'completed' | 'stopped' | 'error'

export type WorkerStatus = 'ready' | 'running' | 'paused' | 'rate_limited' | 'error' | 'disabled' | 'disconnected'

export type WorkerActionType =
  | 'pause'
  | 'resume'
  | 'enable'
  | 'disable'
  | 'retry'
  | 'wake'
  | 'enable_all'
  | 'pause_all'
  | 'resume_all'

export interface LoopWorker {
  id: string
  cli: LoopCLI
  person?: string
  label?: string
  model?: string
  enabled: boolean
  paused: boolean
  pause_requested?: boolean
  status: WorkerStatus
  rate_limited_at?: string
  reset_at?: string
  last_error?: string
  last_run_at?: string
  run_count: number
}

export interface WorkerInput {
  cli: LoopCLI
  person?: string
  label?: string
  model?: string
  enabled: boolean
  paused?: boolean
}

export interface LoopProfile {
  id: string
  provider: LoopCLI
  name: string
  person?: string
  account?: string
  /** Login state from the account launcher; absent on older servers. */
  connected?: boolean
  status?: string
}

export interface DeliveryState {
  target: string
  state?: '' | 'resolving' | 'failed'
  message?: string
  conflicts?: string[]
  merged?: string
  merged_at?: string
  checks?: ProposalCheck
  attempts?: number
}

export interface ModelOption {
  id: string
  label: string
  efforts?: string[]
  default_effort?: string
}

export interface ModelCatalog {
  default?: string
  default_label?: string
  default_effort?: string
  options: ModelOption[]
  source: string
  fetched_at: string
  error?: string
}

export interface RunningAction {
  key: string
  action: 'discover' | 'fix' | 'review' | string
  proposal_id?: string
  worker_id: string
  phase: string
  iteration: number
  started_at: string
}

export interface ProjectEntry {
  name: string
  path: string
  is_git: boolean
  branch?: string
}

export interface CLIAvailability {
  cli: LoopCLI
  label: string
  available: boolean
  path?: string
}

export interface LoopPreset {
  id: string
  label: string
  description: string
  prompt: string
}

export interface ProposalMission {
  id: string
  label: string
  description: string
}

export interface LoopsMeta {
  host_id: string
  projects: ProjectEntry[]
  accounts: Record<LoopCLI, LoopProfile[]>
  clis: CLIAvailability[]
  subscriptions?: LoopWorker[]
  presets: LoopPreset[]
  missions?: ProposalMission[]
}

export type ProposalStage = 'found' | 'fixing' | 'review' | 'decide' | 'done'
export type ProposalStatus = 'pending' | 'accepted' | 'rejected' | 'ignored' | 'dropped'
export type ProposalKind = 'bug' | 'amélioration' | 'sécurité' | 'ux' | 'tests' | 'performance'
export type Importance = 1 | 2 | 3 | 4 | 5

export interface ProposalConfig {
  missions?: string[]
  free_text?: string
  auto_accept_leads: number
  max_waiting: number
  max_parallel?: number
  cross_review: boolean
  quick_verify_command?: string
  integration_branch?: string
  base_ref?: string
  next_number?: number
}

export interface ProposalReview {
  by: string
  verdict: 'ok' | 'reserve' | 'reject'
  note: string
  same_agent?: boolean
  at: string
}

export interface ProposalCheck {
  command: string
  output: string
  passed: boolean
  duration_ms?: number
}

export interface Proposal {
  id: string
  number: number
  kind: ProposalKind
  mission?: string
  title: string
  problem: string
  proof?: string
  change?: string
  importance: Importance
  importance_why?: string
  importance_by_user?: boolean
  stage: ProposalStage
  status: ProposalStatus
  paused?: boolean
  paused_reason?: 'user' | 'failures'
  auto_approved?: boolean
  found_by?: string
  fixed_by?: string
  reviews?: ProposalReview[]
  reviews_needed?: number
  review_rejections?: number
  branch?: string
  head_commit?: string
  files?: { path: string; add: number; del: number }[]
  fix?: { change: string; checks: string; limitations: string }
  checks?: ProposalCheck
  fix_attempts?: number
  failures?: number
  last_error?: string
  retouch_note?: string
  reject_reason?: string
  needs_sync?: boolean
  interrupted?: boolean
  merge_commit?: string
  /** The accepted change is in the project branch. */
  delivered?: boolean
  created_at: string
  updated_at: string
  decided_at?: string
}

export type ProposalActionType = 'approve' | 'ignore' | 'accept' | 'reject' | 'retouch' | 'pause' | 'resume' | 'importance'

export interface ProposalDiffResponse {
  loop_id: string
  proposal_id: string
  diff: string
  truncated?: boolean
}

export interface IterationRecord {
 decision?: string
 step_id?: string
  proposal_id?: string
  action?: 'discover' | 'fix' | 'review' | string
  verification?: { command: string; output: string; passed: boolean }
  result?: { problem: string; change: string; checks: string; limitations: string; next: string; decision: string }
  snapshot?: boolean
  instruction?: string

  number: number
  status: string
  worker_id?: string
  cli?: LoopCLI
  person?: string
  worker_label?: string
  started_at: string
  finished_at?: string
  duration_ms: number
  exit_code: number
  changed_files: number
  diff_stat?: string
  log_tail?: string
  done_signal?: boolean
  rate_limited?: boolean
  reset_at?: string
  error?: string
}

export interface PlanStep { id: string; title: string; done: boolean; state?: string; expected?: string; depends_on?: string[]; evidence_iteration?: number }

export interface LoopItem {
 limit_reason?: string
  phase?: string
  plan?: PlanStep[]
  time_limit_minutes?: number
  verify_command?: string
  mode?: string
  scope?: string
  criteria?: string
  memory?: string
  outcome?: string
  pending_instruction?: string
  proposal?: ProposalConfig
  proposals?: Proposal[]
  directives?: { text: string; at: string }[]
  rotation_mode?: 'each' | 'quota' | string
  active_proposal_id?: string
  running?: RunningAction[]
  delivery?: DeliveryState

  id: string
  name: string
  project_dir: string
  work_dir: string
  branch?: string
  cli: LoopCLI
  person?: string
  model?: string
  prompt: string
  max_iterations: number
  delay_seconds: number
  auto_approve: boolean
  use_worktree: boolean
  stop_when_done: boolean
  owner_id?: string
  owner_name?: string
  status: LoopStatus
  current_iteration: number
  pause_requested?: boolean
  auto_paused?: boolean
  active_worker_id?: string
  next_reset_at?: string
  workers?: LoopWorker[]
  last_summary?: string
  last_error?: string
  live_output?: string
  created_at: string
  updated_at: string
  started_at?: string
  finished_at?: string
  iterations: IterationRecord[]
}

export interface LoopLogResponse {
  loop_id: string
  iteration: number
  content: string
  git_status?: string
  git_diff?: string
  truncated?: boolean
}

export interface ChatResponse {
  host_id: string
  session: string
  key: string
  cwd: string
  cli: LoopCLI
  person?: string
  reused?: boolean
}

async function parseJson<T>(res: Response): Promise<T> {
  const data = (await res.json().catch(() => null)) as (T & { error?: string }) | null
  if (!res.ok) {
    throw new Error(data?.error || `Erreur HTTP ${res.status}`)
  }
  return data as T
}

export async function fetchLoopsMeta(signal?: AbortSignal, refresh = false): Promise<LoopsMeta> {
  const res = await apiFetch(refresh ? '/api/loops/meta?refresh=1' : '/api/loops/meta', { signal, cache: 'no-store' })
  return parseJson<LoopsMeta>(res)
}

/** Lists are never null for the page, whatever an older server sends. */
export function normalizeLoop(loop: LoopItem): LoopItem {
  return { ...loop, iterations: loop.iterations ?? [], workers: loop.workers ?? [], proposals: loop.proposals ?? [] }
}

export async function fetchLoops(signal?: AbortSignal): Promise<LoopItem[]> {
  const res = await apiFetch('/api/loops', { signal, cache: 'no-store' })
  const data = await parseJson<{ loops?: LoopItem[] | null }>(res)
  return (data.loops ?? []).map(normalizeLoop)
}

export async function fetchLoopLogs(id: string, iter?: number, signal?: AbortSignal): Promise<LoopLogResponse> {
  const params = new URLSearchParams({ id })
  if (iter && iter > 0) params.set('iter', String(iter))
  const res = await apiFetch(`/api/loops/logs?${params}`, { signal, cache: 'no-store' })
  return parseJson<LoopLogResponse>(res)
}

async function postJson<T>(url: string, body: Record<string, unknown>): Promise<T> {
  const res = await apiFetch(url, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
  })
  return parseJson<T>(res)
}

async function postLoop(url: string, body: Record<string, unknown>): Promise<LoopItem> {
  return normalizeLoop(await postJson<LoopItem>(url, body))
}

export function createLoop(payload: {
  proposal?: ProposalConfig
  rotation_mode?: 'each' | 'quota'
  time_limit_minutes?: number
  verify_command?: string
  mode?: string
  scope?: string
  criteria?: string

  name?: string
  project_dir: string
  cli?: LoopCLI
  person?: string
  model?: string
  workers?: WorkerInput[]
  prompt: string
  max_iterations: number
  continuous?: boolean
  delay_seconds: number
  auto_approve: boolean
  use_worktree: boolean
  stop_when_done: boolean
  start_now: boolean
}) {
  return postLoop('/api/loops/create', payload)
}

export function updateLoop(payload: {
  proposal?: ProposalConfig
  rotation_mode?: 'each' | 'quota'
  time_limit_minutes?: number
  verify_command?: string
  mode?: string
  scope?: string
  criteria?: string

  id: string
  name?: string
  cli?: LoopCLI
  person?: string
  model?: string
  workers?: WorkerInput[]
  prompt: string
  max_iterations: number
  continuous?: boolean
  delay_seconds: number
  auto_approve: boolean
  stop_when_done: boolean
}) {
  return postLoop('/api/loops/update', payload)
}

export function deleteLoop(id: string) {
  return postJson<{ ok: boolean }>('/api/loops/delete', { id })
}

export function startLoop(id: string) {
  return postLoop('/api/loops/start', { id })
}

export function pauseLoop(id: string) {
  return postLoop('/api/loops/pause', { id })
}

export function stopLoop(id: string) {
  return postLoop('/api/loops/stop', { id })
}

export function workerAction(payload: {
  loop_id: string
  worker_id?: string
  action: WorkerActionType
  cli?: LoopCLI
  person?: string
  label?: string
  model?: string
}) {
  return postLoop('/api/loops/worker', payload)
}

export function openCliChat(payload: {
  cli: LoopCLI
  cwd: string
  person?: string
  model?: string
  session?: string
  prompt?: string
  reuse?: boolean
}) {
  return postJson<ChatResponse>('/api/loops/chat', payload)
}

export function queueInstruction(id: string, text: string) { return postLoop("/api/loops/instruction", { id, text }) }

export function reviewLoop(id: string) { return postLoop("/api/loops/review", { id }) }

export function saveLoopPlan(id: string, plan: PlanStep[]) { return postLoop("/api/loops/plan", {id, plan}) }

export function proposalAction(payload: {
  loop_id: string
  proposal_id: string
  action: ProposalActionType
  note?: string
  importance?: number
}) {
  return postLoop('/api/loops/proposal', payload)
}

export function updateProposalSettings(payload: {
  id: string
  auto_accept_leads?: number
  max_waiting?: number
  cross_review?: boolean
  max_parallel?: number
}) {
  return postLoop('/api/loops/proposal-settings', payload)
}

export async function fetchProposalDiff(loopId: string, proposalId: string, signal?: AbortSignal): Promise<ProposalDiffResponse> {
  const params = new URLSearchParams({ id: loopId, proposal: proposalId })
  const res = await apiFetch(`/api/loops/proposal-diff?${params}`, { signal, cache: 'no-store' })
  return parseJson<ProposalDiffResponse>(res)
}

/** Opens a tmux session running the launcher's login for an account. */
export function openAccountLogin(cli: LoopCLI, person: string) {
  return postJson<ChatResponse>('/api/loops/account-login', { cli, person })
}

/** Models a person's account of a CLI can use, read from the CLI itself. */
export async function fetchAgentModels(cli: LoopCLI, person: string, signal?: AbortSignal): Promise<ModelCatalog> {
  const params = new URLSearchParams({ cli, person })
  const res = await apiFetch(`/api/loops/models?${params}`, { signal, cache: 'no-store' })
  return parseJson<ModelCatalog>(res)
}

/** Merges the accepted proposals into the project branch. */
export function deliverLoop(id: string) {
  return postLoop('/api/loops/deliver', { id })
}

/* ---------- Clés du cache ---------- */

/** The loops and what the forms need; the server announces the topic `loops` after each save. */
export const LOOPS_LIST = ['loops', 'list'] as const
// Not under the topic `loops`: the forms' data and the logs do not change with each save.
export const LOOPS_META = ['loops-meta'] as const
export const loopLogKey = (id: string, iteration: number) => ['loops-log', id, iteration] as const
