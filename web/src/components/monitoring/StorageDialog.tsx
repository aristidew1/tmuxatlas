import { ChevronRight, File, Folder, HardDrive, RefreshCw } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import { Dialog } from '../ui/Dialog'
import { formatBytes, formatClock, formatPercent } from './format'
import { A, pctTone, toneColor } from './primitives'
import type { MonitorFilesystem } from './types'

interface StorageEntry {
  name: string
  bytes: number
  directory?: boolean
  entries?: StorageEntry[]
  other?: number
}

interface StorageStatus {
  scanning: boolean
  error?: string
  scan?: {
    root: StorageEntry
    collected_at: string
    skipped?: number
  }
}

const navigationClass = 'rounded px-1 text-muted-foreground hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring'

export function StorageDialog({ filesystem, onClose }: { filesystem: MonitorFilesystem; onClose: () => void }) {
  const [status, setStatus] = useState<StorageStatus | null>(null)
  const [problem, setProblem] = useState('')
  const [request, setRequest] = useState(0)
  const [path, setPath] = useState<string[]>([])
  const heading = useRef<HTMLHeadingElement>(null)
  const navigationPending = useRef(false)

  useEffect(() => {
    const controller = new AbortController()
    let timer: ReturnType<typeof setTimeout>

    const load = async (refresh = false) => {
      try {
        const response = await fetch(`/api/monitor/storage${refresh ? '?refresh=1' : ''}`, { signal: controller.signal })
        if (!response.ok) throw new Error('storage request failed')
        const next: StorageStatus = await response.json()
        if (controller.signal.aborted) return
        setStatus(next)
        if (next.scanning) timer = setTimeout(() => void load(), 1200)
      } catch {
        if (!controller.signal.aborted) setProblem('Impossible de récupérer le détail du disque.')
      }
    }

    void load(request > 0)
    return () => {
      controller.abort()
      clearTimeout(timer)
    }
  }, [request])

  useEffect(() => {
    if (navigationPending.current) {
      heading.current?.focus()
      navigationPending.current = false
    }
  }, [path])

  const navigate = (next: string[]) => {
    navigationPending.current = true
    setPath(next)
  }
  const refresh = () => {
    setProblem('')
    setStatus(previous => ({ scan: previous?.scan, scanning: true }))
    setRequest(previous => previous + 1)
  }

  const scan = status?.scan
  let current = scan?.root
  const breadcrumb: string[] = []
  for (const name of path) {
    const child = current?.entries?.find(entry => entry.name === name && entry.directory && entry.entries?.length)
    if (!child) break
    current = child
    breadcrumb.push(name)
  }
  const currentPath = '/' + breadcrumb.join('/')
  const { total, used, available, percent } = filesystem
  const reserved = Math.max(0, total - used - available)
  const unassigned = scan ? Math.max(0, used - scan.root.bytes) : 0
  const occupiedColor = percent >= 80 ? toneColor[pctTone(percent, 80, 90)] : A
  const busy = !problem && (!status || status.scanning)
  const message = problem || status?.error
  const share = (bytes: number, base: number) => base > 0 ? Math.min(100, bytes / base * 100) : 0

  return (
    <Dialog
      open
      onOpenChange={onClose}
      title="Espace disque /"
      className="storage-dialog"
    >
      <section aria-label="Utilisation du disque" className="rounded-xl border border-border bg-card p-4 sm:p-5">
        <div className="flex flex-wrap items-start justify-between gap-2">
          <div>
            <p className="text-xs font-medium text-muted-foreground">Espace occupé</p>
            <p className="mt-1 flex flex-wrap items-baseline gap-x-2 tabular-nums">
              <strong className="text-2xl font-semibold tracking-tight text-foreground sm:text-3xl">{formatBytes(used)}</strong>
              <span className="text-xs text-muted-foreground">sur {formatBytes(total)}</span>
            </p>
          </div>
          <span className="inline-flex items-center gap-1.5 rounded-md border border-border px-2 py-1 text-xs font-medium tabular-nums">
            <HardDrive size={14} aria-hidden="true" /> {formatPercent(percent)}
          </span>
        </div>
        <div aria-hidden="true" className="mt-4 flex h-2.5 overflow-hidden rounded-full bg-secondary">
          <div style={{ width: `${share(used, total)}%`, background: occupiedColor }} />
          {reserved > 0 && <div className="ml-auto bg-muted-foreground/55" style={{ width: `${share(reserved, total)}%` }} />}
        </div>
        <div className="mt-3 flex flex-wrap gap-x-4 gap-y-1 text-xs text-muted-foreground">
          <span>{formatBytes(available)} disponibles</span>
          {reserved > 0 && <span>{formatBytes(reserved)} réservés</span>}
        </div>
      </section>

      <section className="mt-5" aria-labelledby="storage-folders-title">
        <div className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1">
          <h3 id="storage-folders-title" className="text-sm font-semibold text-foreground">Éléments les plus volumineux</h3>
          <button
            type="button"
            onClick={refresh}
            disabled={busy}
            className="inline-flex items-center gap-1.5 rounded-md px-2 py-1 text-xs font-medium text-muted-foreground hover:bg-secondary hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:opacity-60"
          >
            <RefreshCw size={13} aria-hidden="true" className={busy ? 'motion-safe:animate-spin' : undefined} />
            Actualiser
          </button>
        </div>
        {busy && <p role="status" className="mt-2 text-xs text-muted-foreground">Analyse du disque en cours…</p>}
        {message && <p role="alert" className="mt-2 text-xs text-muted-foreground">{message}</p>}

        {current && (
          <>
            <nav aria-label="Chemin du dossier" className="mt-2 flex flex-wrap items-center gap-1 break-all font-mono text-xs">
              {breadcrumb.length ? (
                <button type="button" className={navigationClass} onClick={() => navigate([])} aria-label="Racine /">/</button>
              ) : (
                <span aria-current="location" className="px-1">/</span>
              )}
              {breadcrumb.map((name, index) => (
                <span key={index} className="inline-flex max-w-full items-center gap-1">
                  <ChevronRight size={12} aria-hidden="true" className="shrink-0 text-muted-foreground" />
                  {index === breadcrumb.length - 1 ? (
                    <span aria-current="location" className="px-1">{name}</span>
                  ) : (
                    <button type="button" className={navigationClass} onClick={() => navigate(path.slice(0, index + 1))}>
                      {name}
                    </button>
                  )}
                </span>
              ))}
            </nav>

            <h4 ref={heading} tabIndex={-1} className="sr-only">Contenu de {currentPath}</h4>
            <ul aria-label={`Taille des éléments dans ${currentPath}`} className="mt-2 divide-y divide-border overflow-hidden rounded-lg border border-border">
              {current.entries?.map(entry => {
                const Icon = entry.directory ? Folder : File
                const ratio = share(entry.bytes, current.bytes)
                const drillDown = entry.entries?.length
                const line = (
                  <>
                    <Icon size={17} aria-hidden="true" className="mt-0.5 shrink-0 text-muted-foreground" />
                    <div className="min-w-0 flex-1">
                      <div className="flex items-baseline justify-between gap-2">
                        <span title={entry.name} className="truncate font-mono text-xs font-medium">{entry.name}</span>
                        <span className="shrink-0 whitespace-nowrap text-xs font-semibold tabular-nums">{formatBytes(entry.bytes)}</span>
                      </div>
                      <div className="mt-1 flex items-center gap-2">
                        <div aria-hidden="true" className="h-1.5 min-w-0 flex-1 overflow-hidden rounded-full bg-secondary">
                          <div className="h-full rounded-full" style={{ width: `${ratio}%`, background: A }} />
                        </div>
                        <span className="w-11 shrink-0 whitespace-nowrap text-right text-2xs tabular-nums text-muted-foreground">{formatPercent(ratio)}</span>
                      </div>
                    </div>
                    <span aria-hidden="true" className="w-4 shrink-0 self-center text-muted-foreground">
                      {drillDown ? <ChevronRight size={16} /> : null}
                    </span>
                  </>
                )
                const row = 'flex w-full items-start gap-2.5 p-3 text-left'
                return (
                  <li key={entry.name}>
                    {drillDown ? (
                      <button type="button" className={`${row} hover:bg-secondary/60 focus-visible:z-10 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring`} onClick={() => navigate([...breadcrumb, entry.name])}>
                        {line}
                      </button>
                    ) : <div className={row}>{line}</div>}
                  </li>
                )
              })}
              {!!current.other && (
                <li className="flex justify-between gap-2 px-3 py-2 text-xs text-muted-foreground">
                  <span>Autres éléments</span>
                  <span className="whitespace-nowrap tabular-nums">{formatBytes(current.other)}</span>
                </li>
              )}
            </ul>
            <div className="mt-3 space-y-1 text-xs text-muted-foreground">
              {scan && <p>Analyse à {formatClock(Date.parse(scan.collected_at), true)} · même volume uniquement</p>}
              {!!scan?.skipped && <p>Certains emplacements n’ont pas pu être lus.</p>}
              {!breadcrumb.length && unassigned > 1024 ** 2 && (
                <p>{formatBytes(unassigned)} occupés hors de l’inventaire visible, par exemple par le système de fichiers ou des fichiers encore ouverts.</p>
              )}
            </div>
          </>
        )}
      </section>
    </Dialog>
  )
}
