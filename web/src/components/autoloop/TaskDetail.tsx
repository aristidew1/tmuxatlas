import { useEffect, useState } from 'react'
import { Check, GitMerge, RotateCcw, ShieldCheck, Sparkles, X, XCircle } from 'lucide-react'
import { Button } from '../ui'
import {
  FAMILY_LABEL,
  fetchDiff,
  formatTokens,
  weighted,
  type AutoLoop,
  type Task,
  type TaskAction,
  type TaskDiff,
} from './autoloopApi'
import { errorText, useData } from '../../lib/query'
import { diffKey } from './autoloopData'
import { KindBadge, OutsideNote, PriorityBadge, SeenBy, StateMark, VerdictPill, metricChange } from './parts'

const STATE_TEXT: Record<Task['state'], string> = {
  lead: 'Piste trouvée : rien n’est codé tant qu’elle n’a pas le feu vert.',
  approved: 'Feu vert donné : elle attend un agent libre.',
  coding: 'En train d’être codée.',
  reviewing: 'Le correctif attend une relecture.',
  ready: 'À décider. Atlas contrôle la fusion candidate avant de modifier la branche cible.',
  failed: 'Atlas a besoin de ton aide pour continuer.',
  merged: 'Fusionnée.',
  rejected: 'Écartée par l’utilisateur.',
  dropped: 'Abandonnée : rien à changer.',
}

