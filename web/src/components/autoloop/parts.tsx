import type { ReactNode } from 'react'
import { Ban, CircleDashed, CircleDot, Clock, Eye, Flag, GitMerge, Mail, ShieldAlert, ShieldCheck, ShieldQuestion } from 'lucide-react'
import { FAMILY_LABEL, PRIORITY_HINT, formatTokens, priorityOf, type ActionRun, type CLI, type Task } from './autoloopApi'

export const CLI_COLOR: Record<CLI, string> = {
  claude: 'oklch(0.72 0.13 45)',
  codex: 'oklch(0.79 0.165 154)',
  agy: 'oklch(0.76 0.145 232)',
}

const FAMILY_COLOR: Record<string, string> = {
  anthropic: CLI_COLOR.claude,
  openai: CLI_COLOR.codex,
  google: CLI_COLOR.agy,
  atlas: 'var(--foreground)',
}

export function Dot({ color, pulse, className = '' }: { color: string; pulse?: boolean; className?: string }) {
  return (
    <span
      aria-hidden="true"
      className={`inline-block h-2 w-2 shrink-0 rounded-full ${pulse ? 'autoloop-pulse' : ''} ${className}`}
      style={{ background: color }}
    />
  )
}

/** On/off switch. */
export function Switch({
  on,
  onChange,
  label,
  size = 'md',
  disabled,
}: {
  on: boolean
  onChange: (on: boolean) => void
  label: string
  size?: 'sm' | 'md'
  disabled?: boolean
}) {
  const track = size === 'sm' ? 'h-5 w-9' : 'h-6 w-11'
  const knob = size === 'sm' ? 'h-4 w-4' : 'h-5 w-5'
  const shift = size === 'sm' ? 'translate-x-4' : 'translate-x-5'
  return (
    <button
      type="button"
      role="switch"
      aria-checked={on}
      aria-label={label}
      title={label}
      disabled={disabled}
      onClick={e => {
        e.stopPropagation()
        onChange(!on)
      }}
      className={`ui-focus-ring relative inline-flex shrink-0 items-center rounded-full p-0.5 transition-colors disabled:opacity-50 ${track} ${
        on ? 'bg-success' : 'bg-border'
      }`}
    >
      <span className={`${knob} rounded-full bg-background shadow transition-transform ${on ? shift : 'translate-x-0'}`} />
    </button>
  )
}

const PRIORITY_COLOR: Record<1 | 2 | 3, string> = {
  1: 'var(--destructive)',
  2: 'var(--warning)',
  3: 'var(--muted-foreground)',
}

/** Priority set by the agents: shown, never edited. */
export function PriorityBadge({ importance, why, long }: { importance: number; why?: string; long?: boolean }) {
  const p = priorityOf(importance)
  return (
    <span
      title={why ? `${PRIORITY_HINT[p]} — ${why}` : PRIORITY_HINT[p]}
      className="inline-flex h-5 shrink-0 items-center rounded-md px-1.5 font-mono text-[10px] font-semibold text-background"
      style={{ background: PRIORITY_COLOR[p] }}
    >
      {long ? PRIORITY_HINT[p] : `P${p}`}
    </span>
  )
}

const KIND_COLOR: Record<string, string> = {
  bug: 'var(--destructive)',
  sécurité: 'var(--destructive)',
  amélioration: 'var(--primary)',
  performance: 'var(--primary)',
  tests: 'var(--success)',
  ux: 'var(--warning)',
}

export function KindBadge({ kind }: { kind: string }) {
  const color = KIND_COLOR[kind] ?? 'var(--muted-foreground)'
  return (
    <span className="inline-flex items-center gap-1 text-[10px] font-semibold uppercase tracking-wider" style={{ color }}>
      <Dot color={color} className="h-1.5 w-1.5" />
      {kind === 'bug' ? 'Correction' : kind}
    </span>
  )
}

