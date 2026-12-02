import { useEffect, useState } from 'react'
import { ArrowUp, Check, Folder, FolderPlus, Home } from 'lucide-react'
import { Button } from '../ui'
import { breadcrumbs, dirname, filesApi, isDirectory, joinPath, type Listing } from '../files/filesApi'

/** A small folder browser on the file explorer's API: navigate, pick, or name a new folder. */
export function FolderPicker({ start, onPick, onClose }: { start: string; onPick: (path: string) => void; onClose: () => void }) {
  const [path, setPath] = useState(start.startsWith('/') ? start : '')
  const [listing, setListing] = useState<Listing | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [showHidden, setShowHidden] = useState(false)
  const [newName, setNewName] = useState('')

  useEffect(() => {
    const ctrl = new AbortController()
    setError(null)
    filesApi
      .list(path, ctrl.signal)
      .then(l => {
        setListing(l)
        if (!path) setPath(l.path)
      })
      .catch(err => {
        if (ctrl.signal.aborted) return
        // A path typed by hand may not exist yet: fall back to its parent.
        if (path && path !== '/') setPath(dirname(path))
        else setError(err instanceof Error ? err.message : 'Dossier illisible.')
      })
    return () => ctrl.abort()
  }, [path])

  const current = listing?.path ?? path
  const folders = (listing?.entries ?? []).filter(e => isDirectory(e) && (showHidden || !e.hidden)).sort((a, b) => a.name.localeCompare(b.name))
  const validName = /^[^/\0]+$/.test(newName.trim()) && newName.trim() !== '.' && newName.trim() !== '..'

  return (
    <div className="space-y-2 rounded-lg border border-border bg-background/60 p-2" role="group" aria-label="Choisir un dossier">
      <div className="flex flex-wrap items-center gap-1 text-[11px]">
        <button type="button" onClick={() => listing && setPath(listing.home)} title="Dossier personnel" aria-label="Dossier personnel" className="ui-focus-ring rounded p-1 text-muted-foreground hover:bg-secondary hover:text-foreground">
          <Home size={12} />
        </button>
        <button type="button" disabled={current === '/'} onClick={() => setPath(dirname(current))} title="Dossier parent" aria-label="Dossier parent" className="ui-focus-ring rounded p-1 text-muted-foreground hover:bg-secondary hover:text-foreground disabled:opacity-40">
          <ArrowUp size={12} />
        </button>
        <span className="flex min-w-0 flex-1 flex-wrap items-center font-mono">
          {breadcrumbs(current).map((c, i) => (
            <span key={c.path} className="flex items-center">
              {i > 1 && <span className="text-muted-foreground">/</span>}
              <button type="button" onClick={() => setPath(c.path)} className="ui-focus-ring rounded px-0.5 text-muted-foreground hover:text-foreground">
                {c.name}
              </button>
            </span>
          ))}
        </span>
        <label className="flex cursor-pointer items-center gap-1 text-muted-foreground">
          <input type="checkbox" checked={showHidden} onChange={e => setShowHidden(e.target.checked)} />
          cachés
        </label>
      </div>

      <ul className="max-h-48 overflow-y-auto rounded-md border border-border/60" aria-label="Sous-dossiers">
        {error && <li className="px-2.5 py-2 text-destructive">{error}</li>}
        {!error && folders.length === 0 && <li className="px-2.5 py-2 text-muted-foreground">Aucun sous-dossier.</li>}
        {folders.map(f => (
          <li key={f.path}>
            <button type="button" onClick={() => setPath(f.path)} className="ui-focus-ring flex w-full items-center gap-2 px-2.5 py-1.5 text-left text-xs text-foreground hover:bg-secondary">
              <Folder size={13} className="shrink-0 text-primary" />
              <span className="truncate">{f.name}</span>
            </button>
          </li>
        ))}
      </ul>
      {listing?.truncated && <p className="text-[10px] text-muted-foreground">Liste tronquée.</p>}

      <div className="flex flex-wrap items-center gap-2">
        <input
          id="autoloop-new-folder"
          value={newName}
          onChange={e => setNewName(e.target.value)}
          placeholder="Nouveau dossier ici"
          aria-label="Nom d’un nouveau dossier"
          className="min-w-0 flex-1 rounded-md border border-border bg-input px-2 py-1 text-xs text-foreground outline-none placeholder:text-muted-foreground focus:border-primary"
        />
        <Button size="sm" variant="ghost" disabled={!validName} onClick={() => onPick(joinPath(current, newName.trim()))} leadingIcon={<FolderPlus size={13} />}>
          Nouveau
        </Button>
        <Button size="sm" variant="ghost" onClick={onClose}>
          Fermer
        </Button>
        <Button size="sm" variant="primary" disabled={!current} onClick={() => onPick(current)} leadingIcon={<Check size={13} />}>
          Choisir ce dossier
        </Button>
      </div>
    </div>
  )
}
