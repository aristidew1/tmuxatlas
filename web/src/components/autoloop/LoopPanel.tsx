import { useEffect, useMemo, useState } from 'react'
import { Activity, BookOpen, Gauge, Plus, Settings2, Trash2, X } from 'lucide-react'
import { Button } from '../ui'
import { CLI_LABEL, fetchJournal, fetchNotes, formatTokens, saveProjectProfile, updateLoop, type AutoLoop, type Decision, type LoopResponse, type Metric } from './autoloopApi'
import { CLI_COLOR, Dot, Empty } from './parts'
import { useData } from '../../lib/query'
import { journalKey, notesKey } from './autoloopData'

type Tab = 'activity' | 'usage' | 'notes' | 'settings' | 'evaluation'

const ROLE_LABEL: Record<string, string> = { scout: 'Recherche', fix: 'Code', review: 'Relecture', plan: 'Plan', compact: 'Compaction' }

/** Everything about one loop: what the engine decided, what it cost, what it learnt, how it is set. */
export function LoopPanel({ loop, onClose, onSaved }: { loop: AutoLoop; onClose: () => void; onSaved: (res: LoopResponse) => void }) {
  const [tab, setTab] = useState<Tab>('activity')
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => e.key === 'Escape' && onClose()
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [onClose])
  const tabs: { id: Tab; label: string; icon: typeof Activity }[] = [
    { id: 'activity', label: 'Activité', icon: Activity },
    { id: 'usage', label: 'Consommation', icon: Gauge },
    { id: 'notes', label: 'Notes', icon: BookOpen },
    { id: 'evaluation', label: 'Évaluation', icon: Gauge },
    { id: 'settings', label: 'Réglages', icon: Settings2 },
  ]
  return (
    <div className="fixed inset-0 z-50 flex justify-end bg-black/55 backdrop-blur-[2px]" onMouseDown={e => e.target === e.currentTarget && onClose()}>
      <aside role="dialog" aria-modal="true" aria-label={`Boucle ${loop.name}`} className="flex h-full w-full max-w-[640px] flex-col border-l border-border bg-card shadow-2xl">
        <header className="flex shrink-0 items-start justify-between gap-3 border-b border-border px-4 py-3.5">
          <div className="min-w-0">
            <div className="text-[11px] text-muted-foreground">
              {loop.project_name} · {loop.mode === 'build' ? 'construire' : 'chercher et corriger'}
              {loop.expert ? ` · expert « ${loop.expert.name} » (${loop.expert.domain})` : ''}
            </div>
            <h2 className="truncate text-base font-semibold text-foreground">{loop.name}</h2>
            <p className="line-clamp-2 text-xs text-muted-foreground">{loop.objective}</p>
          </div>
          <button type="button" onClick={onClose} aria-label="Fermer" className="ui-focus-ring rounded-md p-1.5 text-muted-foreground hover:bg-secondary hover:text-foreground">
            <X size={16} />
          </button>
        </header>
        <nav className="flex shrink-0 gap-1 border-b border-border px-3" role="tablist" aria-label="Détails de la boucle">
          {tabs.map(t => {
            const Icon = t.icon
            return (
              <button
                key={t.id}
                type="button"
                role="tab"
                aria-selected={tab === t.id}
                onClick={() => setTab(t.id)}
                className={`ui-focus-ring -mb-px inline-flex items-center gap-1.5 border-b-2 px-2.5 py-2.5 text-xs font-medium ${
                  tab === t.id ? 'border-primary text-foreground' : 'border-transparent text-muted-foreground hover:text-foreground'
                }`}
              >
                <Icon size={13} />
                {t.label}
              </button>
            )
          })}
        </nav>
        <div className="min-h-0 flex-1 overflow-y-auto px-4 py-4 text-xs">
          {tab === 'activity' && <ActivityTab loopId={loop.id} />}
          {tab === 'usage' && <UsageTab loop={loop} />}
          {tab === 'notes' && <NotesTab loopId={loop.id} />}
          {tab === 'evaluation' && <EvaluationTab loop={loop} />}
          {tab === 'settings' && <SettingsTab loop={loop} onSaved={onSaved} />}
        </div>
      </aside>
    </div>
  )
}