export function TaskDetail({
  loop,
  task,
  busy,
  onAction,
  onClose,
}: {
  loop: AutoLoop
  task: Task
  busy: boolean
  onAction: (action: TaskAction, note?: string, reserved?: boolean) => void
  onClose: () => void
}) {
  const [note, setNote] = useState('')
  const [expected, setExpected] = useState<'merge' | 'ask' | 'stop'>('ask')
  const [reserved, setReserved] = useState(false)
  const hasCode = Boolean(task.branch || task.merge_commit) && ['reviewing', 'ready', 'failed', 'merged'].includes(task.state)

  useEffect(() => {
    setNote('')
    setExpected('ask')
    setReserved(false)
  }, [task.id])
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => e.key === 'Escape' && onClose()
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [onClose])
  // The diff of a version never changes: opening the task again shows it at once.
  const diffQuery = useData<TaskDiff>(
    [...diffKey(loop.id, task.id), task.version ?? 0, task.merge_commit ?? ''],
    signal => fetchDiff(loop.id, task.id, signal),
    { enabled: hasCode, staleTime: 60_000 },
  )
  const diff = hasCode ? (diffQuery.data ?? null) : null
  const diffError = hasCode && diffQuery.isError ? errorText(diffQuery.error, 'Diff indisponible') : null

  const reviews = task.reviews ?? []
  const spent = weighted(task.spent)

  return (
    <div className="fixed inset-0 z-50 flex justify-end bg-black/55 backdrop-blur-[2px]" onMouseDown={e => e.target === e.currentTarget && onClose()}>
      <aside role="dialog" aria-modal="true" aria-label={task.title} className="flex h-full w-full max-w-[600px] flex-col border-l border-border bg-card shadow-2xl">
        <header className="shrink-0 space-y-2 border-b border-border px-4 py-3.5">
          <div className="flex items-start justify-between gap-3">
            <div className="min-w-0 space-y-1">
              <div className="flex flex-wrap items-center gap-2">
                <KindBadge kind={task.kind} />
                <span className="text-[11px] text-muted-foreground">
                  #{task.number} · {loop.name}
                </span>
              </div>
              <h2 className="text-base font-semibold leading-snug text-foreground">{task.title}</h2>
            </div>
            <button type="button" onClick={onClose} aria-label="Fermer" className="ui-focus-ring rounded-md p-1.5 text-muted-foreground hover:bg-secondary hover:text-foreground">
              <X size={16} />
            </button>
          </div>
          <div className="flex flex-wrap items-center gap-x-3 gap-y-1.5 text-[11px] text-muted-foreground">
            <PriorityBadge importance={task.importance} why={task.importance_why} long />
            <span>fixée par les IA</span>
            <SeenBy families={task.seen_by ?? []} />
            {spent > 0 && <span className="tabular-nums">{formatTokens(spent)} tokens dépensés</span>}
          </div>
          <p className="text-xs text-foreground/85">{STATE_TEXT[task.state]}</p>
        </header>

        <div className="min-h-0 flex-1 space-y-4 overflow-y-auto px-4 py-4 text-xs">
          <Section title="Le problème">
            <p className="leading-relaxed text-foreground">{task.problem}</p>
          </Section>
          {task.proof && (
            <Section title="Indice rapporté par l’agent">
              <pre className="atlas-inset max-h-48 overflow-auto whitespace-pre-wrap rounded-lg p-2.5 font-mono text-[11px] text-foreground/90">{task.proof}</pre>
            </Section>
          )}
          {task.change && (
            <Section title="Ce que l’agent propose">
              <p className="leading-relaxed text-foreground">{task.change}</p>
            </Section>
          )}
          {task.summary && (
            <Section title="Ce que le codeur a changé">
              <p className="leading-relaxed text-foreground">{task.summary}</p>
              {task.risks && <p className="text-2xs text-warning">À surveiller : {task.risks}</p>}
            </Section>
          )}
          {(task.verdict || (task.violations ?? []).length > 0 || (task.restored_tests ?? []).length > 0) && (
            <Section title="Ce qu’Atlas a observé">
              <div className="flex flex-wrap items-center gap-2">
                <StateMark state={task.state} withLabel />
                <VerdictPill verdict={task.verdict} />
              </div>
              {(task.restored_tests ?? []).length > 0 && (
                <p className="text-warning">Le codeur avait modifié des tests existants : Atlas les a remis comme sur la base ({(task.restored_tests ?? []).join(', ')}).</p>
              )}
              {(task.violations ?? []).length > 0 && (
                <ul className="list-disc space-y-0.5 pl-4 text-destructive">
                  {(task.violations ?? []).map(v => (
                    <li key={v}>{v}</li>
                  ))}
                </ul>
              )}
            </Section>
          )}
          {task.experiment && (
            <Section title="Résultat sur l’objectif">
              <p className="font-medium">{objectiveResults[task.experiment.outcome] ?? task.experiment.outcome}</p>
              {task.experiment.message && <p>{task.experiment.message}</p>}
              <p className="text-muted-foreground">
                Référence {task.experiment.base.slice(0, 10)}
                {task.experiment.candidate && ` → candidat ${task.experiment.candidate.slice(0, 10)}`}
              </p>
              <CheckEvidence label="Avant" check={task.experiment.before} />
              <CheckEvidence label="Après" check={task.experiment.after} />
            </Section>
          )}
          {Boolean(task.experiment_history?.length) && (
            <details className="atlas-inset space-y-2 rounded-lg p-2.5">
              <summary>Essais précédents ({task.experiment_history!.length})</summary>
              {task.experiment_history!.map((exp, index) => (
                <div key={index} className="space-y-1">
                  <p>{objectiveResults[exp.outcome]} · {exp.base.slice(0, 10)}{exp.candidate && ` → ${exp.candidate.slice(0, 10)}`}</p>
                  <CheckEvidence label="Avant" check={exp.before} />
                  <CheckEvidence label="Après" check={exp.after} />
                </div>
              ))}
            </details>
          )}
          {task.delivery && (
            <Section title="Contrôles sur la fusion candidate">
              <p>Tâches {task.delivery.numbers.map(n => `#${n}`).join(', ')} · {task.delivery.base.slice(0, 10)} → {task.delivery.candidate.slice(0, 10)}</p>
              {task.merge_commit === task.delivery.candidate && <p>Ce commit a été fusionné sur {loop.base}.</p>}
              <CheckEvidence label="Non-régression" check={task.delivery.check} />
              <CheckEvidence label="Scénario ciblé" check={task.delivery.objective} />
              {task.delivery.metrics?.map(metric => <p key={metric.name}>{metric.name} : {metric.error || `${metric.base} → ${metric.value}`}</p>)}
              {!task.delivery.check && !task.delivery.objective && !task.delivery.metrics?.length && <p>Aucun contrôle configuré pour cette fusion.</p>}
            </Section>
          )}
          {(task.metrics ?? []).length > 0 && (
            <Section title="Métriques (base → tâche)">
              <ul className="space-y-0.5">
                {(task.metrics ?? []).map(mr => (
                  <li key={mr.name} className={`flex gap-2 tabular-nums ${mr.ok ? 'text-success' : 'text-destructive'}`}>
                    <span className="text-foreground">{mr.name}</span>
                    {mr.error ? (
                      <span>{mr.error}</span>
                    ) : (
                      <span>
{mr.base} → {mr.value}{mr.unit && ` ${mr.unit}`} ({mr.absolute ? `variation ${mr.change}` : metricChange(mr.change)}){mr.goal_met !== undefined && ` · seuil ${mr.goal_met ? "atteint" : "non atteint"}`}
                      </span>
                    )}
                  </li>
                ))}
              </ul>
            </Section>
          )}
          {task.last_check && (
            <Section title="Contrôle lancé par Atlas">
              <p className={`flex items-center gap-1.5 ${task.last_check.passed ? 'text-success' : task.base_red ? 'text-warning' : 'text-destructive'}`}>
                {task.last_check.passed ? <ShieldCheck size={14} /> : <XCircle size={14} />}
                <span className="font-mono">{task.last_check.command}</span>
                <span>
                  {task.last_check.passed ? '· vert' : task.base_red ? `· rouge, mais déjà rouge sur ${loop.base}` : '· échoué'}
                </span>
              </p>
              {!task.last_check.passed && task.last_check.output && (
                <pre className="atlas-inset max-h-40 overflow-auto whitespace-pre-wrap rounded-lg p-2.5 font-mono text-[11px] text-foreground/85">
                  {task.last_check.output}
                </pre>
              )}
            </Section>
          )}
          {task.prediction && (
            <Section title="Décision proposée par la politique de livraison">
              <p>{decisionText[task.prediction.action]} · {task.prediction.reason}</p>
              {task.prediction.proof && <CheckEvidence label="Contrôle de la fusion simulée" check={task.prediction.proof.check} />}
              {task.human_decision && <p>Décision humaine · {decisionText[task.human_decision]}</p>}
            </Section>
          )}
          {task.state === 'merged' && (
            <Section title="Suivi après livraison">
              {(task.observations ?? []).map((ob, index) => (
                <div key={index} className="space-y-1">
                  <p>{observationText[ob.outcome]}{ob.commit && ` · ${ob.commit.slice(0, 10)}`} · {new Date(ob.at).toLocaleString()}</p>
                  {ob.note && <p className="text-muted-foreground">{ob.note}</p>}
                  <CheckEvidence label="Contrôle rejoué" check={ob.check} />
                </div>
              ))}
              <input aria-label="Note de suivi" value={note} onChange={e => setNote(e.target.value)} placeholder="Ce que tu as observé…" className="w-full rounded border border-border bg-input p-2" />
              <div className="flex flex-wrap gap-2">
                <Button size="sm" variant="secondary" disabled={busy} onClick={() => onAction('confirmed', note.trim())}>Confirmer le gain</Button>
                <Button size="sm" variant="secondary" disabled={busy} onClick={() => onAction('regression', note.trim())}>Signaler une régression</Button>
                {(task.experiment?.command || loop.check_command) && <Button size="sm" variant="secondary" disabled={busy} onClick={() => onAction('recheck')}>Rejouer sur {loop.base}</Button>}
                {task.delivery && task.delivery.base !== task.delivery.candidate && !task.observations?.some(o => o.outcome === 'reverted') && (
                  <Button size="sm" variant="secondary" disabled={busy} onClick={() => onAction('prepare_revert')}>
                    Préparer le retour arrière ({task.delivery.numbers.length} tâche(s))
                  </Button>
                )}
              </div>
            </Section>
          )}
          {['ready', 'failed', 'rejected', 'dropped', 'merged'].includes(task.state) && (
            <details className="atlas-inset space-y-2 rounded-lg p-2.5">
              <summary className="cursor-pointer font-medium">Évaluation de la stratégie</summary>
              {task.evaluation ? (
                <>
                  <p>Résultat attendu · {decisionText[task.evaluation.expected]}{task.evaluation.reserved ? ' · cas réservé' : ''}</p>
                  {task.evaluation.decisions.map(d => <p key={d.strategy}>{strategyText[d.strategy]} · {decisionText[d.action]}</p>)}
                  {task.evaluation.replay && <>
                    <p>{objectiveResults[task.evaluation.replay.outcome]}</p>
                    {!!task.evaluation.replays?.length && <p>{task.evaluation.replays.map(outcome => objectiveResults[outcome]).join(' · ')}</p>}
                    <CheckEvidence label="Référence rejouée" check={task.evaluation.replay.before} />
                    <CheckEvidence label="Candidat rejoué" check={task.evaluation.replay.after} />
                  </>}
                  {task.evaluation.command && <Button size="sm" variant="secondary" disabled={busy} onClick={() => onAction('replay_evaluation')}>Rejouer le scénario historique</Button>}
                </>
              ) : (
                <>
                  <label className="flex flex-wrap items-center gap-2">Résultat attendu
                    <select value={expected} onChange={e => setExpected(e.target.value as typeof expected)} className="rounded bg-input p-1">
                      <option value="ask">Demander un avis</option>
                      <option value="merge">Fusionner</option>
                      <option value="stop">Arrêter</option>
                    </select>
                  </label>
                  <label className="flex items-center gap-2"><input type="checkbox" checked={reserved} onChange={e => setReserved(e.target.checked)} /> Réserver pour la validation finale</label>
                  <Button size="sm" variant="secondary" disabled={busy} onClick={() => onAction(`evaluation_${expected}`, note.trim(), reserved)}>Garder comme cas d’évaluation</Button>
                </>
              )}
            </details>
          )}
          {reviews.length > 0 && (
            <Section title="Relectures">
              <ul className="space-y-2">
                {reviews.map((r, i) => (
                  <li key={i} className="atlas-inset space-y-1 rounded-lg p-2.5">
                    <p className={`flex items-center gap-1.5 font-medium ${r.approve ? 'text-success' : 'text-warning'}`}>
                      {r.approve ? <Check size={13} /> : <RotateCcw size={13} />}
                      {FAMILY_LABEL[r.family] ?? r.family} {r.approve ? 'approuve' : 'demande une retouche'}
                      {r.same_family && <span className="text-[10px] font-normal text-muted-foreground">(même famille : aucune autre disponible)</span>}
                    </p>
                    {r.note && <p className="text-foreground/90">{r.note}</p>}
                    {r.risks && <p className="text-2xs text-muted-foreground">Risques : {r.risks}</p>}
                  </li>
                ))}
              </ul>
            </Section>
          )}
          {task.note && ['approved', 'coding'].includes(task.state) && (
            <p className="flex gap-1.5 rounded-lg border border-primary/30 bg-primary/10 px-2.5 py-1.5 text-2xs text-primary">
              <Sparkles size={12} className="mt-0.5 shrink-0" />
              <span className="whitespace-pre-wrap">{task.note}</span>
            </p>
          )}
          {hasCode && (
            <Section title={task.merge_commit ? 'Changement fusionné' : `Changement (contre ${loop.base})`}>
              {diffError && <p className="text-destructive">{diffError}</p>}
              {!diff && !diffError && <p className="text-muted-foreground">Chargement du diff…</p>}
              {diff && <DiffView diff={diff} />}
            </Section>
          )}
          {task.files && task.files.length > 0 && !hasCode && (
            <Section title="Fichiers probables">
              <ul className="atlas-inset space-y-0.5 rounded-lg p-2.5 font-mono text-[11px] text-foreground/90">
                {task.files.map(f => (
                  <li key={f}>{f}</li>
                ))}
              </ul>
            </Section>
          )}
        </div>

        <footer className="shrink-0 space-y-2 border-t border-border px-4 py-3">
          {['lead', 'ready', 'failed'].includes(task.state) && (
            <input
              id={`autoloop-note-${task.id}`}
              value={note}
              onChange={e => setNote(e.target.value)}
              placeholder={task.state === 'lead' ? 'Une précision ou la raison d’un refus (facultatif)…' : 'Ce qu’il faut retoucher, ou la raison d’un refus…'}
              aria-label="Note pour les agents"
              className="w-full rounded-lg border border-border bg-input px-3 py-2 text-xs text-foreground outline-none placeholder:text-muted-foreground focus:border-primary"
            />
          )}
          {['lead', 'approved', 'failed'].includes(task.state) && <div className="text-xs"><OutsideNote task={task} /></div>}
          {task.state === 'ready' && !loop.check_command && <p className="text-2xs text-warning">Aucune commande générale de non-régression configurée pour {loop.base}.</p>}
          <div className="flex flex-wrap justify-end gap-2">
            {['lead', 'approved', 'ready', 'failed', 'reviewing'].includes(task.state) && (
              <Button size="sm" variant="ghost" disabled={busy} onClick={() => onAction('reject', note.trim())} leadingIcon={<X size={13} />}>
                Refuser
              </Button>
            )}
            {task.state === 'lead' && !task.outside_all && (
              <Button size="sm" variant="primary" loading={busy} onClick={() => onAction('approve', note.trim())} leadingIcon={<Check size={13} />}>
                Donner le feu vert
              </Button>
            )}
            {(task.state === 'ready' || task.state === 'failed') && (
              <Button size="sm" variant="secondary" disabled={busy || !note.trim()} onClick={() => onAction('rework', note.trim())} leadingIcon={<RotateCcw size={13} />}>
                Retoucher
              </Button>
            )}
            {task.state === 'failed' && !task.outside_all && (
              <Button size="sm" variant="secondary" loading={busy} onClick={() => onAction('retry')} leadingIcon={<RotateCcw size={13} />}>
                Recoder
              </Button>
            )}
            {task.state === 'ready' && (
              <Button size="sm" variant="primary" loading={busy} onClick={() => onAction('merge')} leadingIcon={<GitMerge size={13} />}>
                Fusionner dans {loop.base}
              </Button>
            )}
            {(task.state === 'rejected' || task.state === 'dropped') && (
              <Button size="sm" variant="ghost" loading={busy} onClick={() => onAction('restore')}>
                Remettre dans « À décider »
              </Button>
            )}
          </div>
        </footer>
      </aside>
    </div>
  )
}

