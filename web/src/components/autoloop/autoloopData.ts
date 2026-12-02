/**
 * The autonomous loops in the shared cache: what the page reads, and how a click changes it
 * before the server answers. The server announces the topic `autoloop` after each change
 * (a save, an action starting or ending, a line of an agent's output).
 */
import { patch, queryClient, usePendingMarks, write, writesInFlight, type Pending } from '../../lib/query'
import type { AgentView, AutoLoop, LoopResponse, Task, TaskAction } from './autoloopApi'

export const AUTOLOOPS = ['autoloop', 'list'] as const
export const journalKey = (loopId: string) => ['autoloop', 'journal', loopId] as const
// Not under the topic `autoloop`: an announcement must not run `git diff` again, nor read the
// notes again, each time an agent prints a line.
export const notesKey = (loopId: string) => ['autoloop-notes', loopId] as const
export const diffKey = (loopId: string, taskId: string) => ['autoloop-diff', loopId, taskId] as const
/** The accounts, CLIs and projects of the forms: shared with the older Loops page. */
export { LOOPS_META } from '../loops/loopsApi'

const MARK = 'autoloop:'

/** The actions on their way on this page (`busy.is('loop-L1-start')`). */
export function useAutoloopPending(): Pending {
  const all = usePendingMarks()
  return {
    is: name => all.is(MARK + name),
    startsWith: prefix => all.startsWith(MARK + prefix),
    // Marks of other pages never end like the ones of this page.
    endsWith: suffix => all.endsWith(suffix) && all.startsWith(MARK),
    any: all.startsWith(MARK),
  }
}

/** Puts a loop sent by the server in the cache (new loops go first). */
export function putLoop(loop: AutoLoop) {
  queryClient.setQueryData<AutoLoop[]>(AUTOLOOPS, prev => {
    if (!prev) return [loop]
    return prev.some(l => l.id === loop.id) ? prev.map(l => (l.id === loop.id ? loop : l)) : [loop, ...prev]
  })
}

export function dropLoop(id: string) {
  patch<AutoLoop[]>(AUTOLOOPS, loops => loops.filter(l => l.id !== id))
}

export function patchLoop(id: string, change: (loop: AutoLoop) => AutoLoop) {
  patch<AutoLoop[]>(AUTOLOOPS, loops => loops.map(l => (l.id === id ? change(l) : l)))
}

function patchTask(loopId: string, taskId: string, change: (task: Task) => Task) {
  patchLoop(loopId, l => ({ ...l, tasks: (l.tasks ?? []).map(t => (t.id === taskId ? change(t) : t)) }))
}

function patchAgent(loopId: string, agentId: string, change: (agent: AgentView) => AgentView) {
  patchLoop(loopId, l => ({ ...l, agents: (l.agents ?? []).map(a => (a.id === agentId ? change(a) : a)) }))
}

/**
 * What a decision on a task shows at once. Only decisions whose result is known in advance:
 * a merge, a re-check or a replay are commands, shown as « en cours » until the server answers.
 */
export function applyTaskAction(loopId: string, taskId: string, action: TaskAction, note?: string): (() => void) | undefined {
  const to = (state: Task['state'], extra: Partial<Task> = {}) => () => patchTask(loopId, taskId, t => ({ ...t, ...extra, state }))
  switch (action) {
    case 'approve':
      return () => patchTask(loopId, taskId, t => (t.state === 'lead' ? { ...t, state: 'approved' } : t))
    case 'reject':
      return to('rejected', { reject_reason: note ?? '' })
    case 'rework':
    case 'retry':
      return to('approved')
    case 'restore':
      return to('lead', { reject_reason: '' })
    default:
      return undefined
  }
}

export const applyLoopRunning = (ids: string[], on: boolean) => () => {
  const set = new Set(ids)
  patch<AutoLoop[]>(AUTOLOOPS, loops => loops.map(l => (set.has(l.id) ? { ...l, state: on ? 'running' : 'stopped', state_note: '' } : l)))
}

export function applyAgentAction(loopId: string, agentId: string, action: 'pause' | 'resume' | 'remove'): () => void {
  if (action === 'remove') return () => patchLoop(loopId, l => ({ ...l, agents: (l.agents ?? []).filter(a => a.id !== agentId) }))
  const paused = action === 'pause'
  return () =>
    patchAgent(loopId, agentId, a => ({
      ...a,
      paused,
      // A paused agent stops its action; a resumed one waits for its next turn.
      status: paused ? 'paused' : a.status === 'paused' ? 'idle' : a.status,
      action: paused ? undefined : a.action,
    }))
}

export const applyAgentConfig = (loopId: string, agentId: string, config: { model?: string; effort?: string }) => () =>
  patchAgent(loopId, agentId, a => ({ ...a, model: config.model ?? '', effort: config.effort ?? '' }))

export type AutoloopResult = LoopResponse | AutoLoop[] | void

export interface AutoloopWrite {
  /** Marks the item as « en cours » (the same names the buttons test). */
  mark: string
  /**
   * Edits of the same task, agent, loop switch or project go one after the other. A command
   * (merge, re-check, plan) has no scope: it may last, and must not hold back a decision.
   */
  scope?: string
  send: () => Promise<AutoloopResult>
  apply?: () => void
  onWarning?: (text: string) => void
  onFailed?: (error: Error) => void
}

/** Sends an action of the Loops page; the server's answer replaces what was shown. */
export function autoloopWrite(o: AutoloopWrite): Promise<AutoloopResult> {
  return write<AutoloopResult>({
    keys: [AUTOLOOPS],
    mark: MARK + o.mark,
    scope: o.scope ? MARK + o.scope : undefined,
    apply: o.apply,
    send: o.send,
    settled: true,
    onSaved: res => {
      if (res && !Array.isArray(res) && res.warning) o.onWarning?.(res.warning)
      // Another decision of this tab is still on its way: this answer does not hold it yet, and
      // would put the screen back. The last answer brings the whole state.
      if (writesInFlight() > 0) {
        void queryClient.invalidateQueries({ queryKey: AUTOLOOPS })
        return
      }
      if (Array.isArray(res)) res.forEach(putLoop)
      else if (res && 'loop' in res) putLoop(res.loop)
    },
    onFailed: o.onFailed,
  })
}