/** Families that found or confirmed a lead. */
export function SeenBy({ families }: { families: string[] }) {
  if (families.length === 0) return null
  const label = families.map(f => FAMILY_LABEL[f] ?? f).join(' et ')
  return (
    <span className="inline-flex items-center gap-1 text-[10px] text-muted-foreground" title={`Vue par ${label}`}>
      <Eye size={11} aria-hidden="true" />
      {families.map(f => (
        <Dot key={f} color={FAMILY_COLOR[f] ?? 'var(--muted-foreground)'} className="h-1.5 w-1.5" />
      ))}
      <span>{label}</span>
    </span>
  )
}

/** What an agent does right now. */
export function LiveLine({ action, paused }: { action: ActionRun; paused?: boolean }) {
  const lines = (action.live ?? []).slice(-3)
  return (
    <div className="rounded-lg border border-primary/20 bg-[color-mix(in_oklch,var(--primary)_6%,var(--muted))] px-2.5 py-1.5">
      <div className="space-y-0.5 font-mono text-[11px] leading-[1.35rem]">
        {lines.length === 0 && <div className="text-muted-foreground">Démarrage…</div>}
        {lines.map((line, i) => (
          <div
            key={`${i}-${line}`}
            className={`truncate ${i === lines.length - 1 ? `${paused ? '' : 'autoloop-caret'} text-foreground` : 'text-muted-foreground'}`}
          >
            <span className="text-primary/70">› </span>
            {line}
          </div>
        ))}
      </div>
      <div className="mt-0.5 flex justify-between text-[10px] text-muted-foreground">
        <span>{action.resumed ? 'session reprise' : 'nouvelle session'}</span>
        <Elapsed since={action.started} />
      </div>
    </div>
  )
}

export function Elapsed({ since }: { since: string }) {
  const s = Math.max(0, Math.round((Date.now() - Date.parse(since)) / 1000))
  const text = s < 60 ? `${s} s` : `${Math.floor(s / 60)} min ${String(s % 60).padStart(2, '0')}`
  return <span className="tabular-nums">{text}</span>
}

export function Empty({ children }: { children: ReactNode }) {
  return (
    <p className="rounded-lg border border-dashed border-border/70 px-3 py-6 text-center text-2xs text-muted-foreground">
      {children}
    </p>
  )
}

export function formatClock(iso?: string): string {
  if (!iso) return ''
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return ''
  return d.toLocaleTimeString('fr-FR', { hour: '2-digit', minute: '2-digit' })
}

/* ---------- Marques d’état (comme sur un tableau d’agents) ---------- */

const STATE_MARK: Record<Task['state'], { icon: typeof Mail; color: string; label: string; pulse?: boolean }> = {
  lead: { icon: Mail, color: 'var(--warning)', label: 'T’attend' },
  approved: { icon: Clock, color: 'var(--muted-foreground)', label: 'En file' },
  coding: { icon: CircleDot, color: 'var(--success)', label: 'Un agent code', pulse: true },
  reviewing: { icon: Eye, color: 'var(--primary)', label: 'En relecture' },
  ready: { icon: ShieldCheck, color: 'var(--success)', label: 'Prête à fusionner' },
  failed: { icon: Flag, color: 'var(--destructive)', label: 'Arrêtée : à toi de voir' },
  merged: { icon: GitMerge, color: 'var(--success)', label: 'Fusionnée' },
  rejected: { icon: Ban, color: 'var(--muted-foreground)', label: 'Refusée' },
  dropped: { icon: CircleDashed, color: 'var(--muted-foreground)', label: 'Abandonnée' },
}

/** One mark per state, the same on cards and in the detail. */
export function StateMark({ state, withLabel }: { state: Task['state']; withLabel?: boolean }) {
  const m = STATE_MARK[state]
  const Icon = m.icon
  return (
    <span className="inline-flex shrink-0 items-center gap-1 text-[10px] font-medium" style={{ color: m.color }} title={m.label}>
      <Icon size={13} className={m.pulse ? 'autoloop-pulse' : ''} aria-hidden="true" />
      {withLabel ? m.label : <span className="sr-only">{m.label}</span>}
    </span>
  )
}