const decisionText: Record<string, string> = { ask: 'Demander un avis', stop: 'Arrêter', merge: 'Fusionner', reject: 'Refuser', pending: 'Vérification en cours' }
const strategyText = { review: 'Relectures selon la priorité', double_review: 'Deux relectures indépendantes' }
const observationText: Record<string, string> = {
  confirmed: 'Gain confirmé par l’utilisateur',
  regression: 'Régression signalée par l’utilisateur',
  sensor_failed: 'Le capteur de la branche a observé un échec',
  recheck_failed: 'Le contrôle échoue sur cette révision',
  recheck_passed: 'Le contrôle réussit sur cette révision',
  reverted: 'Retour arrière fusionné',
}

const objectiveResults: Record<string, string> = {
  pending: 'Problème reproduit sur la référence',
  gain: 'Gain démontré sur le scénario',
  no_gain: 'Le candidat échoue encore',
  already_satisfied: 'L’objectif était déjà satisfait',
  uncertain: 'Résultat incertain',
  interrupted: 'Essai interrompu',
}

function CheckEvidence({ label, check }: { label: string; check?: Task['last_check'] }) {
  if (!check) return null
  return (
    <details className="atlas-inset rounded-lg p-2">
      <summary className={check.passed ? 'text-success' : 'text-warning'}>
        {label} · {check.passed ? 'réussi' : 'échoué'}
      </summary>
      <p className="mt-1 break-all font-mono">{check.command}</p>
      {check.output && <pre className="mt-1 max-h-40 overflow-auto whitespace-pre-wrap font-mono">{check.output}</pre>}
    </details>
  )
}

