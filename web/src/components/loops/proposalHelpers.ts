import type { Importance, LoopItem, LoopWorker, Proposal, ProposalKind, ProposalStage, RunningAction } from './loopsApi'
import { cliMeta } from './loopHelpers'

export const stageOrder: ProposalStage[] = ['found', 'fixing', 'review', 'decide', 'done']

export const importanceMeta: Record<Importance, { label: string; text: string; bar: string }> = {
  5: { label: 'Critique', text: 'text-destructive', bar: 'bg-destructive' },
  4: { label: 'Haute', text: 'text-warning', bar: 'bg-warning' },
  3: { label: 'Moyenne', text: 'text-primary', bar: 'bg-primary' },
  2: { label: 'Basse', text: 'text-muted-foreground', bar: 'bg-muted-foreground' },
  1: { label: 'Détail', text: 'text-muted-foreground', bar: 'bg-muted-foreground/60' },
}

/** What Atlas runs on a fix of this importance, as the server decides it. */
export function verificationFor(loop: LoopItem, importance: number): string {
  const quick = loop.proposal?.quick_verify_command?.trim()
  const command = importance <= 3 && quick ? quick : loop.verify_command?.trim()
  const checks = command ? `Atlas lance « ${command} »` : 'Aucune commande de test configurée'
  if (!loop.proposal?.cross_review || importance <= 2) return `${checks}, sans relecture.`
  return importance >= 5 ? `${checks}, puis deux autres agents relisent.` : `${checks}, puis un autre agent relit.`
}

export const kindMeta: Record<ProposalKind, { label: string; className: string }> = {
  bug: { label: 'Bug', className: 'border-destructive/40 bg-destructive/10 text-destructive' },
  amélioration: { label: 'Amélioration', className: 'border-primary/40 bg-primary/10 text-primary' },
  sécurité: { label: 'Sécurité', className: 'border-warning/45 bg-warning/10 text-warning' },
  ux: { label: 'UX', className: 'border-accent/40 bg-accent/10 text-accent' },
  tests: { label: 'Tests', className: 'border-success/40 bg-success/10 text-success' },
  performance: { label: 'Performance', className: 'border-primary/40 bg-primary/10 text-primary' },
}

export const doneMeta: Record<string, { label: string; status: 'done' | 'idle' | 'error' }> = {
  accepted: { label: 'Acceptée', status: 'done' },
  rejected: { label: 'Refusée', status: 'idle' },
  ignored: { label: 'Ignorée', status: 'idle' },
  dropped: { label: 'Rien à changer', status: 'idle' },
}

/** Where a proposal sits on the board. */
export function boardStage(p: Proposal): ProposalStage {
  return p.status === 'pending' ? p.stage : 'done'
}

const stageRank: Record<ProposalStage, number> = { review: 0, fixing: 1, found: 2, decide: 3, done: 4 }

/** Same order as the server: most important first, work in flight before new work. */
export function compareProposals(a: Proposal, b: Proposal): number {
  return b.importance - a.importance || stageRank[a.stage] - stageRank[b.stage] || a.number - b.number
}

export function sortForColumn(items: Proposal[], stage: ProposalStage): Proposal[] {
  if (stage === 'done') {
    return [...items].sort((a, b) => Date.parse(b.decided_at || b.updated_at) - Date.parse(a.decided_at || a.updated_at))
  }
  const sorted = [...items].sort(compareProposals)
  // Paused proposals go to the bottom of their column.
  return [...sorted.filter(p => !p.paused), ...sorted.filter(p => p.paused)]
}

export function workerLabel(loop: LoopItem, workerId?: string): string {
  if (!workerId) return ''
  const w = loop.workers?.find(x => x.id === workerId)
  const [cli, person] = workerId.split(':') as [keyof typeof cliMeta, string | undefined]
  const title = cliMeta[(w?.cli ?? cli) as keyof typeof cliMeta]?.title ?? cli
  return `${title} · ${w?.person || person || 'défaut'}`
}

export function workerFor(loop: LoopItem, workerId?: string): LoopWorker | undefined {
  return loop.workers?.find(w => w.id === workerId)
}

export function autoApproves(threshold: number, importance: number): boolean {
  return threshold > 0 && importance >= threshold
}

export function waitingCount(loop: LoopItem): number {
  return (loop.proposals ?? []).filter(p => p.status === 'pending' && p.stage === 'decide').length
}

export function actionLabel(action?: string, proposalNumber?: number): string {
  if (action === 'discover') return 'Recherche de pistes'
  if (action === 'fix') return `Correctif #${proposalNumber ?? '?'}`
  if (action === 'review') return `Relecture #${proposalNumber ?? '?'}`
  return ''
}

/** The action in flight on a proposal, if any. */
export function runningOn(loop: LoopItem, proposalId: string): RunningAction | undefined {
  if (loop.status !== 'running') return undefined
  return loop.running?.find(r => r.proposal_id === proposalId)
}

export function isWorking(loop: LoopItem, workerId: string): boolean {
  return loop.status === 'running' && !!loop.running?.some(r => r.worker_id === workerId)
}