const VERDICT: Record<NonNullable<Task['verdict']>, { label: string; color: string; icon: typeof ShieldCheck; hint: string }> = {
  verified: { label: 'Vérifiée', color: 'var(--success)', icon: ShieldCheck, hint: 'Les contrôles d’Atlas passent sur cette version.' },
  refuted: { label: 'Réfutée', color: 'var(--destructive)', icon: ShieldAlert, hint: 'Atlas a refusé cette version (contrôle, tests ou règles).' },
  unverified: { label: 'Non vérifiée', color: 'var(--muted-foreground)', icon: ShieldQuestion, hint: 'Aucun contrôle ne l’a vérifiée : regarde le diff.' },
}

/** Like a pull request status pill: what Atlas observed, not what the agent says. */
export function VerdictPill({ verdict }: { verdict?: Task['verdict'] }) {
  if (!verdict) return null
  const v = VERDICT[verdict]
  const Icon = v.icon
  return (
    <span
      title={v.hint}
      className="inline-flex h-5 shrink-0 items-center gap-1 rounded-full border px-1.5 text-[10px] font-medium"
      style={{ color: v.color, borderColor: `color-mix(in oklch, ${v.color} 40%, transparent)`, background: `color-mix(in oklch, ${v.color} 10%, transparent)` }}
    >
      <Icon size={11} aria-hidden="true" />
      {v.label}
    </span>
  )
}

/** The bar under a running card: who, which model, how long, how full the session is. */
export function ContextBar({ agent, model, started, context, spent }: { agent: string; model?: string; started?: string; context?: number; spent?: number }) {
  const max = 160_000
  const pct = Math.min(100, Math.round(((context ?? 0) / max) * 100))
  return (
    <div className="space-y-1 border-t border-border/60 pt-1.5 text-[10px] text-muted-foreground">
      <div className="flex flex-wrap items-center gap-x-2 gap-y-0.5">
        <span className="font-medium text-foreground/85">{agent}</span>
        {model && <span className="font-mono">{model}</span>}
        {started && <Elapsed since={started} />}
        {spent ? <span className="tabular-nums">{formatTokens(spent)} tokens</span> : null}
      </div>
      {context ? (
        <div className="flex items-center gap-1.5" title="Taille de la session reprise : au-delà de 110 k, Claude la compacte">
          <span className="tabular-nums">contexte {formatTokens(context)}</span>
          <span className="h-1 flex-1 overflow-hidden rounded-full bg-border">
            <span className="block h-full rounded-full" style={{ width: `${pct}%`, background: pct > 70 ? 'var(--warning)' : 'var(--primary)' }} />
          </span>
        </div>
      ) : null}
    </div>
  )
}

/** A metric's change in words: the engine counts it as a gain (negative = worse). */
export function metricChange(change: number): string {
  if (change === 0) return 'inchangé'
  return `${change > 0 ? 'mieux' : 'pire'} de ${Math.abs(change)} %`
}

/** What a lead points to outside the project: no agent touches it, the user does. */
export function OutsideNote({ task }: { task: Task }) {
  const outside = task.outside ?? []
  if (outside.length === 0) return null
  const list = outside.slice(0, 3).join(' ; ') + (outside.length > 3 ? '…' : '')
  return (
    <p role="note" className="rounded-md border border-warning/40 bg-warning/10 px-1.5 py-1 text-warning">
      {task.outside_all
        ? `Hors de ce dépôt (${list}) : c’est pour toi, aucun agent ne sera lancé dessus.`
        : `En partie hors de ce dépôt (${list}) : un agent ne fera que la part de ce dépôt, le reste est pour toi.`}
    </p>
  )
}
