import { useEffect, useMemo, useState, type ReactNode } from 'react'
import { ArrowDown, ArrowUp, Check, Play, Repeat, ShieldCheck, Users } from 'lucide-react'
import { apiFetch } from '../../lib/api'
import { getBrandStorage, setBrandStorage } from '../../lib/brandStorage'
import { Button, Dialog } from '../ui'
import { ProjectSelector } from './ProjectSelector'
import { cliMeta, cliOrder, deriveAvailableSubscriptions, makeWorkerId, toWorkerInputs } from './loopHelpers'
import { createLoop, fetchAgentModels, startLoop, updateLoop, type LoopCLI, type LoopItem, type LoopWorker, type LoopsMeta, type ModelCatalog } from './loopsApi'

interface ProposalLoopDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  meta: LoopsMeta | null
  loops: LoopItem[]
  defaultProject?: string
  editing?: LoopItem | null
  onSaved: (loop: LoopItem) => void
  onClassic?: () => void
  /** Opens the launcher's login for a logged-out account. */
  onReconnect?: (cli: LoopCLI, person: string) => void
  /** Checks the accounts' login state again. */
  onRefreshAccounts?: () => Promise<void> | void
}

interface Quota {
  remaining: number
  resetsAt?: number
}

const ROTATION_KEY = 'loops-proposal-rotation'

/** Remaining 5-hour quota per CLI account, read from the monitoring snapshot. */
function useAccountQuotas(open: boolean): Record<string, Quota> {
  const [quotas, setQuotas] = useState<Record<string, Quota>>({})
  useEffect(() => {
    if (!open) return
    const controller = new AbortController()
    const after = Math.floor(Date.now() / 1000)
    apiFetch(`/api/monitor?range=15m&after=${after}`, { signal: controller.signal, cache: 'no-store' })
      .then(res => (res.ok ? res.json() : null))
      .then((data: { cli_accounts?: { cli: string; person?: string; windows?: { used_percent: number; window_minutes?: number; resets_at?: number; expired?: boolean }[] }[] } | null) => {
        const out: Record<string, Quota> = {}
        for (const account of data?.cli_accounts ?? []) {
          const windows = (account.windows ?? []).filter(w => !w.expired)
          if (windows.length === 0) continue
          const short = windows.filter(w => (w.window_minutes ?? 0) <= 300)
          const pick = (short.length > 0 ? short : windows).reduce((a, b) => (b.used_percent > a.used_percent ? b : a))
          out[makeWorkerId(account.cli as LoopCLI, account.person)] = {
            remaining: Math.max(0, Math.min(100, Math.round(100 - pick.used_percent))),
            resetsAt: pick.resets_at,
          }
        }
        setQuotas(out)
      })
      .catch(() => {})
    return () => controller.abort()
  }, [open])
  return quotas
}

function QuotaBar({ quota }: { quota?: Quota }) {
  if (!quota) return <span className="text-2xs text-muted-foreground">quota inconnu</span>
  const tone = quota.remaining === 0 ? 'bg-destructive' : quota.remaining < 20 ? 'bg-warning' : 'bg-success'
  let label = `${quota.remaining} % restant`
  if (quota.remaining === 0 && quota.resetsAt) {
    const minutes = Math.max(0, Math.round((quota.resetsAt * 1000 - Date.now()) / 60000))
    label = minutes >= 60 ? `revient dans ${Math.floor(minutes / 60)} h ${minutes % 60}` : `revient dans ${minutes} min`
  }
  return (
    <span className="inline-flex items-center gap-1.5 text-2xs tabular-nums text-muted-foreground">
      <span className="h-1 w-10 overflow-hidden rounded-full bg-secondary">
        <span className={`block h-full ${tone}`} style={{ width: `${Math.max(quota.remaining, 3)}%` }} />
      </span>
      {label}
    </span>
  )
}

function Step({ n, title, children }: { n: number; title: string; children: ReactNode }) {
  return (
    <fieldset className="flex min-w-0 flex-col gap-2.5 border-t border-border pt-4 first:border-t-0 first:pt-0">
      <legend className="mb-2.5 flex items-center gap-2 text-sm font-medium text-foreground">
        <span className="flex size-5 items-center justify-center rounded-full bg-primary/15 text-2xs font-semibold tabular-nums text-primary">{n}</span>
        {title}
      </legend>
      {children}
    </fieldset>
  )
}

