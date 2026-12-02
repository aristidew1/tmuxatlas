import { useEffect, useMemo, useRef, useState } from 'react'
import { Check, ChevronDown, FolderGit2, FolderOpen, FolderPlus, X } from 'lucide-react'
import { Button, Dialog } from '../ui'
import type { LoopsMeta } from '../loops/loopsApi'
import { CLI_LABEL, NeedsCreation, createLoop, fetchExperts, fetchProjects, previewProject, projectPath, saveProjectProfile, type AgentInput, type AutoLoop, type CLI, type ExpertsView, type ProjectsView } from './autoloopApi'
import { CLI_COLOR } from './parts'
import { AgentModelPicker, ROLE_EFFORT_HINT } from './AgentModelPicker'
import { FolderPicker } from './FolderPicker'
import { ExpertPicker, ExpertSuggestions } from './ExpertPicker'

const EXAMPLES = [
  { label: 'Corriger des bugs', goal: 'Trouver et corriger de vrais bugs, chacun avec un test qui le prouve.' },
  { label: 'Ajouter des tests', goal: 'Ajouter des tests là où le code n’en a pas, en commençant par les parties les plus utilisées.' },
  { label: 'Améliorer petit à petit', goal: 'Améliorer la qualité du code par petites touches sûres : un changement simple par tâche.' },
  { label: 'Sécurité', goal: 'Chercher et corriger les failles de sécurité : entrées non vérifiées, secrets exposés, droits trop larges.' },
]

const BUDGETS = [
  { label: 'Sans limite', value: 0 },
  { label: '500 k tokens', value: 500_000 },
  { label: '2 M tokens', value: 2_000_000 },
  { label: '5 M tokens', value: 5_000_000 },
]

interface Account {
  key: string
  input: AgentInput
  label: string
  disconnected: boolean
}

function accountsOf(meta: LoopsMeta | null): Account[] {
  if (!meta) return []
  const out: Account[] = []
  for (const cli of ['claude', 'codex', 'agy'] as CLI[]) {
    const available = meta.clis.find(c => c.cli === cli)?.available ?? false
    const profiles = meta.accounts[cli] ?? []
    if (profiles.length === 0 && available) {
      out.push({ key: cli, input: { cli }, label: CLI_LABEL[cli], disconnected: false })
    }
    const seen = new Set<string>()
    for (const p of profiles) {
      const person = p.person?.trim() || ''
      if (seen.has(person)) continue
      seen.add(person)
      out.push({
        key: `${cli}:${person}`,
        input: { cli, ...(person ? { person } : {}) },
        label: `${CLI_LABEL[cli]}${person ? ` · ${person}` : ''}`,
        disconnected: !available || p.connected === false,
      })
    }
  }
  return out
}