function Section({ title, children }: { title: string; children: React.ReactNode }) {
  return (
    <section className="space-y-1.5">
      <h3 className="text-2xs font-semibold uppercase tracking-wider text-muted-foreground">{title}</h3>
      {children}
    </section>
  )
}

function DiffView({ diff }: { diff: TaskDiff }) {
  if (!diff.patch) return <p className="text-muted-foreground">Aucun changement.</p>
  return (
    <div className="space-y-2">
      {diff.stat && <pre className="overflow-x-auto whitespace-pre font-mono text-[11px] text-muted-foreground">{diff.stat}</pre>}
      <div className="atlas-inset max-h-[420px] overflow-auto rounded-lg py-1 font-mono text-[11px] leading-5">
        {diff.patch.split('\n').map((line, i) => (
          <div
            key={i}
            className={`whitespace-pre px-2 ${
              line.startsWith('+') && !line.startsWith('+++')
                ? 'atlas-diff-add'
                : line.startsWith('-') && !line.startsWith('---')
                  ? 'atlas-diff-del'
                  : line.startsWith('@@')
                    ? 'atlas-diff-hunk'
                    : 'text-foreground/85'
            }`}
          >
            {line || ' '}
          </div>
        ))}
      </div>
      {diff.truncated && <p className="text-2xs text-warning">Diff tronqué à 256 Ko.</p>}
    </div>
  )
}
