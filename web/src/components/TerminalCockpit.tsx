import { useRef, useState, type ReactNode } from 'react'
import {
  ArrowDown,
  ArrowLeft,
  ArrowRightLeft,
  Bell,
  ChevronDown,
  Clipboard,
  Copy,
  Folder,
  FolderOpen,
  Maximize,
  Mic,
  MoreHorizontal,
  Search,
  Sparkles,
  Zap,
  ZoomIn,
  ZoomOut,
} from 'lucide-react'
import { OwnerPicker } from './OwnerPicker'
import { SessionAgentsBadge } from './agents/agentSummary'
import { IconButton, Menu, MenuItem, Sheet, StatusIcon, StatusPill, Tooltip } from './ui'
import type { MicState } from '../hooks/useMicStream'
import { useCLIQuotas } from '../hooks/useCLIQuotas'
import { findLiveAccountForSession, getAccountQuotaSummary, getCLIMeta } from '../lib/cliMeta'
import type { TerminalWorkspaceConnectionState } from '../state/terminalConnection'
import { workspaceStatusLabel, type WorkspaceStatus } from '../workspace/model'

export interface TerminalCockpitMic {
  state: MicState
  error: string
}
interface Props {
  hostLabel: string
  sessionName: string
  ownerName?: string | null
  hostId?: string
  activeAgent?: string
  projectName?: string | null
  windowLabel?: string
  paneLabel?: string
  toolStatus?: string
  connectionState: TerminalWorkspaceConnectionState
  sessionStatus?: WorkspaceStatus
  canCopy: boolean
  canPaste: boolean
  showScrollToBottom: boolean
  fullscreen?: boolean
  zenMode?: boolean
  mic?: TerminalCockpitMic
  onSearch: () => void
  onCopy: () => void
  onPaste: () => void
  onFontSize: (delta: number) => void
  onScrollToBottom: () => void
  onSendSnippet?: (command: string) => void
  onToggleFullscreen?: () => void
  onToggleZen?: () => void
  onMore: (button: HTMLButtonElement) => void
  /** Opens the session drawer to switch session (phone layout). */
  onBackToSessions?: () => void
  /** Leaves the terminal for the home page and its navigation (phone layout). */
  onHome?: () => void
  /** Switches between the terminal and the session files (phone layout). */
  onToggleFiles?: () => void
  onSwitchConversation?: () => void
  filesOpen?: boolean
  onPreviousSession?: () => void
  onNextSession?: () => void
  attentionCount?: number
  onOpenAlerts?: () => void
}
const labels: Record<TerminalWorkspaceConnectionState, string> = {
  connecting: 'Connexion',
  rehydrating: 'Synchronisation',
  connected: 'Connecté',
  reconnecting: 'Reconnexion',
  'hub-offline': 'Hub hors ligne',
  'agent-offline': 'Agent hors ligne',
  'session-ended': 'Session terminée',
  'auth-required': 'Connexion requise',
  'reload-required': 'Actualisation requise',
}

const QUICK_SNIPPETS = [
  { label: 'git status', command: 'git status' },
  { label: 'git diff --stat', command: 'git diff --stat' },
  { label: 'Audit diff & risques', command: 'Analyse git diff et signale les régressions potentielles.' },
  { label: 'Lancer tests & fix', command: 'Lance la suite de tests du projet et corrige toute erreur trouvée.' },
  { label: '/compact', command: '/compact' },
  { label: '/status', command: '/status' },
  { label: 'Préparer handoff CLI', command: 'Résume l’état exact, les fichiers modifiés et la prochaine étape.' },
  { label: '/clear', command: '/clear' },
] as const

