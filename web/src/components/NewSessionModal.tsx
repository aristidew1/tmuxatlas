import { useState, useEffect, useMemo, useRef } from 'react'
import { Folder, Search, Sparkles } from 'lucide-react'
import type { Host } from '../hooks/useHosts'
import { useCLIQuotas } from '../hooks/useCLIQuotas'
import { useHostLabel } from '../lib/hostLabel'
import { getBrandStorage, setBrandStorage } from '../lib/brandStorage'
import { getAccountQuotaSummary, getCLIMeta, summarizeCLIReadiness } from '../lib/cliMeta'
import { fetchProjectDirectories, type NewSessionAgent, type ProjectDirectory } from '../lib/sessionApi'
import { Button, Dialog } from './ui'

interface NewSessionModalProps {
  hosts: Host[]
  initialAgent?: NewSessionAgent | ''
  initialCwd?: string
  initialProfile?: string
  onCreateSession: (
    name: string,
    hostId: string,
    options?: { cwd?: string; agent?: NewSessionAgent; profile?: string },
  ) => void
  onClose: () => void
}

const agents = ['', 'claude', 'codex', 'agy', 'opencode', 'copilot'] as const
const agentLabels = ['Aucun', 'Claude', 'Codex', 'AGY', 'OpenCode', 'Copilot']

function deriveSessionName(path: string, fallbackName?: string): string {
  return (fallbackName || path.split('/').filter(Boolean).pop() || '').replace(/[.:]/g, '-')
}