/**
 * Where the loop's check comes from. A check the user did not type decides what
 * « vérifiée » means: the page says who proposed it and that Atlas saw it pass.
 */
function CheckOrigin({ loop }: { loop: AutoLoop }) {
  const p = loop.check_proposal
  const by = p?.detected ? 'trouvé par Atlas dans les fichiers du projet' : `proposé par ${p?.by || 'un agent'}`
  const head = p?.head ? ` (${p.head.slice(0, 7)})` : ''
  if (p?.status === 'pending') {
    return (
      <p role="status" className="mt-1 text-2xs text-muted-foreground">
        Atlas essaie <code className="font-mono text-foreground">{p.command}</code>, {by}, sur {loop.base} avant de l’adopter. Aucune tâche n’est codée d’ici là.
      </p>
    )
  }
  if (loop.check_command) {
    if (p?.status !== 'adopted' || p.command !== loop.check_command) return null
    return (
      <p role="status" className="mt-1 text-2xs text-muted-foreground">
        Ce contrôle a été {by}. Atlas l’a adopté après l’avoir vu réussir sur {loop.base}
        {head}. Change-le ici s’il ne vérifie pas ce qui compte.
      </p>
    )
  }
  return (
    <div role="status" className="mt-1 space-y-1 rounded-lg border border-warning/40 bg-warning/10 px-2 py-1.5 text-2xs text-foreground">
      <p>Aucun contrôle : rien n’est vérifié, les tâches sortent « non vérifiées ».</p>
      {p?.status === 'failed' && (
        <details>
          <summary className="cursor-pointer">
            <code className="font-mono">{p.command}</code>, {by}, échoue sur {loop.base}
            {head} : écarté.
          </summary>
          <pre className="mt-1 max-h-36 overflow-auto whitespace-pre-wrap font-mono text-[10px] text-muted-foreground">{p.output}</pre>
        </details>
      )}
    </div>
  )
}

/* ---------- Activité ---------- */

const KIND_COLOR: Record<string, string> = {
  'feu vert': 'var(--success)',
  plan: 'var(--primary)',
  tests: 'var(--warning)',
  règles: 'var(--destructive)',
  désaccord: 'var(--warning)',
  contrôle: 'var(--success)',
  quota: 'var(--muted-foreground)',
  relais: 'var(--primary)',
  pause: 'var(--destructive)',
  compaction: 'var(--muted-foreground)',
}

const NO_DECISIONS: Decision[] = []
const NO_NOTES = { notes: '', memory: '' }

function ActivityTab({ loopId }: { loopId: string }) {
  // Each decision of the engine is announced with the loops: no polling while connected.
  const journal = useData<Decision[]>(journalKey(loopId), signal => fetchJournal(loopId, signal), { poll: 5000 })
  const items = journal.data ?? (journal.isError ? NO_DECISIONS : null)
  const [filter, setFilter] = useState('')
  const kinds = useMemo(() => [...new Set((items ?? []).map(d => d.kind))], [items])
  const shown = (items ?? []).filter(d => !filter || d.kind === filter)
  if (items === null) return <p className="text-muted-foreground">Chargement…</p>
  return (
    <div className="space-y-3">
      <p className="text-muted-foreground">Ce que le moteur a décidé seul, et pourquoi.</p>
      {kinds.length > 1 && (
        <div className="flex flex-wrap gap-1.5" role="group" aria-label="Filtrer l’activité">
          {['', ...kinds].map(k => (
            <button
              key={k || 'all'}
              type="button"
              aria-pressed={filter === k}
              onClick={() => setFilter(k)}
              className={`ui-focus-ring rounded-full border px-2.5 py-0.5 text-[11px] ${filter === k ? 'border-primary/60 bg-primary/12 text-foreground' : 'border-border text-muted-foreground hover:text-foreground'}`}
            >
              {k || 'Tout'}
            </button>
          ))}
        </div>
      )}
      {shown.length === 0 && <Empty>Rien pour l’instant.</Empty>}
      <ol className="space-y-1.5">
        {shown.map((d, i) => (
          <li key={`${d.at}-${i}`} className="flex gap-2.5 rounded-lg px-2 py-1.5 hover:bg-secondary/50">
            <span className="w-11 shrink-0 font-mono text-[10px] tabular-nums text-muted-foreground">
              {new Date(d.at).toLocaleTimeString('fr-FR', { hour: '2-digit', minute: '2-digit' })}
            </span>
            <Dot color={KIND_COLOR[d.kind] ?? 'var(--muted-foreground)'} className="mt-1.5 h-1.5 w-1.5" />
            <span className="min-w-0 flex-1 text-foreground/90">
              <span className="mr-1.5 text-[10px] uppercase tracking-wider text-muted-foreground">{d.kind}</span>
              {d.text}
            </span>
          </li>
        ))}
      </ol>
    </div>
  )
}