export function TerminalCockpit(p: Props) {
  const [sheet, setSheet] = useState(false)
  const [offset, setOffset] = useState(0)
  const [dragging, setDragging] = useState(false)
  const touch = useRef<{ x: number; y: number } | null>(null)
  const { accounts: cliAccounts } = useCLIQuotas()
  const activeCliMeta = p.activeAgent ? getCLIMeta(p.activeAgent) : null
  const liveAccount = findLiveAccountForSession(cliAccounts, p.sessionName, p.activeAgent)
  const liveQuota = liveAccount ? getAccountQuotaSummary(liveAccount) : null
  const remainingPercent = liveQuota?.remainingPercent
  const lowQuota = remainingPercent !== null && remainingPercent !== undefined && remainingPercent <= 15

  const action = (label: string, icon: ReactNode, onClick?: () => void, disabled?: boolean) => (
    <Tooltip content={label}>
      <IconButton aria-label={label} size="sm" disabled={disabled} onClick={onClick}>
        {icon}
      </IconButton>
    </Tooltip>
  )
  const actions = [
    { label: 'Rechercher', icon: Search, run: p.onSearch },
    { label: 'Copier', icon: Copy, run: p.onCopy, disabled: !p.canCopy },
    { label: 'Coller', icon: Clipboard, run: p.onPaste, disabled: !p.canPaste },
    { label: 'Réduire la taille', icon: ZoomOut, run: () => p.onFontSize(-1) },
    { label: 'Augmenter la taille', icon: ZoomIn, run: () => p.onFontSize(1) },
    { label: p.fullscreen ? 'Quitter le plein écran' : 'Plein écran', icon: Maximize, run: p.onToggleFullscreen },
    { label: p.zenMode ? 'Quitter Zen' : 'Zen', icon: Sparkles, run: p.onToggleZen },
    { label: 'Nouvelle sortie', icon: ArrowDown, run: p.showScrollToBottom ? p.onScrollToBottom : undefined },
  ]
  return (
    <>
      <div
        className="terminal-cockpit terminal-cockpit__header flex h-11 shrink-0 items-center gap-1.5 border-b border-border/70 bg-card/90 px-2.5 text-sm"
        style={{
          borderTop: activeCliMeta ? `2px solid color-mix(in oklch, ${activeCliMeta.color} 55%, transparent)` : undefined,
          transform: `translateX(${offset}px)`,
          opacity: offset ? 0.75 : 1,
          transition: dragging ? 'none' : 'transform var(--motion-fast), opacity var(--motion-fast)',
        }}
        onTouchStart={event => {
          const point = event.touches[0]
          if (point) {
            touch.current = { x: point.clientX, y: point.clientY }
            setDragging(true)
          }
        }}
        onTouchMove={event => {
          const point = event.touches[0]
          const start = touch.current
          if (!point || !start) return
          const dx = point.clientX - start.x
          if (Math.abs(dx) > Math.abs(point.clientY - start.y) * 1.3) setOffset(Math.max(-48, Math.min(48, dx * 0.4)))
        }}
        onTouchCancel={() => {
          touch.current = null
          setDragging(false)
          setOffset(0)
        }}
        onTouchEnd={event => {
          const point = event.changedTouches[0]
          const start = touch.current
          touch.current = null
          setDragging(false)
          setOffset(0)
          if (!point || !start) return
          const dx = point.clientX - start.x
          const dy = point.clientY - start.y
          if (Math.abs(dx) >= 60 && Math.abs(dx) > Math.abs(dy) * 1.3) {
            ;(dx > 0 ? p.onPreviousSession : p.onNextSession)?.()
          }
        }}
      >
        <div className="md:hidden">
          {p.onHome && action('Retour à l’accueil', <ArrowLeft size={18} />, p.onHome)}
        </div>
        <div className="flex min-w-0 flex-1 items-center gap-2 overflow-hidden">
          <span className="hidden truncate text-muted-foreground md:inline">{p.hostLabel} /</span>
          {p.onBackToSessions ? (
            <>
              <button
                type="button"
                aria-label={`Changer de session (actuelle : ${p.sessionName})`}
                title="Changer de session"
                onClick={p.onBackToSessions}
                className="ui-focus-ring -ml-1 flex min-h-11 min-w-0 items-center gap-1 rounded px-1 md:hidden"
              >
                <span className="truncate font-semibold">{p.sessionName}</span>
                <ChevronDown size={16} aria-hidden className="shrink-0 text-muted-foreground" />
              </button>
              <span className="hidden truncate font-semibold md:inline">{p.sessionName}</span>
            </>
          ) : (
            <span className="truncate font-semibold">{p.sessionName}</span>
          )}
          {p.projectName && p.projectName !== p.sessionName && (
            <span className="hidden items-center gap-1 rounded border border-border/60 bg-input/75 px-1.5 py-0.5 font-mono text-[11px] text-muted-foreground lg:inline-flex">
              <Folder size={10} aria-hidden />
              <span className="max-w-32 truncate">{p.projectName}</span>
            </span>
          )}
          {activeCliMeta && (
            <span
              className="atlas-cli-chip hidden sm:inline-flex"
              style={{ '--cli-color': activeCliMeta.color } as React.CSSProperties}
            >
              {activeCliMeta.shortLabel}
            </span>
          )}
          {liveAccount && (
            <span
              className={`hidden shrink-0 items-center gap-1.5 whitespace-nowrap rounded-full border px-2 py-0.5 text-[11px] font-medium tabular-nums lg:inline-flex ${
                liveQuota?.tier === 'critical'
                  ? 'border-destructive/45 bg-destructive/12 text-destructive'
                  : liveQuota?.tier === 'warning'
                    ? 'border-warning/45 bg-warning/12 text-warning'
                    : 'border-border/70 bg-input/70 text-muted-foreground'
              }`}
              title={`Compte actif : ${liveAccount.name}`}
            >
              <span className="max-w-28 truncate text-foreground">{liveAccount.name}</span>
              {remainingPercent !== null && remainingPercent !== undefined && (
                <span className="font-mono">{Math.round(remainingPercent)}% libre</span>
              )}
            </span>
          )}
          <OwnerPicker
            hostId={p.hostId ?? ''}
            session={p.sessionName}
            ownerName={p.ownerName}
            testId="terminal-owner-badge"
          />
          {p.sessionStatus && (
            <>
              <StatusIcon status={p.sessionStatus} className="md:hidden" />
              <span className="hidden md:inline-flex">
                <StatusPill status={p.sessionStatus}>{workspaceStatusLabel(p.sessionStatus)}</StatusPill>
              </span>
            </>
          )}
          <SessionAgentsBadge hostId={p.hostId} session={p.sessionName} variant="link" />
          {p.connectionState !== 'connected' && (
            <span
              role="status"
              title={labels[p.connectionState]}
              aria-label={labels[p.connectionState]}
              className="hidden h-2 w-2 shrink-0 rounded-full bg-warning md:inline-block"
            />
          )}
        </div>
        {p.mic?.error && (
          <span role="alert" className="truncate text-xs text-destructive">
            {p.mic.error}
          </span>
        )}
        {p.showScrollToBottom && (
          <button type="button" onClick={p.onScrollToBottom} className="hidden shrink-0 text-xs text-primary md:block">
            Nouvelle sortie <ArrowDown size={14} className="inline" />
          </button>
        )}
        <div className="hidden items-center gap-1 md:flex">
          {p.mic && p.mic.state !== 'off' && (
            <span role="status" aria-label="Micro ouvert pour la dictée" title="Micro ouvert pour la dictée" className="grid h-8 w-8 place-items-center text-success">
              <Mic size={16} aria-hidden />
            </span>
          )}
          {p.onSwitchConversation && (
            <Tooltip content={lowQuota ? 'Quota faible — changer de compte ou de CLI' : 'Changer de compte ou de CLI'}>
              <button
                type="button"
                aria-label="Changer de compte ou de CLI"
                onClick={p.onSwitchConversation}
                className={`ui-focus-ring inline-flex h-8 shrink-0 items-center gap-1 whitespace-nowrap rounded-md border px-2 text-xs font-medium transition-colors ${
                  lowQuota
                    ? 'border-warning/50 bg-warning/12 text-warning hover:bg-warning/20'
                    : 'border-border/70 bg-secondary/50 text-foreground hover:border-primary/40 hover:bg-secondary'
                }`}
              >
                <ArrowRightLeft size={13} aria-hidden />
                <span className="hidden xl:inline">Switch</span>
              </button>
            </Tooltip>
          )}
          {p.onSendSnippet && (
            <Menu
              label="Actions rapides CLI"
              trigger={
                <span className="flex h-8 w-8 items-center justify-center rounded-md text-muted-foreground hover:bg-secondary hover:text-foreground">
                  <Zap size={15} aria-hidden />
                </span>
              }
            >
              <div className="px-2.5 pb-1 pt-0.5 text-[10px] font-semibold uppercase tracking-wider text-muted-foreground">
                Commandes rapides
              </div>
              {QUICK_SNIPPETS.map(snippet => (
                <MenuItem key={snippet.command} onSelect={() => p.onSendSnippet?.(snippet.command)}>
                  <span className="font-mono text-xs">{snippet.label}</span>
                </MenuItem>
              ))}
            </Menu>
          )}
          {action('Rechercher', <Search size={16} />, p.onSearch)}
          {action('Copier', <Copy size={16} />, p.onCopy, !p.canCopy)}
          {action('Coller', <Clipboard size={16} />, p.onPaste, !p.canPaste)}
          {p.onToggleFullscreen && action('Plein écran', <Maximize size={16} />, p.onToggleFullscreen)}
          {p.onToggleZen && action('Zen', <Sparkles size={16} />, p.onToggleZen)}
          <Tooltip content="Plus">
            <IconButton aria-label="Plus" size="sm" onClick={event => p.onMore(event.currentTarget)}>
              <MoreHorizontal size={16} />
            </IconButton>
          </Tooltip>
        </div>
        <div className="flex items-center md:hidden">
          {p.onOpenAlerts && Boolean(p.attentionCount) && (
            <Tooltip content="Sessions à traiter">
              <button
                type="button"
                aria-label={`Alertes (${p.attentionCount})`}
                onClick={p.onOpenAlerts}
                className="ui-focus-ring flex min-h-11 min-w-11 items-center justify-center gap-1 rounded text-warning"
              >
                <Bell size={16} aria-hidden />
                <span className="text-xs tabular-nums">{p.attentionCount}</span>
              </button>
            </Tooltip>
          )}
          {p.onToggleFiles && (
            <Tooltip content={p.filesOpen ? 'Revenir au terminal' : 'Fichiers de la session'}>
              <button
                type="button"
                aria-label="Fichiers de la session"
                aria-pressed={Boolean(p.filesOpen)}
                onClick={p.onToggleFiles}
                className="mobile-bar-action"
              >
                <FolderOpen size={18} aria-hidden />
              </button>
            </Tooltip>
          )}
          {action('Plus', <MoreHorizontal size={18} />, () => setSheet(true))}
          {p.onSwitchConversation && action('Switch', <ArrowRightLeft size={16} aria-hidden />, p.onSwitchConversation)}
        </div>
      </div>
      <Sheet open={sheet} onOpenChange={setSheet} title="Actions du terminal" closeLabel="Fermer">
        <div className="flex flex-col">
          {actions
            .filter(item => item.run)
            .map(item => (
              <button
                key={item.label}
                type="button"
                disabled={item.disabled}
                className="flex min-h-11 items-center gap-3 text-left disabled:opacity-40"
                onClick={() => {
                  setSheet(false)
                  item.run?.()
                }}
              >
                <item.icon size={16} aria-hidden="true" />
                {item.label}
              </button>
            ))}
        </div>
      </Sheet>
    </>
  )
}
