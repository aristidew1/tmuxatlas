import { useEffect, useRef, useState } from 'react'
import { FolderGit2, GitBranch, Infinity as InfinityIcon, Sparkles } from 'lucide-react'
import { Button, Dialog } from '../ui'
import { ProjectSelector } from './ProjectSelector'
import { SubscriptionPool } from './SubscriptionPool'
import { toWorkerInputs } from './loopHelpers'
import {
  createLoop,
  startLoop,
  updateLoop,
  type CLIAvailability,
  type LoopCLI,
  type LoopItem,
  type LoopWorker,
  type LoopsMeta,
} from './loopsApi'

interface LoopFormDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  editingLoop: LoopItem | null
  initialProject: string
  meta: LoopsMeta | null
  loops: LoopItem[]
  availableSubscriptions: LoopWorker[]
  availabilityByCLI: Partial<Record<LoopCLI, CLIAvailability>>
  onSaved: (loop: LoopItem, projectDir: string) => void
}

export function LoopFormDialog({
  open,
  onOpenChange,
  editingLoop,
  initialProject,
  meta,
  loops,
  availableSubscriptions,
  availabilityByCLI,
  onSaved,
}: LoopFormDialogProps) {
  const [formName, setFormName] = useState('')
  const [formProject, setFormProject] = useState('')
  const [formWorkers, setFormWorkers] = useState<LoopWorker[]>([])
  const [formModel, setFormModel] = useState('')
  const [formPrompt, setFormPrompt] = useState('')
  const [scope, setScope] = useState('')
  const [criteria, setCriteria] = useState('')
  const [verifyCommand, setVerifyCommand] = useState('')
  const [timeLimit, setTimeLimit] = useState(120)
  const [formContinuous, setFormContinuous] = useState(false)
  const [formMaxIter, setFormMaxIter] = useState(10)
  const [formDelay, setFormDelay] = useState(5)
  const [formAutoApprove, setFormAutoApprove] = useState(true)
  const [formUseWorktree, setFormUseWorktree] = useState(true)
  const [formStopWhenDone, setFormStopWhenDone] = useState(true)
  const [formError, setFormError] = useState<string | null>(null)
  const [savingLoop, setSavingLoop] = useState(false)

  const promptInputRef = useRef<HTMLTextAreaElement>(null)

  useEffect(() => {
    if (!open) return
    if (editingLoop) {
      const baseWorkers =
        editingLoop.workers && editingLoop.workers.length > 0
          ? editingLoop.workers
          : [
              {
                id: editingLoop.person ? `${editingLoop.cli}:${editingLoop.person}` : editingLoop.cli,
                cli: editingLoop.cli,
                person: editingLoop.person,
                enabled: true,
                paused: false,
                status: 'ready' as const,
                run_count: 0,
              },
            ]
      setFormName(editingLoop.name)
      setFormProject(editingLoop.project_dir)
      setFormWorkers(baseWorkers)
      setFormModel(editingLoop.model || '')
      setFormPrompt(editingLoop.prompt)
      setScope(editingLoop.scope || '')
      setCriteria(editingLoop.criteria || '')
      setVerifyCommand(editingLoop.verify_command || '')
      setTimeLimit(editingLoop.time_limit_minutes || 0)
      setFormContinuous(editingLoop.max_iterations === 0)
      setFormMaxIter(editingLoop.max_iterations > 0 ? editingLoop.max_iterations : 10)
      setFormDelay(editingLoop.delay_seconds)
      setFormAutoApprove(editingLoop.auto_approve)
      setFormUseWorktree(editingLoop.use_worktree)
      setFormStopWhenDone(editingLoop.stop_when_done)
      setFormError(null)
    } else {
      const proj = initialProject || meta?.projects[0]?.path || ''
      const initialWorkers = availableSubscriptions.map(sub => {
        const avail = availabilityByCLI[sub.cli]
        const cliOk = avail ? avail.available : true
        return {
          ...sub,
          enabled: cliOk,
          paused: false,
          status: cliOk ? ('ready' as const) : ('disabled' as const),
        }
      })
      setFormName('')
      setFormProject(proj)
      setFormWorkers(initialWorkers)
      setFormModel('')
      setFormPrompt(meta?.presets?.[0]?.prompt || '')
      setScope('')
      setCriteria('')
      setVerifyCommand('')
      setTimeLimit(120)
      setFormContinuous(false)
      setFormMaxIter(10)
      setFormDelay(5)
      setFormAutoApprove(true)
      setFormUseWorktree(true)
      setFormStopWhenDone(true)
      setFormError(null)
    }
  }, [open, editingLoop, initialProject, meta, availableSubscriptions, availabilityByCLI])

  const selectedProjectInfo = meta?.projects.find(p => p.path === formProject)

  const handleSave = async (startNow: boolean) => {
    if (!formProject.trim()) {
      setFormError('Sélectionnez un projet.')
      return
    }
    const enabledWorkers = formWorkers.filter(w => w.enabled)
    if (enabledWorkers.length === 0) {
      setFormError('Activez au moins un abonnement pour travailler sur ce projet.')
      return
    }
    if (!formPrompt.trim()) {
      setFormError('Décrivez l’objectif de la boucle.')
      return
    }
    const primary = enabledWorkers[0]
    setSavingLoop(true)
    setFormError(null)
    try {
      let saved: LoopItem
      if (editingLoop) {
        saved = await updateLoop({
          id: editingLoop.id,
          name: formName.trim(),
          cli: primary.cli,
          person: primary.person,
          model: formModel.trim(),
          workers: toWorkerInputs(formWorkers),
          prompt: formPrompt.trim(),
          mode: formContinuous ? 'maintenance' : 'mission',
          scope,
          criteria,
          verify_command: verifyCommand,
          time_limit_minutes: timeLimit,
          max_iterations: formContinuous ? 0 : formMaxIter,
          continuous: formContinuous,
          delay_seconds: formDelay,
          auto_approve: formAutoApprove,
          stop_when_done: formStopWhenDone,
        })
        if (startNow) {
          saved = await startLoop(saved.id)
        }
      } else {
        saved = await createLoop({
          name: formName.trim(),
          project_dir: formProject.trim(),
          cli: primary.cli,
          person: primary.person,
          model: formModel.trim(),
          workers: toWorkerInputs(formWorkers),
          prompt: formPrompt.trim(),
          mode: formContinuous ? 'maintenance' : 'mission',
          scope,
          criteria,
          verify_command: verifyCommand,
          time_limit_minutes: timeLimit,
          max_iterations: formContinuous ? 0 : formMaxIter,
          continuous: formContinuous,
          delay_seconds: formDelay,
          auto_approve: formAutoApprove,
          use_worktree: formUseWorktree,
          stop_when_done: formStopWhenDone,
          start_now: startNow,
        })
      }
      onSaved(saved, formProject.trim())
      onOpenChange(false)
    } catch (err) {
      setFormError(err instanceof Error ? err.message : 'Erreur lors de l’enregistrement.')
    } finally {
      setSavingLoop(false)
    }
  }

  return (
    <Dialog
      open={open}
      onOpenChange={onOpenChange}
      title={editingLoop ? 'Modifier la boucle' : 'Nouvelle boucle'}
      description="Configurez le projet, l’objectif, les limites et les comptes autorisés sur un seul écran."
      className="max-w-4xl"
      footer={
        <>
          <Button variant="secondary" onClick={() => onOpenChange(false)} disabled={savingLoop}>
            Annuler
          </Button>
          <Button variant="secondary" onClick={() => void handleSave(false)} loading={savingLoop}>
            Enregistrer
          </Button>
          <Button variant="primary" onClick={() => void handleSave(true)} loading={savingLoop}>
            {editingLoop ? 'Enregistrer & Démarrer' : 'Créer & Démarrer'}
          </Button>
        </>
      }
    >
      <div className="flex flex-col gap-4 text-xs">
        {formError && (
          <div role="alert" className="rounded-lg border border-destructive/40 bg-destructive/10 px-3 py-2 text-destructive">
            {formError}
          </div>
        )}

        {/* Quick objective presets */}
        {(meta?.presets?.length ?? 0) > 0 && (
          <div>
            <div className="mb-1.5 flex items-center gap-1.5 text-2xs font-semibold uppercase tracking-wider text-muted-foreground">
              <Sparkles size={12} className="text-primary" />
              Modèles d’objectif
            </div>
            <div className="flex flex-wrap gap-1.5">
              {meta?.presets?.map(preset => (
                <button
                  key={preset.id}
                  type="button"
                  onClick={() => {
                    setFormPrompt(preset.prompt)
                    if (!formName.trim()) setFormName(preset.label)
                  }}
                  title={preset.description}
                  className="rounded-full border border-border bg-secondary/60 px-2.5 py-1 text-2xs font-medium text-foreground transition-colors hover:border-primary/50 hover:text-primary"
                >
                  {preset.label}
                </button>
              ))}
            </div>
          </div>
        )}

        <div className="grid grid-cols-1 gap-4 lg:grid-cols-[1.2fr_1fr]">
          {/* Left Column: Project & Mission */}
          <div className="space-y-3">
            {editingLoop ? (
              <div className="atlas-inset flex items-center gap-2 rounded-xl px-3 py-2">
                <FolderGit2 size={14} className="shrink-0 text-primary" />
                <span className="truncate font-mono text-xs text-foreground">{formProject}</span>
              </div>
            ) : (
              <div>
                <div className="mb-1.5 font-medium text-foreground">Projet</div>
                <ProjectSelector
                  projects={meta?.projects ?? []}
                  value={formProject}
                  onChange={setFormProject}
                  loops={loops}
                  compact
                  inputId="loop-modal-project"
                />
              </div>
            )}

            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <div>
                <label className="mb-1 block font-medium text-foreground" htmlFor="loop-name">
                  Nom (optionnel)
                </label>
                <input
                  id="loop-name"
                  type="text"
                  value={formName}
                  onChange={e => setFormName(e.target.value)}
                  placeholder="Ex : Amélioration continue"
                  className="w-full rounded-lg border border-border bg-background px-2.5 py-1.5 text-foreground outline-none focus:border-primary"
                />
              </div>
              <div>
                <label className="mb-1 block font-medium text-foreground" htmlFor="loop-model">
                  Modèle (optionnel)
                </label>
                <input
                  id="loop-model"
                  type="text"
                  value={formModel}
                  onChange={e => setFormModel(e.target.value)}
                  placeholder="Défaut du CLI"
                  className="w-full rounded-lg border border-border bg-background px-2.5 py-1.5 font-mono text-foreground outline-none focus:border-primary"
                />
              </div>
            </div>

            <div>
              <label className="mb-1 block font-medium text-foreground" htmlFor="loop-prompt">
                Objectif / Instructions de boucle
              </label>
              <textarea
                id="loop-prompt"
                ref={promptInputRef}
                rows={4}
                value={formPrompt}
                onChange={e => setFormPrompt(e.target.value)}
                placeholder="Décrivez ce que chaque itération doit chercher et améliorer…"
                className="w-full rounded-lg border border-border bg-background px-2.5 py-1.5 text-foreground outline-none focus:border-primary"
              />
            </div>

            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <label className="block">
                <span className="mb-1 block font-medium text-foreground">Périmètre</span>
                <input
                  type="text"
                  value={scope}
                  onChange={e => setScope(e.target.value)}
                  placeholder="Dossiers ou modules ciblés"
                  className="w-full rounded-lg border border-border bg-background px-2.5 py-1.5 font-mono text-foreground outline-none focus:border-primary"
                />
              </label>
              <label className="block">
                <span className="mb-1 block font-medium text-foreground">Critères de réussite</span>
                <input
                  type="text"
                  value={criteria}
                  onChange={e => setCriteria(e.target.value)}
                  placeholder="Comment vérifier que l’objectif est atteint ?"
                  className="w-full rounded-lg border border-border bg-background px-2.5 py-1.5 text-foreground outline-none focus:border-primary"
                />
              </label>
            </div>

            <div>
              <label className="mb-1 block font-medium text-foreground" htmlFor="loop-verify">
                Commande de vérification Atlas (optionnelle, max 5 min)
              </label>
              <input
                id="loop-verify"
                type="text"
                value={verifyCommand}
                onChange={e => setVerifyCommand(e.target.value)}
                placeholder="Ex. npm test"
                className="w-full rounded-lg border border-border bg-background px-2.5 py-1.5 font-mono text-foreground outline-none focus:border-primary"
              />
            </div>
          </div>

          {/* Right Column: Autonomy, Limits & Relay Pool */}
          <div className="space-y-3">
            <div className="atlas-inset space-y-3 rounded-xl p-3.5">
              <div className="text-2xs font-semibold uppercase tracking-wider text-muted-foreground">
                Régime & isolation
              </div>

              <div className="flex flex-wrap items-center gap-2">
                <button
                  type="button"
                  onClick={() => setFormContinuous(false)}
                  className={`flex-1 rounded-lg border px-2.5 py-1.5 text-xs transition-colors ${
                    !formContinuous
                      ? 'border-primary/50 bg-primary/15 font-medium text-primary'
                      : 'border-border bg-background text-muted-foreground'
                  }`}
                >
                  Mission
                </button>
                <button
                  type="button"
                  onClick={() => setFormContinuous(true)}
                  className={`inline-flex flex-1 items-center justify-center gap-1 rounded-lg border px-2.5 py-1.5 text-xs transition-colors ${
                    formContinuous
                      ? 'border-primary/50 bg-primary/15 font-medium text-primary'
                      : 'border-border bg-background text-muted-foreground'
                  }`}
                >
                  <InfinityIcon size={13} />
                  Entretien continu
                </button>
              </div>

              <div className="grid grid-cols-2 gap-2.5 sm:grid-cols-3">
                {!formContinuous && (
                  <div>
                    <label className="mb-1 block text-2xs text-muted-foreground" htmlFor="loop-max-iter">
                      Max passes
                    </label>
                    <input
                      id="loop-max-iter"
                      type="number"
                      min={1}
                      max={1000}
                      value={formMaxIter}
                      onChange={e => setFormMaxIter(Math.max(1, Math.min(1000, Number(e.target.value) || 1)))}
                      className="w-full rounded-lg border border-border bg-background px-2.5 py-1.5 tabular-nums text-foreground"
                    />
                  </div>
                )}
                <div>
                  <label className="mb-1 block text-2xs text-muted-foreground" htmlFor="loop-time-limit">
                    Temps max (min)
                  </label>
                  <input
                    id="loop-time-limit"
                    type="number"
                    min={0}
                    max={10080}
                    value={timeLimit}
                    onChange={e => setTimeLimit(Math.max(0, Math.min(10080, Number(e.target.value) || 0)))}
                    className="w-full rounded-lg border border-border bg-background px-2.5 py-1.5 tabular-nums text-foreground"
                  />
                </div>
                <div>
                  <label className="mb-1 block text-2xs text-muted-foreground" htmlFor="loop-delay">
                    Pause entre passes (s)
                  </label>
                  <input
                    id="loop-delay"
                    type="number"
                    min={0}
                    max={3600}
                    value={formDelay}
                    onChange={e => setFormDelay(Math.max(0, Math.min(3600, Number(e.target.value) || 0)))}
                    className="w-full rounded-lg border border-border bg-background px-2.5 py-1.5 tabular-nums text-foreground"
                  />
                </div>
              </div>

              <div className="flex flex-col gap-2 pt-1 text-foreground">
                <label className="flex cursor-pointer items-center gap-2">
                  <input
                    type="checkbox"
                    checked={formAutoApprove}
                    onChange={e => setFormAutoApprove(e.target.checked)}
                  />
                  <span>Exécution autonome sans confirmation manuelle</span>
                </label>
                <label className="flex cursor-pointer items-center gap-2">
                  <input
                    type="checkbox"
                    checked={formStopWhenDone}
                    onChange={e => setFormStopWhenDone(e.target.checked)}
                  />
                  <span>Arrêter la boucle dès que l’agent signale LOOP_DONE</span>
                </label>
                {!editingLoop && (selectedProjectInfo?.is_git ?? true) && (
                  <label className="flex cursor-pointer items-center gap-2">
                    <input
                      type="checkbox"
                      checked={formUseWorktree}
                      onChange={e => setFormUseWorktree(e.target.checked)}
                    />
                    <GitBranch size={12} className="text-primary" />
                    <span>Isoler les modifications dans un worktree Git dédié</span>
                  </label>
                )}
              </div>
            </div>

            <SubscriptionPool
              mode="draft"
              availableSubscriptions={availableSubscriptions}
              availabilityByCLI={availabilityByCLI}
              workers={formWorkers}
              onChangeWorkers={setFormWorkers}
            />
          </div>
        </div>
      </div>
    </Dialog>
  )
}