/* ---------- Consommation ---------- */

function Tile({ label, value, hint, big }: { label: string; value: string; hint?: string; big?: boolean }) {
  return (
    <div className="atlas-inset rounded-lg px-3 py-2.5" title={hint}>
      <div className="text-[10px] uppercase tracking-wider text-muted-foreground">{label}</div>
      <div className={`font-semibold tabular-nums text-foreground ${big ? 'text-xl' : 'text-sm'}`}>{value}</div>
    </div>
  )
}

function UsageTab({ loop }: { loop: AutoLoop }) {
  const total = loop.spent.total
  const read = total.input + total.cache_write + total.cache_read
  const cacheRate = read > 0 ? Math.round((total.cache_read / read) * 100) : 0
  const models = loop.models ?? []
  const totalWeighted = models.reduce((s, m) => s + m.weighted, 0) || 1
  const compactions = models.filter(m => m.role === 'compact').reduce((s, m) => s + m.actions, 0)
  const merged = models.reduce((s, m) => s + (m.merged ?? 0), 0)
  const perMerged = merged > 0 ? formatTokens(Math.round(totalWeighted / merged)) : '—'
  return (
    <div className="space-y-4">
      <div className="grid grid-cols-2 gap-2 sm:grid-cols-3">
        <Tile big label="Aujourd’hui" value={`${formatTokens(loop.spent_today)}${loop.daily_budget ? ` / ${formatTokens(loop.daily_budget)}` : ''}`} hint="Tokens pondérés : une lecture du cache compte pour un dixième" />
        <Tile big label="Par tâche fusionnée" value={perMerged} hint="Tokens pondérés dépensés au total, divisés par les tâches fusionnées" />
        <Tile big label="Cache" value={`${cacheRate} %`} hint="Part des tokens d’entrée relus depuis le cache" />
      </div>
      <div className="grid grid-cols-2 gap-2 sm:grid-cols-4">
        <Tile label="Actions" value={String(loop.spent.actions)} />
        <Tile label="Sessions reprises" value={loop.spent.actions ? `${Math.round((loop.spent.resumed / loop.spent.actions) * 100)} %` : '—'} />
        <Tile label="Compactions" value={String(compactions)} />
        <Tile label="Sortie" value={formatTokens(total.output)} />
      </div>
      <section className="space-y-2">
        <h3 className="text-2xs font-semibold uppercase tracking-wider text-muted-foreground">Par modèle et par rôle</h3>
        {models.length === 0 && <Empty>Aucune action pour l’instant.</Empty>}
        <div className="overflow-x-auto">
          <table className="w-full min-w-[480px] text-[11px]">
            <thead>
              <tr className="text-left text-muted-foreground">
                <th className="py-1 pr-2 font-medium">Rôle</th>
                <th className="py-1 pr-2 font-medium">Modèle</th>
                <th className="py-1 pr-2 text-right font-medium">Actions</th>
                <th className="py-1 pr-2 font-medium">Tokens</th>
                <th className="py-1 pr-2 text-right font-medium" title="Tâches vérifiées / fusionnées / refusées (codeurs)">Résultat</th>
              </tr>
            </thead>
            <tbody>
              {models.map(m => (
                <tr key={`${m.role}|${m.cli}|${m.model}`} className="border-t border-border/50">
                  <td className="py-1.5 pr-2 text-foreground">{ROLE_LABEL[m.role] ?? m.role}</td>
                  <td className="py-1.5 pr-2">
                    <span className="inline-flex items-center gap-1.5">
                      <Dot color={CLI_COLOR[m.cli] ?? 'var(--muted-foreground)'} className="h-1.5 w-1.5" />
                      <span className="text-foreground/90">{CLI_LABEL[m.cli] ?? m.cli}</span>
                      <span className="font-mono text-muted-foreground">{m.model}</span>
                    </span>
                  </td>
                  <td className="py-1.5 pr-2 text-right tabular-nums">
                    {m.actions}
                    {m.failed ? <span className="text-destructive"> ({m.failed} ✗)</span> : null}
                  </td>
                  <td className="py-1.5 pr-2">
                    <span className="flex items-center gap-1.5">
                      <span className="h-1.5 w-16 overflow-hidden rounded-full bg-border">
                        <span className="block h-full rounded-full bg-primary" style={{ width: `${Math.round((m.weighted / totalWeighted) * 100)}%` }} />
                      </span>
                      <span className="tabular-nums">{formatTokens(m.weighted)}</span>
                    </span>
                  </td>
                  <td className="py-1.5 pr-2 text-right tabular-nums text-muted-foreground">
                    {m.role === 'fix' ? `${m.verified ?? 0} / ${m.merged ?? 0} / ${m.rejected ?? 0}` : '—'}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
        <p className="text-[10px] text-muted-foreground">Résultat des codeurs : vérifiées / fusionnées / refusées. Compare les modèles sur ce qu’ils livrent, pas sur leur réputation.</p>
      </section>
    </div>
  )
}

/* ---------- Notes ---------- */

function NotesTab({ loopId }: { loopId: string }) {
  const notes = useData(notesKey(loopId), signal => fetchNotes(loopId, signal), { poll: 30_000 })
  const data = notes.data ?? (notes.isError ? NO_NOTES : null)
  if (!data) return <p className="text-muted-foreground">Chargement…</p>
  return (
    <div className="space-y-4">
      <section className="space-y-1.5">
        <h3 className="text-2xs font-semibold uppercase tracking-wider text-muted-foreground">Notes de l’équipe</h3>
        <p className="text-[11px] text-muted-foreground">Ce que les codeurs ont appris du projet. Les nouvelles sessions les lisent au lieu de tout redécouvrir.</p>
        {data.notes ? <pre className="atlas-inset whitespace-pre-wrap rounded-lg p-3 font-sans text-xs leading-relaxed text-foreground/90">{data.notes}</pre> : <Empty>Aucune note encore.</Empty>}
      </section>
      <section className="space-y-1.5">
        <h3 className="text-2xs font-semibold uppercase tracking-wider text-muted-foreground">Mémoire des relecteurs</h3>
        <p className="text-[11px] text-muted-foreground">Les pièges déjà repérés : chaque relecteur les reçoit au début de sa session.</p>
        {data.memory ? <pre className="atlas-inset whitespace-pre-wrap rounded-lg p-3 font-sans text-xs leading-relaxed text-foreground/90">{data.memory}</pre> : <Empty>Rien encore.</Empty>}
      </section>
    </div>
  )
}

/* ---------- Réglages ---------- */

const inputCls = 'w-full rounded-lg border border-border bg-input px-2.5 py-1.5 text-xs text-foreground outline-none placeholder:text-muted-foreground focus:border-primary'

function SettingsTab({ loop, onSaved }: { loop: AutoLoop; onSaved: (res: LoopResponse) => void }) {
  const [objective, setObjective] = useState(loop.objective)
  const [check, setCheck] = useState(loop.check_command ?? '')
  // The check the field was last filled with by the server. Atlas can adopt a check
  // while this tab is open: an untouched field follows it, and saving other settings
  // must not send back the old value, which would remove the check.
  const [serverCheck, setServerCheck] = useState(loop.check_command ?? '')
  useEffect(() => {
    const current = loop.check_command ?? ''
    if (current === serverCheck) return
    if (check.trim() === serverCheck) setCheck(current)
    setServerCheck(current)
  }, [loop.check_command, serverCheck, check])
  const [objectiveCheck, setObjectiveCheck] = useState(loop.objective_check ?? '')
  const [deliveryMode, setDeliveryMode] = useState<NonNullable<AutoLoop['delivery_mode']>>(loop.delivery_mode ?? 'manual')
  const [deliveryKind, setDeliveryKind] = useState(loop.delivery_kind || 'bug')
  const [deliveryStrategy, setDeliveryStrategy] = useState<NonNullable<AutoLoop['delivery_strategy']>>(loop.delivery_strategy ?? 'review')
  const [priority, setPriority] = useState(loop.priority ?? 0)
  const [globalBudget, setGlobalBudget] = useState(loop.global_budget ?? 0)
  const [autoStart, setAutoStart] = useState(loop.auto_start)
  const [protectTests, setProtectTests] = useState(!loop.allow_test_edits)
  const [forbidden, setForbidden] = useState((loop.forbidden ?? []).join('\n'))
  const [maxFiles, setMaxFiles] = useState(loop.max_files ?? 0)
  const [budget, setBudget] = useState(loop.daily_budget ?? 0)
  const [metrics, setMetrics] = useState<Metric[]>(loop.metrics ?? [])
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [saved, setSaved] = useState(false)
  const [savedProfile, setSavedProfile] = useState(false)

  const save = async () => {
    setSaving(true)
    setError(null)
    setSaved(false)
    try {
      const res = await updateLoop({
        id: loop.id,
        objective: objective.trim(),
        ...(check.trim() !== serverCheck ? { check_command: check.trim() } : {}),
        objective_check: objectiveCheck.trim(),
        delivery_mode: deliveryMode,
        delivery_kind: deliveryKind,
        delivery_strategy: deliveryStrategy,
        global_budget: globalBudget,
        priority,
        auto_start: autoStart,
        allow_test_edits: !protectTests,
        forbidden: forbidden.split(/\n|,/).map(s => s.trim()).filter(Boolean),
        max_files: maxFiles,
        daily_budget: budget,
        metrics: metrics.filter(m => m.name.trim() && m.command.trim()),
      })
      onSaved(res)
      setSaved(true)
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Enregistrement impossible.')
    } finally {
      setSaving(false)
    }
  }

  const saveProfile = async () => {
    setSaving(true)
    setError(null)
    setSavedProfile(false)
    try {
      await saveProjectProfile(loop.project, {
        base: loop.base, check_command: check.trim(), daily_budget: budget,
        delivery_mode: deliveryMode, delivery_kind: deliveryKind, delivery_strategy: deliveryStrategy,
      })
      setSavedProfile(true)
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Profil du projet non enregistré.')
    } finally {
      setSaving(false)
    }
  }

  return (
    <div className="space-y-4">
      {error && <p role="alert" className="rounded-lg border border-destructive/40 bg-destructive/10 px-3 py-2 text-destructive">{error}</p>}
      <Field label="Objectif" id="ls-objective">
        <textarea id="ls-objective" rows={3} value={objective} onChange={e => setObjective(e.target.value)} className={`${inputCls} resize-y`} />
      </Field>
      <Field label="Contrôle lancé par Atlas" id="ls-check">
        <input id="ls-check" value={check} onChange={e => setCheck(e.target.value)} placeholder="npm ci && npm test" className={`${inputCls} font-mono`} />
        <CheckOrigin loop={loop} />
      </Field>
      <Field label="Scénario de réussite" id="ls-objective-check" hint="Atlas compare son résultat avant et après le correctif. Code 0 si le critère est atteint, 1 si le comportement attendu échoue. Pour un plan, ce scénario s’applique à la dernière étape.">
        <input id="ls-objective-check" value={objectiveCheck} onChange={e => setObjectiveCheck(e.target.value)} className={`${inputCls} font-mono`} />
      </Field>
      <label className="flex cursor-pointer items-start gap-2">
        <input type="checkbox" checked={autoStart} onChange={e => setAutoStart(e.target.checked)} className="mt-0.5" />
        <span>
          <span className="block text-foreground">Feu vert automatique quand c’est sûr</span>
          <span className="block text-[11px] text-muted-foreground">Une piste P1 vue par deux familles d’IA, ou un contrôle rouge, part seule.</span>
        </span>
      </label>
      <label className="flex cursor-pointer items-start gap-2">
        <input type="checkbox" checked={protectTests} onChange={e => setProtectTests(e.target.checked)} className="mt-0.5" />
        <span>
          <span className="block text-foreground">Protéger les tests existants</span>
          <span className="block text-[11px] text-muted-foreground">Un agent ne peut pas affaiblir un test pour passer : Atlas le remet comme avant. Ajouter des tests reste permis.</span>
        </span>
      </label>
      <div className="grid gap-3 sm:grid-cols-2">
        <Field label="Chemins interdits (un par ligne)" id="ls-forbidden" hint="Inclus les scripts et les données du scénario que le correctif doit préserver.">
          <textarea id="ls-forbidden" rows={3} value={forbidden} onChange={e => setForbidden(e.target.value)} className={`${inputCls} resize-y font-mono`} />
        </Field>
        <div className="space-y-3">
          <Field label="Fichiers changés au plus (0 = sans limite)" id="ls-max-files">
            <input id="ls-max-files" type="number" min={0} value={maxFiles} onChange={e => setMaxFiles(Math.max(0, Number(e.target.value) || 0))} className={inputCls} />
          </Field>
          <Field label="Budget par jour (tokens, 0 = sans limite)" id="ls-budget">
            <input id="ls-budget" type="number" min={0} step={100000} value={budget} onChange={e => setBudget(Math.max(0, Number(e.target.value) || 0))} className={inputCls} />
          </Field>
        </div>
      </div>
      <Field id="ls-priority" label="Priorité quand plusieurs boucles partagent un compte">
        <select id="ls-priority" value={priority} onChange={e => setPriority(Number(e.target.value))} className={inputCls}>
          <option value={0}>Normale</option><option value={2}>Haute</option><option value={4}>Très haute</option>
        </select>
      </Field>
      <Field id="ls-global-budget" label="Budget quotidien de tous tes projets (tokens)" hint={`Consommés aujourd’hui : ${formatTokens(loop.global_spent ?? 0)}. À 0, aucune limite commune. Les actions déjà lancées se terminent.`}>
        <input id="ls-global-budget" type="number" min={0} value={globalBudget} onChange={e => setGlobalBudget(Math.max(0, Number(e.target.value) || 0))} className={inputCls} />
      </Field>
      <Field label="Décision de fusion" id="ls-delivery-mode">
        <select id="ls-delivery-mode" value={deliveryMode} onChange={e => setDeliveryMode(e.target.value as typeof deliveryMode)} className={inputCls}>
          <option value="manual">Je décide</option>
          <option value="shadow">Atlas prédit, je décide</option>
          <option value="auto">Atlas fusionne sous conditions</option>
        </select>
      </Field>
      {deliveryMode !== 'manual' && (
        <>
          <Field label="Catégorie autorisée" id="ls-delivery-kind" hint="Les autres catégories restent en décision humaine.">
            <select id="ls-delivery-kind" value={deliveryKind} onChange={e => setDeliveryKind(e.target.value)} className={inputCls}>
              <option value="bug">Bugs</option><option value="performance">Performance</option><option value="fonctionnalité">Fonctionnalités</option>
              <option value="amélioration">Améliorations</option><option value="ux">Expérience utilisateur</option><option value="tests">Tests</option>
            </select>
          </Field>
          <Field label="Stratégie de relecture" id="ls-delivery-strategy" hint="La fusion autonome exige un gain ciblé, des contrôles verts et la protection des tests existants.">
            <select id="ls-delivery-strategy" value={deliveryStrategy} onChange={e => setDeliveryStrategy(e.target.value as typeof deliveryStrategy)} className={inputCls}>
              <option value="review">Selon la priorité</option>
              <option value="double_review">Deux relectures indépendantes</option>
            </select>
          </Field>
        </>
      )}
      <section className="space-y-2">
        <div className="flex items-center justify-between">
          <h3 className="text-foreground">Métriques mesurées par Atlas</h3>
          <Button size="sm" variant="ghost" leadingIcon={<Plus size={13} />} disabled={metrics.length >= 6} onClick={() => setMetrics([...metrics, { name: '', command: '', lower: true, max_regression: 5 }])}>
            Métrique
          </Button>
        </div>
        <p className="text-[11px] text-muted-foreground">La commande affiche une seule valeur numérique. Atlas compare la base et la tâche et bloque une dégradation au-delà du seuil.</p>
        {metrics.map((m, i) => (
          <div key={i} className="atlas-inset grid gap-2 rounded-lg p-2.5 sm:grid-cols-[1fr_2fr_auto]">
            <input aria-label="Nom de la métrique" value={m.name} placeholder="Taille du bundle" onChange={e => setMetrics(metrics.map((x, j) => (j === i ? { ...x, name: e.target.value } : x)))} className={inputCls} />
            <input aria-label="Commande de la métrique" value={m.command} placeholder="du -sk dist | cut -f1" onChange={e => setMetrics(metrics.map((x, j) => (j === i ? { ...x, command: e.target.value } : x)))} className={`${inputCls} font-mono`} />
            <button type="button" aria-label="Retirer la métrique" onClick={() => setMetrics(metrics.filter((_, j) => j !== i))} className="ui-focus-ring rounded-md p-1.5 text-muted-foreground hover:text-destructive">
              <Trash2 size={13} />
            </button>
            <label className="flex items-center gap-2 text-[11px] text-muted-foreground sm:col-span-3">
              <select aria-label="Sens" value={m.lower ? 'lower' : 'higher'} onChange={e => setMetrics(metrics.map((x, j) => (j === i ? { ...x, lower: e.target.value === 'lower' } : x)))} className="rounded-md border border-border bg-input px-1.5 py-1 text-xs text-foreground">
                <option value="lower">plus petit = mieux</option>
                <option value="higher">plus grand = mieux</option>
              </select>
              dégradation tolérée
              <input aria-label="Dégradation tolérée" type="number" min={0} value={m.max_regression ?? 5} onChange={e => setMetrics(metrics.map((x, j) => (j === i ? { ...x, max_regression: Number(e.target.value) || 0 } : x)))} className="w-16 rounded-md border border-border bg-input px-1.5 py-1 text-xs text-foreground" />
              %
            </label>
            <input aria-label="Unité" placeholder="Unité, ex. ms" value={m.unit ?? ''} onChange={e => setMetrics(metrics.map((x, j) => j === i ? { ...x, unit: e.target.value } : x))} className={inputCls} />
            <label className="flex items-center gap-2 text-muted-foreground">
              Répétitions
              <input type="number" min={1} max={9} value={m.samples || 1} onChange={e => setMetrics(metrics.map((x, j) => j === i ? { ...x, samples: Number(e.target.value) } : x))} className={`${inputCls} w-16`} />
            </label>
            <input aria-label="Gain minimal" title="En pourcentage, ou en valeur absolue si la référence vaut zéro" placeholder="Gain minimal (facultatif)" type="number" min={0} value={m.min_gain ?? ''} onChange={e => setMetrics(metrics.map((x, j) => (j === i ? { ...x, min_gain: Number(e.target.value) || undefined } : x)))} className={inputCls} />
          </div>
        ))}
      </section>
      <div className="flex flex-wrap items-center justify-end gap-3">
        {savedProfile && <span role="status" className="text-success">Profil du projet enregistré</span>}
        <Button size="sm" variant="secondary" disabled={saving} onClick={() => void saveProfile()}>Enregistrer comme profil du projet</Button>
        {saved && <span className="text-[11px] text-success">Enregistré</span>}
        <Button size="sm" variant="primary" loading={saving} onClick={() => void save()}>
          Enregistrer
        </Button>
      </div>
    </div>
  )
}

function Field({ label, id, hint, children }: { label: string; id: string; hint?: string; children: React.ReactNode }) {
  return (
    <div className="flex flex-col gap-1">
      <label htmlFor={id} className="text-foreground">
        {label}
      </label>
      {children}
      {hint && <span className="text-[10px] text-muted-foreground">{hint}</span>}
    </div>
  )
}

const strategyLabels = { review: 'Selon la priorité', double_review: 'Deux relectures' }
const decisions: Record<string, string> = { ask: 'Avis', merge: 'Fusion', stop: 'Arrêt', reject: 'Refus', pending: 'Vérification en cours' }

function EvaluationTab({ loop }: { loop: AutoLoop }) {
  const [reserved, setReserved] = useState(false)
  const tasks = loop.tasks ?? []
  const [family, setFamily] = useState('')
  const knownCases = tasks.filter(t => t.evaluation)
  const families = [...new Set(knownCases.map(t => t.kind))]
  const cases = knownCases.filter(t => (!family || family === t.kind) && Boolean(t.evaluation!.reserved) === reserved)
  const stricterWouldPrevent = cases.filter(t =>
    t.evaluation!.expected !== 'merge' && t.evaluation!.decisions.some(d => d.strategy === 'review' && d.action === 'merge') &&
    !t.evaluation!.decisions.some(d => d.strategy === 'double_review' && d.action === 'merge')).length
  const stricterWouldDefer = cases.filter(t =>
    t.evaluation!.expected === 'merge' && t.evaluation!.decisions.some(d => d.strategy === 'review' && d.action === 'merge') &&
    !t.evaluation!.decisions.some(d => d.strategy === 'double_review' && d.action === 'merge')).length
  const predictions = tasks.filter(t => t.prediction)
  const compared = predictions.filter(t => t.human_decision && t.prediction?.action !== 'pending')
  const exact = compared.filter(t => t.prediction?.action === t.human_decision).length
  return (
    <div className="space-y-4">
      <section className="space-y-1">
        <h3 className="font-semibold">Prédictions de fusion</h3>
        <p>{exact} accord(s) sur {compared.length} décision(s) humaine(s) · {predictions.length - compared.length} sans décision humaine enregistrée</p>
        {predictions.map(t => <p key={t.id} className="text-muted-foreground">#{t.number} {t.title} · {decisions[t.prediction!.action]}{t.human_decision && ` → ${decisions[t.human_decision]}`}</p>)}
      </section>
      <section className="space-y-2">
        <h3 className="font-semibold">Comparer les politiques sur les mêmes cas</h3>
        <p className="text-muted-foreground">Chaque politique juge les preuves enregistrées sur la fiche. Le rejeu du scénario est accessible depuis cette fiche.</p>
        <label className="flex items-center gap-2"><input type="checkbox" checked={reserved} onChange={e => setReserved(e.target.checked)} /> Cas réservés à la validation finale</label>
        {families.length > 1 && <label className="flex items-center gap-2">Catégorie
          <select className="rounded bg-input p-1" value={family} onChange={e => setFamily(e.target.value)}>
            <option value="">Toutes</option>{families.map(kind => <option key={kind}>{kind}</option>)}
          </select>
        </label>}
        {!reserved && stricterWouldPrevent > 0 && (
          <p className="rounded-lg border border-primary/25 bg-primary/5 p-2">À essayer sur un projet pilote · deux relectures. Sur ces cas, cette politique aurait évité {stricterWouldPrevent} fusion(s) injustifiée(s) et renvoyé {stricterWouldDefer} fusion(s) souhaitée(s) à l’utilisateur. Elle peut demander une relecture de plus.</p>
        )}
        {cases.length === 0 ? <Empty>Aucun cas. Enregistre un résultat attendu depuis une tâche.</Empty> : (
          <div className="overflow-auto">
            <table className="w-full text-left">
              <thead><tr><th>Cas</th><th>Attendu</th><th>Selon la priorité</th><th>Deux relectures</th></tr></thead>
              <tbody>{cases.map(t => (
                <tr key={t.id} className="border-t border-border">
                  <td className="py-2 pr-2">#{t.number} {t.title}</td>
                  <td>{decisions[t.evaluation!.expected]}</td>
                  {(['review', 'double_review'] as const).map(key => <td key={key}>{decisions[t.evaluation!.decisions.find(d => d.strategy === key)?.action ?? '']}</td>)}
                </tr>
              ))}</tbody>
            </table>
          </div>
        )}
        {cases.length > 0 && (['review', 'double_review'] as const).map(key => {
          const matches = cases.filter(t => t.evaluation!.decisions.some(d => d.strategy === key && d.action === t.evaluation!.expected)).length
          const wrongMerges = cases.filter(t => t.evaluation!.expected !== 'merge' && t.evaluation!.decisions.some(d => d.strategy === key && d.action === 'merge')).length
          return <p key={key}>{strategyLabels[key]} · {matches}/{cases.length} décisions attendues · {wrongMerges} fusion(s) injustifiée(s)</p>
        })}
      </section>
    </div>
  )
}
