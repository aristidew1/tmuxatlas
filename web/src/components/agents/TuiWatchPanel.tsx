import { useEffect, useState } from 'react'
import { apiFetch } from '../../lib/api'
import { errorText, patch, queryClient, useData, write } from '../../lib/query'

/** Mirrors pkg/tuiwatch Report. */
interface VersionChange {
  version: string
  first_seen: string
}

interface CLIState {
  cli: string
  version?: string
  since?: string
  previous?: string
  history: VersionChange[]
  unread: number
}

interface Sample {
  id: string
  cli: string
  version: string
  kind: 'agent' | 'dictation' | 'quota' | 'limit' | string
  preview: string
  first_seen: string
  last_seen: string
  count: number
}

interface Report {
  clis: CLIState[]
  samples: Sample[]
}

/** Only a well-formed report is shown; anything else is an error. */
function asReport(value: unknown): Report | null {
  const r = value as Report | null
  return r && Array.isArray(r.clis) && Array.isArray(r.samples) ? r : null
}

export const TUI_WATCH = ['tui-watch', 'report'] as const

async function fetchReport(signal: AbortSignal): Promise<Report> {
  const res = await apiFetch('/api/tui-watch', { cache: 'no-store', signal })
  if (res.status === 403) throw new Error('Réservé aux administrateurs.')
  if (!res.ok) throw new Error(`Erreur HTTP ${res.status}`)
  const data = asReport(await res.json().catch(() => null))
  if (!data) throw new Error('Réponse inattendue du hub.')
  return data
}

const CLI_LABEL: Record<string, string> = { claude: 'Claude Code', codex: 'Codex', agy: 'Antigravity' }

function day(iso?: string) {
  if (!iso) return ''
  const d = new Date(iso)
  return Number.isNaN(d.getTime()) ? '' : d.toLocaleString([], { day: '2-digit', month: '2-digit', hour: '2-digit', minute: '2-digit' })
}

/**
 * CLI watch: the versions of claude, codex and agy, and the screens Atlas
 * could not read since an update, ready to become test cases.
 */
// What each kind of unread sample is.
const kindLabels: Record<string, string> = {
  agent: 'agent',
  dictation: 'dictée',
  quota: 'quota',
  limit: 'limite',
}

