import { useEffect, useRef, useState } from 'react'
import {
  Columns2,
  Container,
  FolderOpen,
  Gauge,
  Home,
  KeyRound,
  Orbit,
  RefreshCw,
  Server,
  Settings,
  Shield,
  Terminal,
  type LucideIcon,
} from 'lucide-react'
import type { AccountRole } from '../hooks/useAuth'
import { AtlasMark } from './Brand'

interface AppRailProps {
  currentView: string
  role?: AccountRole | null
  attentionCount: number
  onOverview: () => void
  onTerminal?: () => void
  onWall: () => void
  onLoops?: () => void
  onMonitoring: () => void
  onAgents?: () => void
  onFiles?: () => void
  onOps?: () => void
  onSecrets?: () => void
  onAdmin?: () => void
  onSetup?: () => void
  onSettings: () => void
}

interface RailEntry {
  id: string
  label: string
  icon: LucideIcon
  active: boolean
  badge?: number
  onClick: () => void
}

export function AppRail({
  currentView,
  role,
  attentionCount,
  onOverview,
  onTerminal,
  onWall,
  onLoops,
  onMonitoring,
  onAgents,
  onFiles,
  onOps,
  onSecrets,
  onAdmin,
  onSetup,
  onSettings,
}: AppRailProps) {
  const [infraOpen, setInfraOpen] = useState(false)
  const infraRef = useRef<HTMLDivElement>(null)

  useEffect(() => {
    if (!infraOpen) return
    const onDown = (e: MouseEvent) => {
      if (infraRef.current && !infraRef.current.contains(e.target as Node)) {
        setInfraOpen(false)
      }
    }
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setInfraOpen(false)
    }
    window.addEventListener('mousedown', onDown)
    window.addEventListener('keydown', onKey)
    return () => {
      window.removeEventListener('mousedown', onDown)
      window.removeEventListener('keydown', onKey)
    }
  }, [infraOpen])

  const primaryItems: RailEntry[] = [
    {
      id: 'overview',
      label: 'Vue d’ensemble',
      icon: Home,
      active: currentView === 'overview',
      badge: attentionCount > 0 ? attentionCount : undefined,
      onClick: onOverview,
    },
    ...(onTerminal
      ? [
          {
            id: 'session',
            label: 'Terminal actif',
            icon: Terminal,
            active: currentView === 'session',
            onClick: onTerminal,
          },
        ]
      : []),
    {
      id: 'wall',
      label: 'Mur multi-CLI',
      icon: Columns2,
      active: currentView === 'wall',
      onClick: onWall,
    },
    ...(onLoops
      ? [
          {
            id: 'loops',
            label: 'Boucles',
            icon: RefreshCw,
            active: currentView === 'loops',
            onClick: onLoops,
          },
        ]
      : []),
    {
      id: 'monitoring',
      label: 'Monitoring',
      icon: Gauge,
      active: currentView === 'monitoring',
      onClick: onMonitoring,
    },
    ...(onAgents
      ? [
          {
            id: 'agents',
            label: 'Équipes d’agents',
            icon: Orbit,
            active: currentView === 'agents',
            onClick: onAgents,
          },
        ]
      : []),
  ]

  const systemEntries: Array<{ id: string; label: string; icon: LucideIcon; run: () => void }> = [
    ...(onOps ? [{ id: 'ops', label: 'Conteneurs & Ops', icon: Container, run: onOps }] : []),
    ...(onSecrets ? [{ id: 'secrets', label: 'Coffre Secrets', icon: KeyRound, run: onSecrets }] : []),
    ...(role === 'admin' && onAdmin ? [{ id: 'admin', label: 'Administration', icon: Shield, run: onAdmin }] : []),
    ...(role !== 'user' && onSetup ? [{ id: 'setup', label: 'Hôtes & Setup', icon: Server, run: onSetup }] : []),
  ]

  const infraActive = currentView === 'ops' || currentView === 'secrets' || currentView === 'admin' || currentView === 'setup'

  return (
    <aside
      aria-label="Rail de navigation"
      className="atlas-rail relative z-30 hidden w-14 shrink-0 flex-col items-center border-r border-sidebar-border/80 py-3 md:flex"
    >
      <button
        type="button"
        onClick={onOverview}
        title="TmuxAtlas V2 · Accueil"
        aria-label="Accueil Atlas"
        className="ui-focus-ring mb-4 flex h-9 w-9 items-center justify-center rounded-xl border border-primary/30 bg-primary/12 shadow-[0_0_20px_-6px_var(--primary)] transition-transform hover:scale-105"
      >
        <AtlasMark />
      </button>

      <nav className="flex flex-1 flex-col items-center gap-1.5" aria-label="Vues principales">
        {primaryItems.map(item => (
          <button
            key={item.id}
            type="button"
            onClick={() => {
              setInfraOpen(false)
              item.onClick()
            }}
            title={item.label}
            aria-label={item.label}
            aria-current={item.active ? 'page' : undefined}
            className={`ui-focus-ring relative flex h-10 w-10 items-center justify-center rounded-xl transition-all ${
              item.active
                ? 'border border-primary/35 bg-primary/14 text-primary shadow-[inset_0_1px_0_rgba(255,255,255,0.1)]'
                : 'text-muted-foreground hover:bg-sidebar-accent hover:text-foreground'
            }`}
          >
            {item.active && (
              <span className="absolute -left-2 h-5 w-1 rounded-r-full bg-primary" aria-hidden="true" />
            )}
            <item.icon size={18} aria-hidden />
            {item.badge !== undefined && (
              <span className="absolute -right-0.5 -top-0.5 flex h-4 min-w-4 items-center justify-center rounded-full bg-warning px-1 text-[10px] font-bold tabular-nums text-primary-foreground">
                {item.badge}
              </span>
            )}
          </button>
        ))}
      </nav>

      <div ref={infraRef} className="relative flex flex-col items-center gap-1.5 border-t border-sidebar-border/70 pt-3">
        {onFiles && (
          <button
            type="button"
            onClick={() => {
              setInfraOpen(false)
              onFiles()
            }}
            title="Fichiers"
            aria-label="Fichiers"
            aria-current={currentView === 'files' ? 'page' : undefined}
            className={`ui-focus-ring flex h-9 w-9 items-center justify-center rounded-xl transition-colors ${
              currentView === 'files'
                ? 'border border-primary/35 bg-primary/14 text-primary'
                : 'text-muted-foreground hover:bg-sidebar-accent hover:text-foreground'
            }`}
          >
            <FolderOpen size={17} aria-hidden />
          </button>
        )}

        {systemEntries.length > 0 && (
          <button
            type="button"
            onClick={() => setInfraOpen(open => !open)}
            title="Système & Infra (Conteneurs, Secrets, Admin)"
            aria-label="Système et infrastructure"
            aria-expanded={infraOpen}
            className={`ui-focus-ring flex h-9 w-9 items-center justify-center rounded-xl transition-colors ${
              infraOpen || infraActive
                ? 'border border-primary/35 bg-primary/14 text-primary'
                : 'text-muted-foreground hover:bg-sidebar-accent hover:text-foreground'
            }`}
          >
            <Container size={17} aria-hidden />
          </button>
        )}

        <button
          type="button"
          onClick={() => {
            setInfraOpen(false)
            onSettings()
          }}
          title="Réglages"
          aria-label="Réglages"
          aria-current={currentView === 'settings' ? 'page' : undefined}
          className={`ui-focus-ring flex h-9 w-9 items-center justify-center rounded-xl transition-colors ${
            currentView === 'settings'
              ? 'border border-primary/35 bg-primary/14 text-primary'
              : 'text-muted-foreground hover:bg-sidebar-accent hover:text-foreground'
          }`}
        >
          <Settings size={17} aria-hidden />
        </button>

        {infraOpen && systemEntries.length > 0 && (
          <div className="atlas-surface atlas-glass absolute bottom-12 left-14 z-50 w-56 rounded-xl border border-border p-1.5 text-xs shadow-2xl">
            <div className="px-2.5 py-1 text-[10px] font-semibold uppercase tracking-wider text-muted-foreground">
              Système & Infra
            </div>
            {systemEntries.map(entry => (
              <button
                key={entry.id}
                type="button"
                onClick={() => {
                  setInfraOpen(false)
                  entry.run()
                }}
                className={`flex w-full items-center gap-2 rounded-lg px-2.5 py-2 text-left transition-colors ${
                  currentView === entry.id
                    ? 'bg-primary/14 font-medium text-primary'
                    : 'text-foreground hover:bg-secondary/80'
                }`}
              >
                <entry.icon size={14} className="shrink-0 opacity-80" aria-hidden />
                {entry.label}
              </button>
            ))}
          </div>
        )}
      </div>
    </aside>
  )
}
