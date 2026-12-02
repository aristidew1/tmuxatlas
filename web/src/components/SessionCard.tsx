import { useEffect, useId, useRef, useState } from 'react'
import { Folder } from 'lucide-react'
import { OwnerPicker } from './OwnerPicker'
import type { Session } from '../hooks/useSessions'
import type { ToolEvent } from '../hooks/useToolEvents'
import type { ActivitySnapshot } from '../hooks/useActivity'
import { usePreferences } from '../hooks/usePreferences'
import { useSessionPreview } from '../hooks/useSessionPreview'
import { useCLIQuotas } from '../hooks/useCLIQuotas'
import { resolveOwnerName } from '../lib/accountsApi'
import { findLiveAccountForSession, getAccountQuotaSummary, getCLIMeta, projectFromPath } from '../lib/cliMeta'
import { deriveSessionAgents, deriveSessionStatus, workspaceStatusLabel } from '../workspace/model'
import { Button } from './ui/Button'
import { StatusPill } from './ui/StatusPill'
import { SessionAgentsBadge, useSessionAgents } from './agents/agentSummary'

function formatActivity(value: string, format: string) {
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return ''
  if (format === 'absolute') return date.toLocaleString()
  const minutes = Math.max(0, Math.floor((Date.now() - date.getTime()) / 60000))
  if (minutes < 1) return 'à l’instant'
  if (minutes < 60) return `il y a ${minutes} min`
  if (minutes < 1440) return `il y a ${Math.floor(minutes / 60)} h`
  return `il y a ${Math.floor(minutes / 1440)} j`
}