export function NewLoopDialog({
  open,
  onOpenChange,
  meta,
  initialProject,
  onCreated,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  meta: LoopsMeta | null
  initialProject: string
  onCreated: (loop: AutoLoop) => void
}) {
  const [own, setOwn] = useState<ProjectsView>({ added: [], hidden: [] })
  const projects = useMemo(() => {
    const byPath = new Map<string, { name: string; path: string }>()
    for (const p of [...(meta?.projects ?? []).filter(p => p.is_git), ...own.added.filter(p => p.is_git)]) byPath.set(p.path, { name: p.name, path: p.path })
    for (const h of own.hidden) byPath.delete(h)
    return [...byPath.values()].sort((a, b) => a.name.localeCompare(b.name))
  }, [meta, own])
  const [newPath, setNewPath] = useState('')
  const [confirmCreate, setConfirmCreate] = useState<string | null>(null)
  const [removing, setRemoving] = useState<string | null>(null)
  const [pathBusy, setPathBusy] = useState(false)
  const [browsing, setBrowsing] = useState(false)
  const accounts = useMemo(() => accountsOf(meta), [meta])
  const [project, setProject] = useState('')
  const [objective, setObjective] = useState('')
  const [mode, setMode] = useState<'fix' | 'build'>('fix')
  const [chosen, setChosen] = useState<string[]>([])
  const [agentConfigs, setAgentConfigs] = useState<Record<string, { model: string; effort: string }>>({})
  const [parallel, setParallel] = useState(2)
  const [more, setMore] = useState(false)
  const [name, setName] = useState('')
  const [check, setCheck] = useState('')
  // Where the check comes from: typed (or tried) by the user, or found by Atlas in the
  // project's files. A found check is only a candidate: Atlas tries it on the base
  // and adopts it if it passes. `detection` says whether the project was read yet.
  const [checkOrigin, setCheckOrigin] = useState<'user' | 'detected'>('user')
  const [detection, setDetection] = useState<'idle' | 'reading' | 'done'>('idle')
  const checkRef = useRef(check)
  checkRef.current = check
  const [base, setBase] = useState('')
  const [objectiveCheck, setObjectiveCheck] = useState('')
  const [profileBusy, setProfileBusy] = useState(false)
  const [preview, setPreview] = useState<Awaited<ReturnType<typeof previewProject>> | null>(null)
  const [profileSaved, setProfileSaved] = useState(false)
  const [useProjectPolicy, setUseProjectPolicy] = useState(false)
  const [autoStart, setAutoStart] = useState(true)
  const [maxWaiting, setMaxWaiting] = useState(3)
  const [budget, setBudget] = useState(0)
  const [error, setError] = useState<string | null>(null)
  const [saving, setSaving] = useState(false)
  // Ready-made experts. Without a catalogue (older server, failed request) the form
  // works as before: the user writes the objective.
  const [catalog, setCatalog] = useState<ExpertsView | null>(null)
  const [expertId, setExpertId] = useState<string | null>(null)
  const expert = catalog?.experts.find(e => e.id === expertId) ?? null

  useEffect(() => {
    if (!open) return
    const initial = initialProject || projects[0]?.path || ''
    fetchProjects()
      .then(setOwn)
      .catch(() => {})
    fetchExperts()
      .then(view => setCatalog(view.experts.length > 0 ? view : null))
      .catch(() => setCatalog(null))
    setExpertId(null)
    setNewPath('')
    setConfirmCreate(null)
    setRemoving(null)
    setBrowsing(false)
    setProject(initial)
    setObjective('')
    setObjectiveCheck('')
    setMode('fix')
    // Two families by default: a second family confirms leads and reviews the code.
    const usable = accounts.filter(a => !a.disconnected)
    const firstPerFamily: string[] = []
    const families = new Set<CLI>()
    for (const a of usable) {
      if (!families.has(a.input.cli)) {
        families.add(a.input.cli)
        firstPerFamily.push(a.key)
      }
    }
    setChosen(firstPerFamily.slice(0, 2))
    setAgentConfigs({})
    setParallel(Math.min(2, Math.max(1, firstPerFamily.length)))
    setMore(false)
    setName('')
    setCheck('')
    setAutoStart(true)
    setMaxWaiting(3)
    setBudget(0)
    setError(null)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open])

  const profile = own.profiles?.[project]
  useEffect(() => {
    if (!open) return
    setBase(profile?.base ?? '')
    setCheck(profile?.check_command ?? '')
    setCheckOrigin('user')
    setBudget(profile?.daily_budget ?? 0)
    setPreview(null)
  }, [open, project, profile])
  // Without a check of the user's, read the project's files for one (nothing is run).
  const profileCheck = profile?.check_command ?? ''
  const profileBase = profile?.base ?? ''
  useEffect(() => {
    if (!open || !project || profileCheck) {
      setDetection('idle')
      return
    }
    let stale = false
    setDetection('reading')
    previewProject(project, profileBase, '')
      .then(result => {
        if (stale) return
        // Never over what the user typed meanwhile.
        if (result.suggestion && !checkRef.current.trim()) {
          setCheck(result.suggestion)
          setCheckOrigin('detected')
        }
        setDetection('done')
      })
      .catch(() => {
        if (!stale) setDetection('done')
      })
    return () => {
      stale = true
    }
  }, [open, project, profileCheck, profileBase])
  useEffect(() => {
    setProfileSaved(false)
    setUseProjectPolicy(false)
  }, [open, project])

  const tryProfile = async (command: string) => {
    setProfileBusy(true)
    setError(null)
    setPreview(null)
    try {
      const result = await previewProject(project, base, command)
      setPreview(result)
      if (!base) setBase(result.base)
      if (result.suggestion) {
        setCheck(result.suggestion)
        setCheckOrigin('detected')
      }
      // A check the user just saw pass is theirs: no need to try it again.
      if (command && command === check.trim() && result.check?.passed) setCheckOrigin('user')
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Le projet ne peut pas être vérifié.')
    } finally {
      setProfileBusy(false)
    }
  }

  const saveProfile = async () => {
    setProfileBusy(true)
    setError(null)
    try {
      const branch = base || (await previewProject(project, '', '')).base
      setOwn(await saveProjectProfile(project, { ...profile, base: branch, check_command: check.trim(), daily_budget: budget }))
      setProfileSaved(true)
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Profil non enregistré.')
    } finally {
      setProfileBusy(false)
    }
  }

  const selected = accounts.filter(a => chosen.includes(a.key))
  const families = new Set(selected.map(a => (a.input.cli === 'agy' ? 'google' : a.input.cli)))
  const workers = Math.min(parallel, Math.max(1, selected.length))
  const projectName = projects.find(p => p.path === project)?.name || project.split('/').pop() || ''

  const addPath = async (create: boolean, picked?: string) => {
    const path = (picked ?? newPath).trim()
    if (!path) return
    setPathBusy(true)
    setError(null)
    try {
      const res = await projectPath('add', path, create)
      setOwn(res.projects)
      if (res.project) setProject(res.project.path)
      setNewPath('')
      setConfirmCreate(null)
    } catch (err) {
      if (err instanceof NeedsCreation) {
        setConfirmCreate(err.missing ? 'Ce dossier n’existe pas. Atlas le crée, avec un dépôt git et un premier commit ?' : 'Ce dossier n’est pas un dépôt git. Atlas l’initialise, avec un premier commit ?')
      } else {
        setError(err instanceof Error ? err.message : 'Ajout impossible.')
      }
    } finally {
      setPathBusy(false)
    }
  }

  const removePath = async (path: string) => {
    setPathBusy(true)
    setError(null)
    try {
      const res = await projectPath('remove', path)
      setOwn(res.projects)
      if (project === path) setProject('')
      setRemoving(null)
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Retrait impossible.')
    } finally {
      setPathBusy(false)
    }
  }

  const toggle = (key: string) => setChosen(cur => (cur.includes(key) ? cur.filter(k => k !== key) : [...cur, key]))

  // An expert sets the go-ahead and how many leads may wait; both stay editable in
  // « Plus de réglages ». Leaving the expert brings the usual values back.
  const pickExpert = (id: string | null) => {
    const next = catalog?.experts.find(e => e.id === id) ?? null
    setExpertId(next?.id ?? null)
    setAutoStart(next ? next.auto_start : true)
    setMaxWaiting(next?.max_waiting || 3)
    setError(null)
  }

  const submit = async (start: boolean) => {
    if (!project) return setError('Choisis un projet.')
    if (!objective.trim() && !expert) return setError('Dis aux agents ce qu’ils doivent faire, ou choisis un expert.')
    if (!objective.trim() && expert?.needs_goal) return setError(`Décris ce que l’expert « ${expert.name} » doit construire.`)
    if (selected.length === 0) return setError('Choisis au moins un compte.')
    setSaving(true)
    setError(null)
    try {
      const res = await createLoop({
        project,
        objective: objective.trim(),
        // The expert chooses the type of loop and, unless set here, its diff rules.
        // Without an expert a loop looks for problems to fix; the type is only asked
        // when the server has no catalogue of experts.
        ...(expert ? { expert: expert.id } : { mode: catalog ? 'fix' : mode }),
        ...(useProjectPolicy ? { use_project_policy: true } : {}),
        ...(base.trim() ? { base: base.trim() } : {}),
        ...(objectiveCheck.trim() ? { objective_check: objectiveCheck.trim() } : {}),        ...(name.trim() ? { name: name.trim() } : {}),
        // A check found in the project and never tried is sent as a candidate.
        ...(check.trim() ? (checkOrigin === 'detected' ? { check_proposal: check.trim() } : { check_command: check.trim() }) : {}),
        agents: selected.map(a => {
          const cfg = agentConfigs[a.key]
          return {
            ...a.input,
            ...(cfg?.model ? { model: cfg.model } : {}),
            ...(cfg?.effort ? { effort: cfg.effort } : {}),
          }
        }),
        parallel: workers,
        max_waiting: maxWaiting,
        auto_start: autoStart,
        ...(budget ? { daily_budget: budget } : {}),
        start,
      })
      onCreated(res.loop)
      onOpenChange(false)
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Création impossible.')
    } finally {
      setSaving(false)
    }
  }

  return (
    <Dialog
      open={open}
      onOpenChange={onOpenChange}
      title="Nouvelle boucle"
      description="Choisis le projet et le résultat à obtenir."
      className={catalog ? '[inline-size:min(56rem,100%)]' : 'max-w-2xl'}
      footer={
        <>
          <Button variant="ghost" onClick={() => onOpenChange(false)} disabled={saving}>
            Annuler
          </Button>
          <Button variant="secondary" onClick={() => void submit(false)} loading={saving}>
            Enregistrer sans lancer
          </Button>
          <Button variant="primary" onClick={() => void submit(true)} loading={saving}>
            Lancer la boucle
          </Button>
        </>
      }
    >
      <div className="space-y-5 text-xs">
        {error && (
          <p role="alert" className="rounded-lg border border-destructive/40 bg-destructive/10 px-3 py-2 text-destructive">
            {error}
          </p>
        )}

        <Question n={1} title="Sur quel projet ?">
          <div className="flex max-h-40 flex-wrap gap-1.5 overflow-y-auto" role="radiogroup" aria-label="Projet">
            {projects.length === 0 && <p className="text-muted-foreground">Aucun projet : ajoute un chemin ci-dessous.</p>}
            {projects.map(p => (
              <span
                key={p.path}
                className={`inline-flex items-center rounded-lg border text-xs transition-colors ${
                  project === p.path ? 'border-primary/60 bg-primary/12 font-medium text-foreground' : 'border-border bg-background/60 text-muted-foreground hover:text-foreground'
                }`}
              >
                <button type="button" role="radio" aria-checked={project === p.path} onClick={() => setProject(p.path)} title={p.path} className="ui-focus-ring inline-flex items-center gap-1.5 rounded-l-lg py-2 pl-3 pr-1.5">
                  <FolderGit2 size={13} className={project === p.path ? 'text-primary' : ''} />
                  {p.name}
                </button>
                <button
                  type="button"
                  onClick={() => setRemoving(p.path)}
                  aria-label={`Retirer ${p.name} de la liste`}
                  title="Retirer de la liste (le dossier n’est pas supprimé)"
                  className="ui-focus-ring rounded-r-lg py-2 pl-1 pr-2 text-muted-foreground hover:text-destructive"
                >
                  <X size={12} />
                </button>
              </span>
            ))}
          </div>
          {removing && (
            <div className="flex flex-wrap items-center gap-2 rounded-lg border border-warning/40 bg-warning/10 px-3 py-2">
              <span className="min-w-0 flex-1 text-foreground">
                Retirer <span className="font-mono">{removing}</span> de la liste ? Le dossier reste sur le disque.
              </span>
              <Button size="sm" variant="secondary" loading={pathBusy} onClick={() => void removePath(removing)}>
                Retirer
              </Button>
              <Button size="sm" variant="ghost" onClick={() => setRemoving(null)}>
                Annuler
              </Button>
            </div>
          )}
          <form
            className="flex gap-2"
            onSubmit={e => {
              e.preventDefault()
              void addPath(false)
            }}
          >
            <input
              id="autoloop-new-path"
              value={newPath}
              onChange={e => {
                setNewPath(e.target.value)
                setConfirmCreate(null)
              }}
              placeholder="Ajouter un chemin : /root/Project/MonProjet"
              aria-label="Chemin du projet à ajouter"
              className="min-w-0 flex-1 rounded-lg border border-border bg-input px-3 py-1.5 font-mono text-xs text-foreground outline-none placeholder:font-sans placeholder:text-muted-foreground focus:border-primary"
            />
            <Button type="button" size="sm" variant="ghost" aria-expanded={browsing} onClick={() => setBrowsing(b => !b)} leadingIcon={<FolderOpen size={13} />}>
              Parcourir
            </Button>
            <Button type="submit" size="sm" variant="secondary" loading={pathBusy && !confirmCreate} disabled={!newPath.trim()} leadingIcon={<FolderPlus size={13} />}>
              Ajouter
            </Button>
          </form>
          {browsing && (
            <FolderPicker
              start={newPath.trim() || (project ? project.replace(/\/[^/]+\/?$/, '') || '/' : '')}
              onClose={() => setBrowsing(false)}
              onPick={path => {
                setBrowsing(false)
                setNewPath(path)
                void addPath(false, path)
              }}
            />
          )}
          {confirmCreate && (
            <div className="flex flex-wrap items-center gap-2 rounded-lg border border-primary/40 bg-primary/10 px-3 py-2">
              <span className="min-w-0 flex-1 text-foreground">{confirmCreate}</span>
              <Button size="sm" variant="primary" loading={pathBusy} onClick={() => void addPath(true)}>
                Créer
              </Button>
              <Button size="sm" variant="ghost" onClick={() => setConfirmCreate(null)}>
                Annuler
              </Button>
            </div>
          )}
        </Question>

        <Question n={2} title="Que doivent faire les agents ?" hint="Écris-le comme tu le dirais à quelqu’un. Les agents le relisent au début de chaque session.">
          {!catalog && <div className="grid gap-2 sm:grid-cols-2" role="radiogroup" aria-label="Type de boucle">
            {(
              [
                ['fix', 'Chercher et corriger', 'Les agents cherchent des problèmes et proposent des corrections, une par une.'],
                ['build', 'Construire avec un plan', 'Un agent découpe la fonctionnalité en étapes. Après ton accord, les étapes indépendantes peuvent avancer en parallèle.'],
              ] as const
            ).map(([id, label, hint]) => (
              <button
                key={id}
                type="button"
                role="radio"
                aria-checked={mode === id}
                onClick={() => setMode(id)}
                className={`ui-focus-ring rounded-lg border px-3 py-2 text-left ${mode === id ? 'border-primary/60 bg-primary/10' : 'border-border hover:border-border-strong'}`}
              >
                <span className="block text-xs font-medium text-foreground">{label}</span>
                <span className="block text-[11px] leading-snug text-muted-foreground">{hint}</span>
              </button>
            ))}
          </div>}
          <textarea
            aria-label="Objectif de la boucle"
            id="autoloop-objective"
            rows={3}
            value={objective}
            onChange={e => setObjective(e.target.value)}
            placeholder={
              expert
                ? expert.needs_goal
                  ? `Décris ce que l’expert « ${expert.name} » doit construire.`
                  : `Facultatif : précise ce que tu attends de l’expert « ${expert.name} ».`
                : catalog
                  ? 'Ex. : rendre la synchronisation hors ligne fiable, sans doublon après reconnexion. Ou choisis un expert ci-dessous.'
                  : 'Ex. : rendre la synchronisation hors ligne fiable, sans doublon après reconnexion.'
            }
            className="w-full resize-y rounded-lg border border-border bg-input px-3 py-2 text-[13px] leading-relaxed text-foreground outline-none placeholder:text-muted-foreground focus:border-primary"
          />
          {catalog && <ExpertSuggestions view={catalog} sentence={objective} picked={expertId} onPick={pickExpert} />}
          {!catalog && <div className="flex flex-wrap items-center gap-1.5">
            <span className="text-2xs text-muted-foreground">Exemples :</span>
            {EXAMPLES.map(ex => (
              <button
                key={ex.label}
                type="button"
                onClick={() => setObjective(ex.goal)}
                className="ui-focus-ring rounded-full border border-border bg-background/60 px-2.5 py-0.5 text-2xs text-muted-foreground transition-colors hover:border-primary/50 hover:text-foreground"
              >
                {ex.label}
              </button>
            ))}
          </div>}
          {catalog && <ExpertPicker view={catalog} picked={expertId} onPick={pickExpert} />}
        </Question>

        <Question n={3} title="Avec quels comptes ?" hint="Prends deux familles d’IA (Claude et Codex par exemple) : l’une confirme les pistes de l’autre et relit son code.">
          <div className="flex flex-wrap gap-1.5">
            {accounts.length === 0 && <p className="text-muted-foreground">Aucun compte détecté.</p>}
            {accounts.map(a => {
              const on = chosen.includes(a.key)
              return (
                <button
                  key={a.key}
                  type="button"
                  aria-pressed={on}
                  disabled={a.disconnected}
                  onClick={() => toggle(a.key)}
                  className={`ui-focus-ring inline-flex items-center gap-2 rounded-lg border px-2.5 py-1.5 text-left transition-colors disabled:opacity-40 ${
                    on ? 'border-primary/50 bg-primary/10 text-foreground' : 'border-dashed border-border text-muted-foreground hover:text-foreground'
                  }`}
                >
                  <span className={`flex h-4 w-4 items-center justify-center rounded border ${on ? 'border-primary bg-primary text-primary-foreground' : 'border-border'}`}>
                    {on && <Check size={11} strokeWidth={3} />}
                  </span>
                  <span className="h-2 w-2 rounded-full" style={{ background: CLI_COLOR[a.input.cli] }} aria-hidden="true" />
                  <span>{a.label}</span>
                  {a.disconnected && <span className="text-[10px]">déconnecté</span>}
                </button>
              )
            })}
          </div>
          {selected.length > 0 && (
            <div className="space-y-1.5 rounded-lg border border-border/60 bg-background/40 p-2.5">
              <div className="text-[11px] font-medium text-muted-foreground">Modèle et effort par agent</div>
              {selected.map(a => {
                const cfg = agentConfigs[a.key] ?? { model: '', effort: '' }
                return (
                  <div key={a.key} className="flex flex-col gap-1 sm:flex-row sm:items-center sm:gap-2">
                    <span className="inline-flex min-w-[130px] shrink-0 items-center gap-1.5 text-[11px] font-medium text-foreground">
                      <span className="h-2 w-2 rounded-full" style={{ background: CLI_COLOR[a.input.cli] }} aria-hidden="true" />
                      {a.label}
                    </span>
                    <AgentModelPicker
                      cli={a.input.cli}
                      person={a.input.person ?? ''}
                      agentLabelText={a.label}
                      model={cfg.model}
                      effort={cfg.effort}
                      compact
                      onChange={next => setAgentConfigs(prev => ({ ...prev, [a.key]: next }))}
                    />
                  </div>
                )
              })}
              <p className="text-[10px] leading-snug text-muted-foreground">
                Modèle : celui du compte si tu n’en choisis pas. {ROLE_EFFORT_HINT}
                {selected.some(a => a.input.cli === 'agy') && ' Antigravity n’a pas d’effort à part : il suit la variante du modèle.'}
              </p>
            </div>
          )}
          <div className="flex flex-wrap items-center gap-2 pt-1">
            <span className="text-foreground">Agents en même temps</span>
            <span className="inline-flex rounded-lg border border-border bg-input/70 p-0.5" role="radiogroup" aria-label="Agents en même temps">
              {[1, 2, 3].map(n => (
                <button
                  key={n}
                  type="button"
                  role="radio"
                  aria-checked={workers === n}
                  disabled={n > Math.max(1, selected.length)}
                  onClick={() => setParallel(n)}
                  className={`ui-focus-ring rounded-md px-3 py-1 font-mono disabled:opacity-35 ${workers === n ? 'bg-secondary font-semibold text-foreground' : 'text-muted-foreground hover:text-foreground'}`}
                >
                  {n}
                </button>
              ))}
            </span>
          </div>
        </Question>

        {project && (check.trim() || detection === 'done') && (
          <div
            role="status"
            aria-label="Contrôle de la boucle"
            className={`rounded-xl border px-3 py-2 text-2xs ${check.trim() ? 'border-border/70 text-muted-foreground' : 'border-warning/40 bg-warning/10 text-foreground'}`}
          >
            {check.trim() ? (
              <>
                <span className="font-medium text-foreground">{checkOrigin === 'detected' ? 'Contrôle trouvé dans le projet : ' : 'Contrôle : '}</span>
                <code className="break-all font-mono text-foreground">{check.trim()}</code>
                <span className="block">
                  {checkOrigin === 'detected'
                    ? `Atlas l’essaie sur ${base || 'la branche du projet'} au démarrage et ne le garde que s’il réussit. Ensuite, il le lance après chaque changement.`
                    : 'Atlas le lance après chaque changement : une tâche qui le fait échouer repart au codeur.'}
                </span>
              </>
            ) : (
              <>
                <span className="font-medium">Aucun contrôle trouvé dans ce projet.</span>
                <span className="block">
                  Les agents en proposeront un, qu’Atlas essaiera avant de l’adopter. Tant qu’il n’y en a pas, rien n’est vérifié : les tâches sortent « non vérifiées ». Tu peux en donner un dans « Plus de réglages ».
                </span>
              </>
            )}
          </div>
        )}

        <div className="rounded-xl border border-border/70">
          <button type="button" onClick={() => setMore(m => !m)} aria-expanded={more} className="ui-focus-ring flex w-full items-center justify-between gap-3 rounded-xl px-3 py-2.5 text-left">
            <span className="min-w-0">
              <span className="block font-medium text-foreground">Plus de réglages</span>
              <span className="block truncate text-2xs text-muted-foreground">
                {check.trim() ? `contrôle « ${check.trim()} »${checkOrigin === 'detected' ? ' à essayer' : ''}` : 'aucun contrôle'} · {autoStart ? 'feu vert automatique si sûr' : 'feu vert toujours par toi'} · {maxWaiting} pistes en attente au plus
                {budget ? ` · ${BUDGETS.find(b => b.value === budget)?.label || budget}/jour` : ' · sans plafond quotidien'}
              </span>
            </span>
            <ChevronDown size={15} className={`shrink-0 text-muted-foreground transition-transform ${more ? 'rotate-180' : ''}`} />
          </button>
          {more && (
            <div className="grid gap-3 border-t border-border/70 p-3 sm:grid-cols-2">
              <Field id="autoloop-base" label="Branche de livraison" wide>
                <input id="autoloop-base" value={base} onChange={e => setBase(e.target.value)} placeholder="Branche courante" className={inputCls} />
              </Field>
              <Field id="autoloop-check" label="Contrôle lancé par Atlas après chaque changement" wide>
                <input
                  id="autoloop-check"
                  value={check}
                  onChange={e => {
                    setCheck(e.target.value)
                    setCheckOrigin('user')
                  }}
                  placeholder="Ex. npm ci && npm test · go test ./..."
                  className={`${inputCls} font-mono`}
                />
                <span className="text-[10px] text-muted-foreground">
                  Lancé dans le dossier de chaque agent, une copie du projet : installe les dépendances la première fois. Un contrôle rouge sur {projectName || 'le projet'} devient une piste.
                </span>
              </Field>
              <Field id="autoloop-objective-check" label="Scénario de réussite avant / après" wide>
                <input id="autoloop-objective-check" value={objectiveCheck} onChange={e => setObjectiveCheck(e.target.value)} className={`${inputCls} font-mono`} />
                <span className="text-muted-foreground">Atlas essaie ce scénario avant de chercher un correctif. Code 0 si l’objectif est atteint, 1 si le comportement attendu échoue.</span>
              </Field>
              <div className="flex flex-wrap gap-2 sm:col-span-2">
                <Button size="sm" variant="secondary" disabled={!project || profileBusy} onClick={() => void tryProfile('')}>Détecter les réglages</Button>
                <Button size="sm" variant="secondary" disabled={!project || !check.trim() || profileBusy} onClick={() => void tryProfile(check.trim())}>Essayer le contrôle</Button>
                <Button size="sm" variant="secondary" disabled={!project || !objectiveCheck.trim() || profileBusy} onClick={() => void tryProfile(objectiveCheck.trim())}>Essayer le scénario</Button>
                <Button size="sm" variant="secondary" disabled={!project || profileBusy} onClick={() => void saveProfile()}>Réutiliser pour ce projet</Button>
                {profileSaved && <span role="status">Profil enregistré</span>}
              </div>
              {preview?.check && <details className="sm:col-span-2" open><summary>{preview.check.passed ? 'Contrôle réussi' : 'Contrôle échoué'} sur {preview.head.slice(0, 10)}</summary><pre className="max-h-36 overflow-auto whitespace-pre-wrap">{preview.check.output}</pre></details>}
              <label className="flex cursor-pointer items-start gap-2 sm:col-span-2">
                <input type="checkbox" checked={autoStart} onChange={e => setAutoStart(e.target.checked)} className="mt-0.5" />
                <span>
                  <span className="block text-foreground">Feu vert automatique quand c’est sûr</span>
                  <span className="block text-2xs text-muted-foreground">
                    Une piste de priorité 1 confirmée par deux familles d’IA, ou un contrôle rouge, part seule en code. Tu décides des autres. Les droits de fusion sont indiqués avant le lancement.
                  </span>
                </span>
              </label>
              <Field id="autoloop-waiting" label="Pistes qui peuvent t’attendre">
                <select id="autoloop-waiting" value={maxWaiting} onChange={e => setMaxWaiting(Number(e.target.value))} className={inputCls}>
                  <option value={1}>1 (le moins de tokens)</option>
                  <option value={3}>3</option>
                  <option value={6}>6</option>
                  {![1, 3, 6].includes(maxWaiting) && <option value={maxWaiting}>{maxWaiting}</option>}
                </select>
              </Field>
              <Field id="autoloop-budget" label="Budget par jour">
                <select id="autoloop-budget" value={budget} onChange={e => setBudget(Number(e.target.value))} className={inputCls}>
                  {BUDGETS.map(b => (
                    <option key={b.value} value={b.value}>
                      {b.label}
                    </option>
                  ))}
                </select>
              </Field>
              <Field id="autoloop-name" label="Nom" wide>
                <input id="autoloop-name" value={name} onChange={e => setName(e.target.value)} placeholder="Pris dans l’objectif si tu le laisses vide" className={inputCls} />
              </Field>
            </div>
          )}
        </div>

        {profile?.delivery_mode && profile.delivery_mode !== 'manual' && (
          <label className="flex items-center gap-2">
            <input type="checkbox" checked={useProjectPolicy} onChange={e => setUseProjectPolicy(e.target.checked)} />
            {profile.delivery_mode === 'shadow' ? 'Simuler les fusions' : 'Autoriser les fusions sous conditions'} pour la catégorie « {profile.delivery_kind} » selon le profil du projet
          </label>
        )}
        <p className="text-muted-foreground">
          {useProjectPolicy && profile?.delivery_mode === 'auto' ? 'Atlas peut fusionner les tâches autorisées après les contrôles obligatoires.' : 'Tu décides avant toute fusion.'}
        </p>
        <p className="rounded-xl border border-primary/25 bg-primary/[0.06] px-3.5 py-3 text-[13px] leading-relaxed text-foreground">
          {selected.length === 0 ? (
            'Choisis au moins un compte.'
          ) : (
            <>
              <strong>{selected.map(a => a.label).join(', ')}</strong> {selected.length > 1 ? 'vont chercher' : 'va chercher'} des pistes sur{' '}
              <strong>{projectName || '…'}</strong>
              {expert && (
                <>
                  {' '}
                  en expert <strong>« {expert.name} »</strong>
                </>
              )}
              , {workers > 1 ? `${workers} à la fois` : 'un à la fois'}. Rien n’est codé sans feu vert
              {autoStart ? ' (automatique pour les pistes sûres)' : ''}.{' '}
              {families.size > 1 ? 'Chaque changement est relu par une autre famille d’IA.' : 'Une seule famille d’IA : les relectures se feront entre comptes de la même famille.'}{' '}
            </>
          )}
        </p>
      </div>
    </Dialog>
  )
}

const inputCls =
  'w-full rounded-lg border border-border bg-input px-2.5 py-1.5 text-xs text-foreground outline-none placeholder:text-muted-foreground focus:border-primary'

function Question({ n, title, hint, children }: { n: number; title: string; hint?: string; children: React.ReactNode }) {
  return (
    <section className="space-y-2">
      <h3 className="flex items-center gap-2 text-[13px] font-semibold text-foreground">
        <span className="flex h-5 w-5 items-center justify-center rounded-full bg-primary/15 font-mono text-[11px] text-primary">{n}</span>
        {title}
      </h3>
      {hint && <p className="text-2xs text-muted-foreground">{hint}</p>}
      {children}
    </section>
  )
}

function Field({ id, label, wide, children }: { id: string; label: string; wide?: boolean; children: React.ReactNode }) {
  return (
    <div className={`flex flex-col gap-1 ${wide ? 'sm:col-span-2' : ''}`}>
      <label htmlFor={id} className="text-foreground">
        {label}
      </label>
      {children}
    </div>
  )
}