export function TuiWatchPanel() {
  // The server announces each change of the watch (a new version, a new unread screen): the
  // minute poll only runs while the connection is cut.
  const query = useData<Report>(TUI_WATCH, fetchReport, { poll: 60_000, retry: false })
  const report = query.data ?? null
  const error = query.isError ? errorText(query.error, 'Veille indisponible.') : null
  const [openId, setOpenId] = useState<string | null>(null)
  const [detail, setDetail] = useState<{ text: string; fixture: string } | null>(null)
  const [copied, setCopied] = useState(false)

  useEffect(() => {
    if (!openId) {
      setDetail(null)
      return
    }
    setCopied(false)
    apiFetch(`/api/tui-watch/sample?id=${encodeURIComponent(openId)}`, { cache: 'no-store' })
      .then(res => (res.ok ? res.json() : null))
      .then(data => setDetail(data ? { text: data.text, fixture: data.fixture } : null))
      .catch(() => setDetail(null))
  }, [openId])

  // The screen forgets the sample at once; a refusal brings it back.
  const remove = (id: string | null) => {
    if (!id || id === openId) setOpenId(null)
    void write<Report | null>({
      keys: [TUI_WATCH],
      scope: 'tui-watch',
      apply: () => patch<Report>(TUI_WATCH, r => ({ ...r, samples: id ? r.samples.filter(sample => sample.id !== id) : [] })),
      send: async () => {
        const res = await apiFetch('/api/tui-watch/delete', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify(id ? { id } : { all: true }),
        })
        if (!res.ok) throw new Error(`Erreur HTTP ${res.status}`)
        return asReport(await res.json().catch(() => null))
      },
      // The answer is the report after the deletion: nothing to read again.
      settled: true,
      onSaved: data => {
        if (data) queryClient.setQueryData(TUI_WATCH, data)
        else void queryClient.invalidateQueries({ queryKey: TUI_WATCH })
      },
    }).catch(() => undefined)
  }

  const copyFixture = async () => {
    if (!detail) return
    try {
      await navigator.clipboard.writeText(detail.fixture)
      setCopied(true)
    } catch {
      setCopied(false)
    }
  }

  return (
    <section aria-label="Veille des CLI" className="mt-8 flex flex-col gap-3 rounded-xl border border-border bg-card p-4">
      <div>
        <h2 className="text-sm font-medium text-foreground">Veille des CLI</h2>
        <p className="mt-0.5 max-w-2xl text-xs text-muted-foreground">
          Atlas suit la version de Claude Code, Codex et Antigravity, et garde ici les écrans qu’il n’a pas su lire (statut des agents, dictée, quotas, messages de limite). Après
          une mise à jour d’un CLI, c’est ici qu’apparaît ce qui a changé ; chaque écran se copie comme cas de test pour mettre Atlas à jour.
        </p>
      </div>
      {error && <p className="text-xs text-destructive">{error}</p>}
      {report && (
        <>
          <div className="grid gap-2 sm:grid-cols-3">
            {report.clis.map(c => (
              <div key={c.cli} className="rounded-lg border border-border bg-background/60 p-3 text-xs">
                <div className="flex items-center justify-between gap-2">
                  <span className="font-medium text-foreground">{CLI_LABEL[c.cli] ?? c.cli}</span>
                  <span className="font-mono tabular-nums text-foreground">{c.version || 'non installé'}</span>
                </div>
                {c.previous && (
                  <p className="mt-1 text-2xs text-muted-foreground">
                    Mis à jour depuis {c.previous}, le {day(c.since)}
                  </p>
                )}
                {!c.previous && c.since && <p className="mt-1 text-2xs text-muted-foreground">Suivi depuis le {day(c.since)}</p>}
                <p className={`mt-1 text-2xs ${c.unread > 0 ? 'text-warning' : 'text-muted-foreground'}`}>
                  {c.unread > 0 ? `${c.unread} écran${c.unread > 1 ? 's' : ''} non reconnu${c.unread > 1 ? 's' : ''} dans cette version` : 'Tous les écrans sont reconnus'}
                </p>
              </div>
            ))}
          </div>

          {report.samples.length > 0 ? (
            <div className="flex flex-col gap-2">
              <div className="flex items-center justify-between">
                <h3 className="text-xs font-medium text-foreground">Écrans non reconnus ({report.samples.length})</h3>
                <button type="button" className="ui-focus-ring rounded text-2xs text-muted-foreground hover:text-destructive" onClick={() => void remove(null)}>
                  Tout effacer
                </button>
              </div>
              <ul className="flex flex-col gap-1">
                {report.samples.map(s => (
                  <li key={s.id} className="rounded-md border border-border bg-background/60">
                    <button
                      type="button"
                      aria-expanded={openId === s.id}
                      onClick={() => setOpenId(openId === s.id ? null : s.id)}
                      className="ui-focus-ring flex w-full flex-wrap items-center gap-2 px-3 py-2 text-left text-xs"
                    >
                      <span className="font-medium text-foreground">{CLI_LABEL[s.cli] ?? s.cli}</span>
                      <span className="font-mono text-2xs text-muted-foreground">{s.version || '?'}</span>
                      <span className="rounded-full border border-border px-1.5 text-2xs text-muted-foreground">{kindLabels[s.kind] ?? s.kind}</span>
                      <span className="min-w-0 flex-1 truncate font-mono text-2xs text-foreground">{s.preview}</span>
                      <span className="text-2xs tabular-nums text-muted-foreground">
                        {s.count > 1 ? `${s.count} fois · ` : ''}
                        {day(s.last_seen)}
                      </span>
                    </button>
                    {openId === s.id && (
                      <div className="flex flex-col gap-2 border-t border-border px-3 py-2">
                        <pre className="max-h-72 overflow-auto rounded border border-border bg-[#0c0f14] p-2 font-mono text-2xs leading-4 text-[#e2e8f0]">
                          {detail?.text ?? 'Chargement…'}
                        </pre>
                        <div className="flex flex-wrap gap-2">
                          <button type="button" disabled={!detail} className="ui-button ui-focus-ring" data-size="sm" data-variant="secondary" onClick={() => void copyFixture()}>
                            {copied ? 'Copié' : 'Copier comme cas de test'}
                          </button>
                          <button type="button" className="ui-button ui-focus-ring" data-size="sm" data-variant="ghost" onClick={() => void remove(s.id)}>
                            Supprimer
                          </button>
                        </div>
                      </div>
                    )}
                  </li>
                ))}
              </ul>
            </div>
          ) : (
            <p className="text-xs text-muted-foreground">Aucun écran non reconnu pour l’instant.</p>
          )}
        </>
      )}
    </section>
  )
}
