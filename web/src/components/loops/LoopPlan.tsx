import { useEffect, useState } from 'react'
import { Check, Plus, Trash2 } from 'lucide-react'
import { Button } from '../ui'
import { saveLoopPlan, type LoopItem, type PlanStep } from './loopsApi'

export function LoopPlan({
  loop,
  onSaved,
  onError,
}: {
  loop: LoopItem
  onSaved: (loop: LoopItem) => void
  onError: (message: string) => void
}) {
  const [plan, setPlan] = useState<PlanStep[]>(loop.plan || [])
  const [busy, setBusy] = useState(false)
  const savedPlan = JSON.stringify(loop.plan || [])

  useEffect(() => {
    setPlan(JSON.parse(savedPlan) as PlanStep[])
  }, [loop.id, savedPlan])

  const active = loop.status === 'running' || loop.status === 'waiting_reset'
  const validatedCount = plan.filter(s => s.state === 'validated').length
  const progressPct = plan.length > 0 ? Math.round((validatedCount / plan.length) * 100) : 0

  return (
    <section className="atlas-inset space-y-3 rounded-xl p-3.5 text-xs">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h4 className="font-semibold text-foreground">
          Plan ·{' '}
          <span className="tabular-nums text-primary">
            {validatedCount}/{plan.length} étapes
          </span>
        </h4>
        {plan.length > 0 && (
          <span className="font-mono text-2xs tabular-nums text-muted-foreground">{progressPct}%</span>
        )}
      </div>

      {plan.length > 0 && (
        <div className="h-1.5 w-full overflow-hidden rounded-full bg-border/60">
          <div
            className="h-full rounded-full bg-success transition-all duration-300"
            style={{ width: `${progressPct}%` }}
          />
        </div>
      )}

      {active && (
        <p className="text-2xs text-muted-foreground">
          Mettez la boucle en pause pour modifier le plan. Les étapes cochées par l’agent sont des déclarations à examiner.
        </p>
      )}

      {plan.length === 0 ? (
        <p className="text-2xs text-muted-foreground">Aucune étape définie dans le plan.</p>
      ) : (
        <div className="space-y-1.5">
          {plan.map((step, i) => {
            const isValidated = step.state === 'validated'
            const isReview = !isValidated && (step.state === 'review' || step.done)
            const badgeText = isValidated
              ? 'Validée'
              : isReview
                ? 'Déclarée par l’agent'
                : step.state || 'À faire'
            return (
              <div
                key={step.id}
                className={`flex items-center gap-2 rounded-lg border px-2.5 py-2 transition-colors ${
                  isValidated
                    ? 'border-success/30 bg-success/10'
                    : isReview
                      ? 'border-warning/35 bg-warning/10'
                      : 'border-border/70 bg-background/50'
                }`}
              >
                <label className="relative flex shrink-0 cursor-pointer items-center justify-center">
                  <input
                    type="checkbox"
                    aria-label={`Terminer l’étape ${i + 1}`}
                    disabled={active || busy}
                    checked={isValidated}
                    onChange={e =>
                      setPlan(
                        plan.map(s =>
                          s.id === step.id
                            ? { ...s, state: e.target.checked ? 'validated' : 'todo', done: false }
                            : s,
                        ),
                      )
                    }
                    className="peer sr-only"
                  />
                  <span
                    aria-hidden="true"
                    className={`flex h-4 w-4 items-center justify-center rounded border transition-colors ${
                      isValidated
                        ? 'border-success bg-success text-primary-foreground'
                        : isReview
                          ? 'border-warning/70 bg-warning/15 text-warning'
                          : 'border-border bg-card'
                    } ${active || busy ? 'opacity-50' : ''}`}
                  >
                    {isValidated && <Check size={11} strokeWidth={3} />}
                  </span>
                </label>

                <input
                  aria-label={`Étape ${i + 1}`}
                  className={`min-w-0 flex-1 rounded-md border border-transparent bg-transparent px-1.5 py-1 text-xs text-foreground outline-none transition-colors focus:border-primary/60 focus:bg-input ${
                    isValidated ? 'text-muted-foreground line-through' : ''
                  }`}
                  disabled={active || busy}
                  value={step.title}
                  placeholder="Titre de l’étape…"
                  onChange={e =>
                    setPlan(plan.map(s => (s.id === step.id ? { ...s, title: e.target.value } : s)))
                  }
                />

                <span
                  className={`shrink-0 rounded-full border px-2 py-0.5 text-[10px] font-medium ${
                    isValidated
                      ? 'border-success/35 bg-success/15 text-success'
                      : isReview
                        ? 'border-warning/35 bg-warning/15 text-warning'
                        : 'border-border/70 bg-card text-muted-foreground'
                  }`}
                >
                  {badgeText}
                </span>

                {!active && (
                  <button
                    type="button"
                    disabled={busy}
                    aria-label={`Supprimer l’étape ${i + 1}`}
                    onClick={() => setPlan(plan.filter(s => s.id !== step.id))}
                    className="rounded p-1 text-muted-foreground transition-colors hover:bg-destructive/15 hover:text-destructive disabled:opacity-40"
                  >
                    <Trash2 size={13} />
                  </button>
                )}
              </div>
            )
          })}
        </div>
      )}

      {!active && (
        <div className="flex flex-wrap items-center gap-2 pt-1">
          <Button
            size="sm"
            variant="secondary"
            disabled={busy || plan.length >= 100}
            leadingIcon={<Plus size={13} />}
            onClick={() => setPlan([...plan, { id: crypto.randomUUID(), title: '', done: false }])}
          >
            Ajouter une étape
          </Button>
          <Button
            size="sm"
            variant="primary"
            loading={busy}
            disabled={busy || plan.some(s => !s.title.trim())}
            onClick={() => {
              setBusy(true)
              void saveLoopPlan(loop.id, plan)
                .then(onSaved)
                .catch(e => onError(String(e)))
                .finally(() => setBusy(false))
            }}
          >
            Enregistrer le plan
          </Button>
        </div>
      )}
    </section>
  )
}