export function SessionCard({
  session,
  events,
  activity,
  sparklines,
  ownerName,
  onSelect,
  onRelease,
}: {
  session: Session
  events: ToolEvent[]
  activity?: ActivitySnapshot
  sparklines: boolean
  ownerName?: string | null
  onSelect: () => void
  onRelease?: () => void
}) {
  const ref = useRef<HTMLButtonElement>(null)
  const [visible, setVisible] = useState(false)
  const sparkId = useId()
  const { prefs } = usePreferences()
  const { accounts: cliAccounts } = useCLIQuotas()
  const status = deriveSessionStatus(session, events)
  const previous = useRef(status)
  const [flash, setFlash] = useState(0)
  useEffect(() => {
    if (previous.current !== status) {
      previous.current = status
      setFlash(n => n + 1)
    }
  }, [status])
  useEffect(() => {
    if (!ref.current) return
    if (typeof IntersectionObserver === 'undefined') {
      setVisible(true)
      return
    }
    const observer = new IntersectionObserver(([entry]) => setVisible(entry.isIntersecting))
    observer.observe(ref.current)
    return () => observer.disconnect()
  }, [])
  const { summary: subAgents } = useSessionAgents(session.host, session.name)
  const showsSubAgents = Boolean(subAgents && (subAgents.running > 0 || subAgents.recent_done > 0))
  const { preview } = useSessionPreview({ hostId: session.host, session: session.name }, { enabled: visible, lines: 4 })
  const agents = deriveSessionAgents(session, events)
  const primaryAgent = agents[0]
  const primaryMeta = primaryAgent ? getCLIMeta(primaryAgent) : null
  const liveAccount = findLiveAccountForSession(cliAccounts, session.name, primaryAgent)
  const liveQuota = liveAccount ? getAccountQuotaSummary(liveAccount) : null
  const activeWin = session.windows.find(w => w.active) ?? session.windows[0]
  const activePane = activeWin?.panes.find(p => p.active) ?? activeWin?.panes[0]
  const fallbackPane = session.windows.flatMap(w => w.panes).find(p => Boolean(p.current_path))
  const project = projectFromPath(activePane?.current_path || fallbackPane?.current_path)
  const resolvedOwner = ownerName !== undefined ? ownerName : resolveOwnerName(session.owner)
  const metadata = [
    `${session.windows.length} fenêtre${session.windows.length === 1 ? '' : 's'}`,
    session.last_activity ? formatActivity(session.last_activity, prefs.timestamp_format) : '',
  ].filter(Boolean)
  const lines = (preview?.lines ?? [])
    .join('\n')
    .replace(/\n(?:[ \t]*\n)+/g, '\n\n')
    .split('\n')
    .slice(-4)
  const hasLines = lines.some(line => line.trim())
  const values = activity?.sparkline ?? []
  const max = Math.max(...values, 1)
  const accentColor =
    status === 'error'
      ? 'var(--destructive)'
      : status === 'waiting'
        ? 'var(--warning)'
        : primaryMeta?.color || 'var(--primary)'

  const cardBody = (
    <div key={flash} className={`min-w-0 w-full ${flash ? 'atlas-flash' : ''}`}>
      <div className="flex items-center justify-between gap-2">
        <div className="flex min-w-0 items-center gap-2">
          {primaryMeta && (
            <span
              className={`h-2 w-2 shrink-0 rounded-full ${status === 'running' ? 'atlas-live-dot' : ''}`}
              style={{ background: primaryMeta.color }}
              aria-hidden="true"
            />
          )}
          <span className="truncate text-sm font-semibold tracking-tight text-foreground">{session.name}</span>
        </div>
        <StatusPill status={status}>{workspaceStatusLabel(status)}</StatusPill>
      </div>

      <div className="mt-2 flex flex-wrap items-center gap-1.5 pr-24 text-xs text-muted-foreground">
        {agents.map(agent => {
          const meta = getCLIMeta(agent)
          return (
            <span
              key={agent}
              className="atlas-cli-chip"
              style={{ '--cli-color': meta.color } as React.CSSProperties}
            >
              {agent}
            </span>
          )
        })}
        {project && (
          <span
            className="inline-flex max-w-[11rem] items-center gap-1 truncate rounded-md border border-border/60 bg-input/70 px-1.5 py-0.5 font-mono text-[11px] text-muted-foreground"
            title={project.path}
          >
            <Folder size={10} aria-hidden className="shrink-0" />
            <span className="truncate">{project.name}</span>
          </span>
        )}
        <span className="truncate">{metadata.join(' · ')}</span>
      </div>

      {liveAccount && liveQuota && (
        <div className="atlas-inset mt-2 flex items-center gap-2 rounded-lg px-2.5 py-1.5 text-2xs">
          <span className="truncate font-medium text-foreground">{liveAccount.name}</span>
          {liveQuota.remainingPercent !== null && (
            <>
              <div className="h-1 flex-1 overflow-hidden rounded-full bg-secondary">
                <div
                  className="h-full rounded-full transition-all"
                  style={{
                    width: `${liveQuota.remainingPercent === 0 ? 0 : Math.max(4, Math.min(100, liveQuota.remainingPercent))}%`,
                    background:
                      liveQuota.tier === 'critical'
                        ? 'var(--destructive)'
                        : liveQuota.tier === 'warning'
                          ? 'var(--warning)'
                          : getCLIMeta(liveAccount.cli).color,
                  }}
                />
              </div>
              <span className="shrink-0 font-mono tabular-nums text-foreground">
                {Math.round(liveQuota.remainingPercent)}% libre
              </span>
            </>
          )}
        </div>
      )}

      <div
        className="atlas-inset mt-2.5 flex h-[4lh] items-end overflow-hidden rounded-xl px-2.5 py-1.5 font-mono text-2xs text-muted-foreground"
        style={{ maskImage: 'linear-gradient(to bottom, rgba(0,0,0,0.45), black 35%)' }}
      >
        {hasLines ? (
          <pre className="overflow-hidden whitespace-pre leading-snug">{lines.join('\n')}</pre>
        ) : (
          <span className="text-[11px] italic text-muted-foreground/50">En attente de sortie…</span>
        )}
      </div>

      {sparklines && values.length >= 4 && (
        <svg
          aria-label="Activité récente"
          role="img"
          viewBox={`0 0 ${values.length - 1} 20`}
          preserveAspectRatio="none"
          className="mt-2.5 h-5 w-full"
        >
          <defs>
            <linearGradient id={sparkId} x1="0" x2="0" y1="0" y2="1">
              <stop offset="0%" stopColor={accentColor} stopOpacity="0.28" />
              <stop offset="100%" stopColor={accentColor} stopOpacity="0" />
            </linearGradient>
          </defs>
          <polygon
            points={`0,20 ${values.map((v, i) => `${i},${19 - (v / max) * 18}`).join(' ')} ${values.length - 1},20`}
            fill={`url(#${sparkId})`}
          />
          <polyline
            points={values.map((v, i) => `${i},${19 - (v / max) * 18}`).join(' ')}
            fill="none"
            stroke={accentColor}
            strokeWidth="1.25"
            vectorEffect="non-scaling-stroke"
          />
        </svg>
      )}
    </div>
  )

  if (onRelease) {
    return (
      <div
        data-tone={status === 'error' || status === 'waiting' ? status : undefined}
        className="atlas-surface atlas-card-interactive relative flex h-full w-full flex-col justify-between p-4"
      >
        <button ref={ref} type="button" onClick={onSelect} className="ui-focus-ring flex w-full items-start text-left">
          {cardBody}
        </button>
        <OwnerPicker
          hostId={session.host}
          session={session.name}
          ownerName={resolvedOwner}
          testId="session-owner-badge"
          className="absolute right-4 top-11"
        />
        <div className="mt-3 flex items-center justify-between gap-2 border-t border-border/60 pt-2">
          <SessionAgentsBadge hostId={session.host} session={session.name} />
          <Button type="button" variant="secondary" size="sm" onClick={onRelease} className="ml-auto">
            Libérer
          </Button>
        </div>
      </div>
    )
  }

  return (
    <div className="relative h-full">
      <button
        ref={ref}
        type="button"
        onClick={onSelect}
        data-tone={status === 'error' || status === 'waiting' ? status : undefined}
        className={`atlas-surface atlas-card-interactive ui-focus-ring flex h-full w-full items-start p-4 text-left ${showsSubAgents ? 'pb-12' : ''}`}
      >
        {cardBody}
      </button>
      <OwnerPicker
        hostId={session.host}
        session={session.name}
        ownerName={resolvedOwner}
        testId="session-owner-badge"
        className="absolute right-4 top-11"
      />
      <SessionAgentsBadge hostId={session.host} session={session.name} className="absolute bottom-3 left-4" />
    </div>
  )
}