export function NewSessionModal({
  hosts,
  initialAgent,
  initialCwd,
  initialProfile,
  onCreateSession,
  onClose,
}: NewSessionModalProps) {
  const hostLabel = useHostLabel()
  const { accounts: cliAccounts } = useCLIQuotas()
  const onlineHosts = hosts.filter(h => h.online)
  const [selectedHost, setSelectedHost] = useState(() => onlineHosts.find(h => h.local)?.id || onlineHosts[0]?.id || '')
  const [name, setName] = useState(() => (initialCwd ? deriveSessionName(initialCwd) : ''))
  const [cwd, setCwd] = useState(() => initialCwd ?? (getBrandStorage('new-session-directory') || ''))
  const [dirFilter, setDirFilter] = useState('')
  const [agent, setAgent] = useState<(typeof agents)[number]>(() => {
    if (initialAgent !== undefined) {
      return agents.find(value => value === initialAgent) || ''
    }
    const saved = getBrandStorage('new-session-agent')
    return agents.find(value => value === saved) || ''
  })
  const [profile, setProfile] = useState(() => initialProfile || '')
  const [directories, setDirectories] = useState<ProjectDirectory[]>([])
  const inputRef = useRef<HTMLInputElement>(null)

  useEffect(() => {
    if (!onlineHosts.some(host => host.id === selectedHost))
      setSelectedHost(onlineHosts.find(host => host.local)?.id || onlineHosts[0]?.id || '')
  }, [hosts, selectedHost])

  useEffect(() => {
    setDirectories([])
    if (!selectedHost) return
    const controller = new AbortController()
    fetchProjectDirectories(selectedHost, controller.signal)
      .then(result => {
        if (!controller.signal.aborted) setDirectories(result)
      })
      .catch(() => {})
    return () => controller.abort()
  }, [selectedHost])

  const readinessByCli = useMemo(() => {
    const map = new Map<string, ReturnType<typeof summarizeCLIReadiness>[number]>()
    if (cliAccounts.length === 0) return map
    for (const item of summarizeCLIReadiness(cliAccounts)) {
      map.set(item.cli, item)
    }
    return map
  }, [cliAccounts])

  const matchingProfiles = useMemo(() => {
    if (!agent || (agent !== 'claude' && agent !== 'codex' && agent !== 'agy')) return []
    return cliAccounts
      .filter(a => a.cli === agent && a.connected)
      .map(account => ({ account, quota: getAccountQuotaSummary(account) }))
      .sort((a, b) => (a.quota.maxUsedPercent ?? 50) - (b.quota.maxUsedPercent ?? 50))
  }, [agent, cliAccounts])

  useEffect(() => {
    if (!profile) return
    if (!matchingProfiles.some(item => item.account.id === profile)) {
      setProfile('')
    }
  }, [matchingProfiles, profile])

  const filteredDirectories = useMemo(() => {
    const q = dirFilter.trim().toLowerCase()
    if (!q) return directories
    return directories.filter(d => d.name.toLowerCase().includes(q) || d.path.toLowerCase().includes(q))
  }, [dirFilter, directories])

  const handleSubmit = () => {
    if (!name.trim() || !selectedHost) return
    setBrandStorage('new-session-directory', cwd.trim())
    setBrandStorage('new-session-agent', agent)
    onCreateSession(name.trim(), selectedHost, {
      ...(cwd.trim() && { cwd: cwd.trim() }),
      ...(agent && { agent }),
      ...(agent && profile && { profile }),
    })
  }
  const chooseDirectory = (directory: ProjectDirectory) => {
    setCwd(directory.path)
    setName(current => current || deriveSessionName(directory.path, directory.name))
  }

  return (
    <Dialog
      open
      onOpenChange={open => {
        if (!open) onClose()
      }}
      title="Nouvelle session"
      description="Créez une session tmux sur un hôte disponible."
      initialFocusRef={inputRef}
      footer={
        <>
          <Button variant="secondary" onClick={onClose}>
            Annuler
          </Button>
          <Button variant="primary" onClick={handleSubmit} disabled={!name.trim() || !selectedHost}>
            Créer
          </Button>
        </>
      }
    >
      {onlineHosts.length === 0 && (
        <p role="alert" className="mb-3 text-xs text-warning">
          Aucun hôte n’est disponible pour le moment : impossible de créer une session.
        </p>
      )}
      <div
        className="space-y-4"
        onKeyDown={event => {
          if (event.key === 'Enter' && event.target instanceof HTMLInputElement) {
            event.preventDefault()
            handleSubmit()
          }
        }}
      >
        <label className="block text-xs text-muted-foreground">
          Nom de la session
          <input
            ref={inputRef}
            value={name}
            onChange={e => setName(e.target.value)}
            placeholder="Nom de la session"
            className="mt-1 min-h-11 w-full rounded-lg border border-border bg-input px-3 text-sm text-foreground ui-focus-ring"
          />
        </label>
        {onlineHosts.length > 1 && (
          <label className="block text-xs text-muted-foreground">
            Hôte
            <select
              value={selectedHost}
              onChange={e => setSelectedHost(e.target.value)}
              className="mt-1 min-h-11 w-full rounded-lg border border-border bg-input px-3 text-sm text-foreground ui-focus-ring"
            >
              {onlineHosts.map(h => (
                <option key={h.id} value={h.id} title={h.id}>
                  {hostLabel(h.id, h.name === h.id ? 'Hôte' : h.name)}
                  {h.local ? ' (local)' : ''}
                </option>
              ))}
            </select>
          </label>
        )}
        <label className="block text-xs text-muted-foreground">
          Dossier
          <input
            value={cwd}
            onChange={e => setCwd(e.target.value)}
            placeholder="Chemin du dossier (facultatif)"
            className="mt-1 min-h-11 w-full rounded-lg border border-border bg-input px-3 font-mono text-sm text-foreground ui-focus-ring"
          />
        </label>
        {directories.length > 0 && (
          <div className="space-y-1.5 rounded-lg border border-border/60 bg-input/40 p-2">
            {directories.length > 5 && (
              <div className="relative">
                <Search size={12} aria-hidden className="absolute left-2.5 top-1/2 -translate-y-1/2 text-muted-foreground" />
                <input
                  type="search"
                  value={dirFilter}
                  onChange={e => setDirFilter(e.target.value)}
                  placeholder="Filtrer les projets…"
                  aria-label="Filtrer les dossiers"
                  className="h-8 w-full rounded-md border border-border/70 bg-input pl-7 pr-2 text-xs text-foreground ui-focus-ring"
                />
              </div>
            )}
            <div aria-label="Suggestions de dossiers" className="max-h-36 overflow-y-auto">
              {filteredDirectories.map(directory => (
                <button
                  type="button"
                  key={directory.path}
                  onClick={() => chooseDirectory(directory)}
                  title={directory.path}
                  className="flex min-h-11 w-full items-center gap-2 truncate rounded-md px-2.5 text-left text-sm hover:bg-muted ui-focus-ring md:min-h-9"
                >
                  <Folder size={13} aria-hidden className="shrink-0 text-primary" />
                  <span className="font-medium text-foreground">{directory.name}</span>
                  <span className="truncate font-mono text-xs text-muted-foreground">{directory.path}</span>
                </button>
              ))}
            </div>
          </div>
        )}
        <fieldset>
          <legend className="mb-2 text-xs text-muted-foreground">Agent</legend>
          <div className="grid grid-cols-3 gap-1.5 rounded-xl border border-border/60 bg-muted/70 p-1.5">
            {agents.map((value, index) => {
              const selected = agent === value
              const meta = value ? getCLIMeta(value) : null
              const readiness = value ? readinessByCli.get(value) : undefined
              const used = readiness?.bestQuota?.maxUsedPercent
              return (
                <button
                  type="button"
                  key={value}
                  aria-pressed={selected}
                  onClick={() => {
                    setAgent(value)
                    if (value !== agent) setProfile('')
                  }}
                  className={`flex min-h-11 flex-col items-start justify-center rounded-lg border px-2.5 py-1.5 text-left text-xs transition-all ui-focus-ring ${
                    selected
                      ? 'border-primary/50 bg-background text-primary shadow-sm'
                      : 'border-transparent text-muted-foreground hover:bg-card/60 hover:text-foreground'
                  }`}
                >
                  <span className="flex w-full items-center justify-between gap-1 font-medium">
                    <span className="flex items-center gap-1.5">
                      {meta && (
                        <span
                          className="h-1.5 w-1.5 shrink-0 rounded-full"
                          style={{ background: meta.color }}
                          aria-hidden="true"
                        />
                      )}
                      {agentLabels[index]}
                    </span>
                    {readiness && readiness.connected > 0 && (
                      <span className="font-mono text-[10px] tabular-nums text-muted-foreground">
                        {used !== null && used !== undefined ? `${Math.round(used)}%` : `${readiness.available}`}
                      </span>
                    )}
                  </span>
                </button>
              )
            })}
          </div>
        </fieldset>

        {matchingProfiles.length > 0 && (
          <label className="block text-xs text-muted-foreground">
            <span className="inline-flex items-center gap-1">
              <Sparkles size={11} aria-hidden className="text-primary" />
              Compte CLI (facultatif)
            </span>
            <select
              value={profile}
              onChange={e => setProfile(e.target.value)}
              className="mt-1 min-h-11 w-full rounded-lg border border-border bg-input px-3 text-sm text-foreground ui-focus-ring"
            >
              <option value="">Par défaut (lancement direct)</option>
              {matchingProfiles.map(({ account, quota }, idx) => (
                <option key={account.id} value={account.id}>
                  {account.name}
                  {account.person && account.person !== account.name ? ` (${account.person})` : ''}
                  {quota.maxUsedPercent !== null ? ` — ${Math.round(quota.maxUsedPercent)}% utilisé` : ''}
                  {idx === 0 ? ' · Recommandé' : ''}
                </option>
              ))}
            </select>
          </label>
        )}
      </div>
    </Dialog>
  )
}