function agentLabel(w: LoopWorker): string {
  return `${cliMeta[w.cli].title} · ${w.person || 'défaut'}`
}

/** Default relay: every available account, alternating the CLIs. */
function defaultRotation(subs: LoopWorker[], available: (cli: LoopCLI) => boolean): string[] {
  const saved = (getBrandStorage(ROTATION_KEY) || '').split(',').filter(Boolean)
  const valid = saved.filter(id => subs.some(s => s.id === id && available(s.cli)))
  if (valid.length > 0) return valid
  const byCli = cliOrder.map(cli => subs.filter(s => s.cli === cli && available(cli)))
  const out: string[] = []
  for (let i = 0; byCli.some(list => list.length > i); i++) {
    for (const list of byCli) if (list[i]) out.push(list[i].id)
  }
  return out
}

export function ProposalLoopDialog({ open, onOpenChange, meta, loops, defaultProject, editing, onSaved, onClassic, onReconnect, onRefreshAccounts }: ProposalLoopDialogProps) {
  const quotas = useAccountQuotas(open)
  const subs = useMemo(() => deriveAvailableSubscriptions(meta), [meta])
  const missions = meta?.missions ?? []
  const available = (cli: LoopCLI) => meta?.clis.find(c => c.cli === cli)?.available ?? true

  const [project, setProject] = useState('')
  const [name, setName] = useState('')
  const [picked, setPicked] = useState<string[]>([])
  const [freeText, setFreeText] = useState('')
  const [rotation, setRotation] = useState<string[]>([])
  const [rotationMode, setRotationMode] = useState<'each' | 'quota'>('each')
  const [crossReview, setCrossReview] = useState(true)
  const [maxWaiting, setMaxWaiting] = useState(3)
  const [autoLeads, setAutoLeads] = useState(4)
  const [verifyCommand, setVerifyCommand] = useState('')
  const [quickVerify, setQuickVerify] = useState('')
  const [maxPasses, setMaxPasses] = useState(0)
  const [maxParallel, setMaxParallel] = useState(0)
  // Model chosen per agent ("" keeps the account's own default).
  const [models, setModels] = useState<Record<string, string>>({})
  const [catalogs, setCatalogs] = useState<Record<string, ModelCatalog | 'loading'>>({})
  const [checking, setChecking] = useState(false)
  const [autoApprove, setAutoApprove] = useState(true)
  const [error, setError] = useState<string | null>(null)
  const [saving, setSaving] = useState(false)

  useEffect(() => {
    if (!open) return
    setError(null)
    setSaving(false)
    if (editing) {
      const cfg = editing.proposal
      setProject(editing.project_dir)
      setName(editing.name)
      setPicked(cfg?.missions ?? [])
      setFreeText(cfg?.free_text ?? '')
      setRotation((editing.workers ?? []).filter(w => w.enabled).map(w => w.id))
      setRotationMode(editing.rotation_mode === 'quota' ? 'quota' : 'each')
      setCrossReview(cfg?.cross_review ?? true)
      setMaxWaiting(cfg?.max_waiting ?? 3)
      setAutoLeads(cfg?.auto_accept_leads ?? 4)
      setVerifyCommand(editing.verify_command ?? '')
      setQuickVerify(cfg?.quick_verify_command ?? '')
      setMaxPasses(editing.max_iterations ?? 0)
      setMaxParallel(cfg?.max_parallel ?? 0)
      setModels(Object.fromEntries((editing.workers ?? []).filter(w => w.model).map(w => [w.id, w.model!])))
      setAutoApprove(editing.auto_approve)
      return
    }
    setProject(defaultProject || meta?.projects[0]?.path || '')
    setName('')
    setPicked(missions.some(m => m.id === 'hunt') ? ['hunt', ...(missions.some(m => m.id === 'improve') ? ['improve'] : [])] : missions.slice(0, 1).map(m => m.id))
    setFreeText('')
    setRotation(defaultRotation(subs, available))
    setRotationMode('each')
    setCrossReview(true)
    setMaxWaiting(3)
    setAutoLeads(4)
    setVerifyCommand('')
    setQuickVerify('')
    setMaxPasses(0)
    setMaxParallel(0)
    setModels({})
    setAutoApprove(true)
    // Only when the dialog opens: later meta refreshes must not reset the form.
  }, [open, editing?.id])

  // Every registered account, connected or not, so a logged-out one shows
  // with Reconnecter instead of disappearing.
  const loggedOut = useMemo(() => {
    const out = new Map<string, string>()
    for (const cli of cliOrder) {
      for (const profile of meta?.accounts[cli] ?? []) {
        if (profile.connected === false && profile.person) out.set(makeWorkerId(cli, profile.person), profile.status || 'non connecté')
      }
    }
    return out
  }, [meta])
  const persons = useMemo(() => {
    const seen: string[] = []
    for (const s of subs) if (!seen.includes(s.person || '')) seen.push(s.person || '')
    for (const id of loggedOut.keys()) {
      const person = id.split(':').slice(1).join(':')
      if (!seen.includes(person)) seen.push(person)
    }
    return seen
  }, [subs, loggedOut])

  const workersById = useMemo(() => {
    const map = new Map<string, LoopWorker>()
    for (const s of subs) map.set(s.id, s)
    for (const w of editing?.workers ?? []) if (!map.has(w.id)) map.set(w.id, w)
    return map
  }, [subs, editing])

  // Each agent's models come from its own CLI and account, fetched once.
  useEffect(() => {
    if (!open) return
    for (const id of rotation) {
      if (catalogs[id]) continue
      const w = workersById.get(id)
      if (!w || !w.person) continue
      setCatalogs(prev => ({ ...prev, [id]: 'loading' }))
      fetchAgentModels(w.cli, w.person)
        .then(catalog => setCatalogs(prev => ({ ...prev, [id]: catalog })))
        .catch(err => setCatalogs(prev => ({ ...prev, [id]: { options: [], source: '', fetched_at: '', error: err instanceof Error ? err.message : 'indisponible' } })))
    }
  }, [open, rotation, workersById, catalogs])

  const projectInfo = meta?.projects.find(p => p.path === project)
  const toggleAgent = (id: string) => setRotation(r => (r.includes(id) ? r.filter(x => x !== id) : [...r, id]))
  const move = (i: number, d: -1 | 1) =>
    setRotation(r => {
      const j = i + d
      if (j < 0 || j >= r.length) return r
      const next = [...r]
      ;[next[i], next[j]] = [next[j], next[i]]
      return next
    })

  const save = async () => {
    if (!project.trim()) return setError('Choisis un projet.')
    if (projectInfo && !projectInfo.is_git) return setError('Ce dossier n’est pas un dépôt git : les propositions ont besoin de branches.')
    if (picked.length === 0 && !freeText.trim()) return setError('Coche au moins une mission ou écris un choix libre.')
    const workers = rotation
      .map(id => workersById.get(id))
      .filter((w): w is LoopWorker => !!w)
      .map(w => ({ ...w, enabled: true, paused: false, model: models[w.id] || undefined }))
    if (workers.length === 0) return setError('Choisis au moins un agent pour le relais.')
    setError(null)
    setSaving(true)
    const proposal = {
      missions: picked,
      free_text: freeText.trim(),
      auto_accept_leads: autoLeads,
      max_waiting: maxWaiting,
      cross_review: crossReview,
      quick_verify_command: quickVerify.trim(),
      max_parallel: maxParallel,
    }
    const common = {
      name: name.trim(),
      cli: workers[0].cli,
      person: workers[0].person,
      workers: toWorkerInputs(workers),
      proposal,
      rotation_mode: rotationMode,
      mode: 'proposals',
      verify_command: verifyCommand.trim(),
      max_iterations: maxPasses,
      continuous: maxPasses === 0,
      auto_approve: autoApprove,
      stop_when_done: false,
    }
    try {
      let saved: LoopItem
      if (editing) {
        saved = await updateLoop({ ...common, id: editing.id, prompt: editing.prompt, delay_seconds: editing.delay_seconds, time_limit_minutes: editing.time_limit_minutes ?? 0 })
        saved = await startLoop(saved.id)
      } else {
        saved = await createLoop({ ...common, project_dir: project.trim(), prompt: '', delay_seconds: 0, use_worktree: false, start_now: true })
      }
      setBrandStorage(ROTATION_KEY, rotation.join(','))
      onSaved(saved)
      onOpenChange(false)
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Impossible d’enregistrer la boucle.')
    } finally {
      setSaving(false)
    }
  }

  return (
    <Dialog
      open={open}
      onOpenChange={onOpenChange}
      title={editing ? 'Modifier la boucle' : 'Nouvelle boucle'}
      description="Choisis un projet, ce que tu veux, et les agents qui se passent le relais. Chaque correctif t’attend avant d’être gardé."
      className="[inline-size:min(48rem,100%)]"
      footer={
        <div className="flex w-full flex-wrap items-center justify-between gap-2">
          {onClassic && !editing ? (
            <button type="button" className="ui-focus-ring rounded text-2xs text-muted-foreground hover:text-foreground hover:underline" onClick={onClassic}>
              Mission classique (l’agent modifie directement le dossier)
            </button>
          ) : (
            <span />
          )}
          <div className="flex gap-2">
            <Button variant="ghost" size="sm" onClick={() => onOpenChange(false)} disabled={saving}>
              Annuler
            </Button>
            <Button variant="primary" size="sm" loading={saving} leadingIcon={<Play size={13} />} onClick={() => void save()}>
              {editing ? 'Enregistrer et relancer' : 'Lancer la boucle'}
            </Button>
          </div>
        </div>
      }
    >
      <div className="flex flex-col gap-4 text-xs">
        {error && (
          <div role="alert" className="rounded border border-destructive/40 bg-destructive/10 px-2.5 py-1.5 text-destructive">
            {error}
          </div>
        )}

        <Step n={1} title="Quel projet du VPS ?">
          {editing ? (
            <p className="font-mono text-muted-foreground">{project}</p>
          ) : (
            <ProjectSelector projects={meta?.projects ?? []} value={project} onChange={setProject} loops={loops} inputId="proposal-loop-project" />
          )}
          {projectInfo && !projectInfo.is_git && <p className="text-2xs text-destructive">Ce dossier n’est pas un dépôt git.</p>}
          {projectInfo?.is_git && (
            <p className="text-2xs text-muted-foreground">
              Les agents partent du dernier commit de <span className="font-mono text-foreground">{projectInfo.branch || 'HEAD'}</span>. Ton dossier et ta branche ne sont jamais modifiés.
            </p>
          )}
        </Step>

        <Step n={2} title="Que doivent faire les agents ?">
          <p className="text-2xs text-muted-foreground">Coche une ou plusieurs missions : le relais les alterne à chaque recherche de pistes.</p>
          <div className="flex flex-wrap gap-1.5">
            {missions.map(m => {
              const on = picked.includes(m.id)
              return (
                <button
                  key={m.id}
                  type="button"
                  title={m.description}
                  aria-pressed={on}
                  onClick={() => setPicked(s => (on ? s.filter(x => x !== m.id) : [...s, m.id]))}
                  className={`ui-focus-ring inline-flex items-center gap-1 rounded-full border px-2.5 py-1 transition-colors ${
                    on ? 'border-primary/60 bg-primary/15 text-primary' : 'border-border text-muted-foreground hover:text-foreground'
                  }`}
                >
                  {on && <Check size={11} />}
                  {m.label}
                </button>
              )
            })}
          </div>
          <label htmlFor="proposal-free-text" className="mt-1 text-2xs font-medium text-muted-foreground">
            Choix libre
          </label>
          <textarea
            id="proposal-free-text"
            rows={2}
            maxLength={4000}
            value={freeText}
            onChange={e => setFreeText(e.target.value)}
            className="w-full rounded-lg border border-border bg-background p-2"
            placeholder="Ex. : le parcours de fin de séance doit rester fluide même sans réseau."
          />
        </Step>

        <Step n={3} title="Quels agents, sur quels comptes ?">
          {subs.length === 0 ? (
            <p className="text-muted-foreground">Aucun compte connecté trouvé pour Claude, Codex ou Antigravity sur ce serveur.</p>
          ) : (
            <div className="overflow-x-auto rounded-lg border border-border">
              <table className="w-full min-w-[28rem] border-collapse text-2xs">
                <thead>
                  <tr className="text-muted-foreground">
                    <th className="px-2 py-1.5 text-left font-medium">CLI</th>
                    {persons.map(person => (
                      <th key={person || 'default'} className="px-2 py-1.5 text-left font-medium">
                        {person || 'Par défaut'}
                      </th>
                    ))}
                  </tr>
                </thead>
                <tbody>
                  {cliOrder.map(cli => (
                    <tr key={cli} className="border-t border-border">
                      <td className="px-2 py-1.5">
                        <span className={`rounded border px-1.5 py-0.5 font-semibold ${cliMeta[cli].badge}`}>{cliMeta[cli].title}</span>
                        {!available(cli) && <span className="ml-1 text-destructive">absent</span>}
                      </td>
                      {persons.map(person => {
                        const sub = subs.find(s => s.cli === cli && (s.person || '') === person)
                        const offline = loggedOut.get(makeWorkerId(cli, person))
                        if (!sub && offline) {
                          return (
                            <td key={person || 'default'} className="px-2 py-1.5">
                              <span className="flex flex-col items-start gap-1">
                                <span className="text-destructive" title={offline}>non connecté</span>
                                {onReconnect && (
                                  <button type="button" className="ui-focus-ring rounded text-primary hover:underline" onClick={() => onReconnect(cli, person)}>
                                    Reconnecter
                                  </button>
                                )}
                              </span>
                            </td>
                          )
                        }
                        if (!sub) return <td key={person || 'default'} className="px-2 py-1.5 text-muted-foreground/50">pas de compte</td>
                        const on = rotation.includes(sub.id)
                        return (
                          <td key={person || 'default'} className="px-2 py-1.5">
                            <label className="flex cursor-pointer flex-col gap-1">
                              <span className="flex items-center gap-1.5">
                                <input
                                  type="checkbox"
                                  aria-label={agentLabel(sub)}
                                  checked={on}
                                  disabled={!available(cli)}
                                  onChange={() => toggleAgent(sub.id)}
                                />
                                <span className={on ? 'text-foreground' : 'text-muted-foreground'}>{on ? `n° ${rotation.indexOf(sub.id) + 1}` : 'inactif'}</span>
                              </span>
                              <QuotaBar quota={quotas[sub.id]} />
                            </label>
                          </td>
                        )
                      })}
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
          {loggedOut.size > 0 && (
            <p className="flex flex-wrap items-center gap-2 text-2xs text-muted-foreground">
              Un compte non connecté ne peut pas travailler : « Reconnecter » ouvre sa connexion dans un terminal Atlas.
              {onRefreshAccounts && (
                <button
                  type="button"
                  disabled={checking}
                  className="ui-focus-ring rounded text-primary hover:underline disabled:opacity-50"
                  onClick={async () => {
                    setChecking(true)
                    try {
                      await onRefreshAccounts()
                    } finally {
                      setChecking(false)
                    }
                  }}
                >
                  {checking ? 'Vérification…' : 'Vérifier à nouveau'}
                </button>
              )}
            </p>
          )}
          {rotation.length > 0 && (
            <div className="flex flex-col gap-1.5">
              <span className="text-2xs font-medium text-muted-foreground">Ordre du relais</span>
              <ol className="flex flex-col gap-1" aria-label="Ordre du relais">
                {rotation.map((id, i) => {
                  const w = workersById.get(id)
                  if (!w) return null
                  return (
                    <li key={id} className="flex flex-wrap items-center gap-2 rounded-md border border-border bg-background/60 px-2 py-1">
                      <span className="w-4 text-right text-2xs tabular-nums text-muted-foreground">{i + 1}</span>
                      <span className={`rounded border px-1.5 py-0.5 text-2xs font-semibold ${cliMeta[w.cli].badge}`}>{agentLabel(w)}</span>
                      <ModelPicker
                        label={agentLabel(w)}
                        catalog={catalogs[id]}
                        value={models[id] ?? ''}
                        onChange={value => setModels(prev => ({ ...prev, [id]: value }))}
                      />
                      <span className="flex-1" />
                      <button type="button" aria-label={`Monter ${agentLabel(w)}`} disabled={i === 0} className="ui-focus-ring rounded p-0.5 text-muted-foreground hover:text-foreground disabled:opacity-30" onClick={() => move(i, -1)}>
                        <ArrowUp size={12} />
                      </button>
                      <button
                        type="button"
                        aria-label={`Descendre ${agentLabel(w)}`}
                        disabled={i === rotation.length - 1}
                        className="ui-focus-ring rounded p-0.5 text-muted-foreground hover:text-foreground disabled:opacity-30"
                        onClick={() => move(i, 1)}
                      >
                        <ArrowDown size={12} />
                      </button>
                    </li>
                  )
                })}
              </ol>
            </div>
          )}
          <div className="grid gap-1.5 sm:grid-cols-2" role="radiogroup" aria-label="Alternance des agents">
            {(
              [
                ['each', Repeat, 'Changer d’agent à chaque passe', 'Chaque agent apporte son regard. Un compte à court est sauté.'],
                ['quota', Users, 'Garder un agent jusqu’à sa limite', 'On passe au suivant quand son quota de 5 h est épuisé.'],
              ] as const
            ).map(([value, Icon, title, hint]) => (
              <button
                key={value}
                type="button"
                role="radio"
                aria-checked={rotationMode === value}
                onClick={() => setRotationMode(value)}
                className={`ui-focus-ring flex items-start gap-2 rounded-lg border p-2 text-left ${rotationMode === value ? 'border-primary/60 bg-primary/10' : 'border-border'}`}
              >
                <Icon size={13} className="mt-0.5 shrink-0 text-primary" />
                <span>
                  <span className="block font-medium text-foreground">{title}</span>
                  <span className="text-2xs text-muted-foreground">{hint}</span>
                </span>
              </button>
            ))}
          </div>
        </Step>

        <Step n={4} title="Garde-fous">
          <label className="flex flex-wrap items-center gap-2">
            <span className="font-medium text-foreground">Pistes repérées :</span>
            <select value={autoLeads} onChange={e => setAutoLeads(Number(e.target.value))} className="rounded border border-border bg-background px-1.5 py-1">
              <option value={0}>je valide chacune</option>
              <option value={5}>acceptées seules si importance 5/5</option>
              <option value={4}>acceptées seules dès 4/5</option>
              <option value={3}>acceptées seules dès 3/5</option>
              <option value={2}>acceptées seules dès 2/5</option>
              <option value={1}>toutes acceptées seules</option>
            </select>
          </label>
          <p className="text-2xs text-muted-foreground">
            L’agent qui trouve une piste lui donne une importance de 1 à 5 avec sa raison ; tu peux la changer. Les agents traitent toujours la plus importante d’abord.
          </p>
          <label className="flex flex-wrap items-center gap-2">
            <span className="font-medium text-foreground">Le relais s’arrête quand</span>
            <select value={maxWaiting} onChange={e => setMaxWaiting(Number(e.target.value))} className="rounded border border-border bg-background px-1.5 py-1">
              {[1, 2, 3, 5, 8, 12].map(n => (
                <option key={n} value={n}>
                  {n}
                </option>
              ))}
            </select>
            <span className="text-foreground">proposition{maxWaiting > 1 ? 's attendent' : ' attend'} ta décision.</span>
          </label>
          <label className="flex flex-wrap items-center gap-2">
            <span className="font-medium text-foreground">Agents au travail en même temps :</span>
            <select value={maxParallel} onChange={e => setMaxParallel(Number(e.target.value))} className="rounded border border-border bg-background px-1.5 py-1">
              <option value={0}>tous ceux du relais</option>
              {[1, 2, 3, 4, 5, 6].map(n => (
                <option key={n} value={n}>
                  {n}
                </option>
              ))}
            </select>
          </label>
          <p className="text-2xs text-muted-foreground">Chaque agent prend une proposition différente, dans son propre dossier ; un compte ne fait qu’une action à la fois.</p>
          <label className="flex items-start gap-2">
            <input type="checkbox" checked={crossReview} onChange={e => setCrossReview(e.target.checked)} className="mt-0.5" />
            <span>
              <span className="flex items-center gap-1 font-medium text-foreground">
                <ShieldCheck size={12} className="text-success" />
                Revue croisée
              </span>
              <span className="text-2xs text-muted-foreground">Un autre agent relit les correctifs d’importance 3 et plus ; deux pour une importance 5.</span>
            </span>
          </label>
          <label className="block">
            <span className="font-medium text-foreground">Tests complets (importance 4 et 5, et par défaut)</span>
            <input
              value={verifyCommand}
              onChange={e => setVerifyCommand(e.target.value)}
              placeholder="Ex. npm ci && npm test && npm run build"
              className="mt-1 w-full rounded border border-border bg-background p-2 font-mono"
            />
          </label>
          <label className="block">
            <span className="font-medium text-foreground">Tests rapides (importance 1 à 3, facultatif)</span>
            <input
              value={quickVerify}
              onChange={e => setQuickVerify(e.target.value)}
              placeholder="Ex. npm ci && npm test"
              className="mt-1 w-full rounded border border-border bg-background p-2 font-mono"
            />
          </label>
          <p className="text-2xs text-muted-foreground">
            Atlas lance ces commandes lui-même dans le dossier de chaque proposition, une copie neuve du projet : installe les dépendances dans la commande. Sans commande, seuls les agents testent.
          </p>
          <div className="grid gap-3 sm:grid-cols-2">
            <label className="block">
              <span className="font-medium text-foreground">Nom (facultatif)</span>
              <input value={name} onChange={e => setName(e.target.value)} placeholder="Ex. Voyagio · bugs" className="mt-1 w-full rounded border border-border bg-background p-2" />
            </label>
            <label className="block">
              <span className="font-medium text-foreground">Nombre de passes (0 = sans limite)</span>
              <input
                type="number"
                min={0}
                max={1000}
                value={maxPasses}
                onChange={e => setMaxPasses(Math.max(0, Math.min(1000, Number(e.target.value) || 0)))}
                className="mt-1 w-full rounded border border-border bg-background p-2 tabular-nums"
              />
            </label>
          </div>
          <label className="flex items-start gap-2">
            <input type="checkbox" checked={autoApprove} onChange={e => setAutoApprove(e.target.checked)} className="mt-0.5" />
            <span>
              <span className="block font-medium text-foreground">Agents autonomes</span>
              <span className="text-2xs text-muted-foreground">Sans cette option, les CLI ne peuvent pas lancer les tests sans confirmation. Ils travaillent toujours dans un dossier à part.</span>
            </span>
          </label>
          <ul className="flex flex-col gap-1 rounded-lg border border-border bg-background/60 p-2.5 text-2xs text-muted-foreground">
            <li>Une proposition = un seul problème, sur sa propre branche.</li>
            <li>Accepter fusionne dans une branche <span className="font-mono text-foreground">atlas/…/acceptees</span>. Rien n’est poussé, rien n’est déployé.</li>
          </ul>
        </Step>
      </div>
    </Dialog>
  )
}

/** Model of one agent: its account's default, or one of its CLI's models. */
function ModelPicker({ label, catalog, value, onChange }: { label: string; catalog?: ModelCatalog | 'loading'; value: string; onChange: (value: string) => void }) {
  if (!catalog) return null
  if (catalog === 'loading') return <span className="text-2xs text-muted-foreground">modèles…</span>
  const options = catalog.options
  const known = !value || options.some(o => o.id === value)
  const defaultLabel = catalog.default_label || 'réglage du compte'
  return (
    <span className="flex min-w-0 items-center gap-1">
      <select
        aria-label={`Modèle de ${label}`}
        value={value}
        onChange={e => onChange(e.target.value)}
        title={catalog.error || catalog.source}
        className="max-w-[16rem] min-w-0 truncate rounded border border-border bg-background px-1.5 py-0.5 text-2xs"
      >
        <option value="">Défaut du compte ({defaultLabel})</option>
        {!known && <option value={value}>{value}</option>}
        {options.map(o => (
          <option key={o.id} value={o.id}>
            {o.label}
          </option>
        ))}
      </select>
      {catalog.error && options.length === 0 && <span className="text-2xs text-warning" title={catalog.error}>liste indisponible</span>}
    </span>
  )
}
