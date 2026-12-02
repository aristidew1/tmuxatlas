import { useEffect, useMemo, useState } from 'react'
import { Check, Hammer, Search, ShieldCheck, Sparkles, TriangleAlert, UserRound } from 'lucide-react'
import type { Expert, ExpertsView } from './autoloopApi'
import { outcomeLabel, searchExperts, suggestExperts } from './experts'

const GROUPS = [
  { id: 'vendre', label: 'Rendre le produit vendable' },
  { id: 'code', label: 'Code' },
] as const

/** The expert that reviews what is missing before selling: offered as a shortcut. */
const READY_TO_SELL = 'lancement-pret'
/** The expert that builds a feature from a plan: the other shortcut. */
const BUILDER = 'code-batisseur'

/**
 * Experts suggested from the sentence the user wrote, by keywords and without calling
 * any AI. Shown right under the sentence. Without an expert a loop looks for problems
 * to fix: a sentence that asks for a new feature is told so.
 */
export function ExpertSuggestions({
  view,
  sentence,
  picked,
  onPick,
}: {
  view: ExpertsView
  sentence: string
  picked: string | null
  onPick: (id: string | null) => void
}) {
  const { domains, experts } = view
  const suggested = useMemo(() => suggestExperts(sentence, experts).filter(e => e.id !== picked), [sentence, experts, picked])
  if (suggested.length === 0) return null
  const builder = picked === null ? suggested.find(e => e.mode === 'build') : undefined
  return (
    <div className="space-y-1.5">
      <div className="flex flex-wrap items-center gap-1.5 rounded-lg border border-primary/30 bg-primary/[0.06] px-2.5 py-2" aria-label="Experts proposés">
        <Sparkles size={13} className="shrink-0 text-primary" aria-hidden="true" />
        <span className="text-foreground">D’après ta phrase :</span>
        {suggested.map(e => (
          <button
            key={e.id}
            type="button"
            onClick={() => onPick(e.id)}
            aria-label={`Prendre l’expert ${e.name}`}
            className="ui-focus-ring rounded-full border border-primary/50 bg-background/70 px-2.5 py-0.5 text-foreground transition-colors hover:bg-primary/15"
          >
            {e.name} <span className="text-muted-foreground">· {domains.find(d => d.id === e.domain)?.name ?? e.domain}</span>
          </button>
        ))}
      </div>
      {builder && (
        <p role="note" className="flex items-start gap-2 rounded-lg border border-warning/40 bg-warning/10 px-2.5 py-1.5 text-foreground">
          <TriangleAlert size={13} className="mt-0.5 shrink-0 text-warning" aria-hidden="true" />
          <span>
            Ta phrase ressemble à une fonctionnalité à construire. Sans expert, les agents cherchent des problèmes à corriger : prends « {builder.name} » pour qu’ils construisent à partir d’un plan.
          </span>
        </p>
      )}
    </div>
  )
}

/** Picks a ready-made expert: a domain first, then an expert of that domain. */
export function ExpertPicker({ view, picked, onPick }: { view: ExpertsView; picked: string | null; onPick: (id: string | null) => void }) {
  const { domains, experts, stats } = view
  const current = experts.find(e => e.id === picked) ?? null
  const ordered = useMemo(() => GROUPS.map(g => ({ ...g, domains: domains.filter(d => d.group === g.id) })).filter(g => g.domains.length > 0), [domains])
  const [domain, setDomain] = useState(() => current?.domain ?? ordered[0]?.domains[0]?.id ?? '')
  const [query, setQuery] = useState('')
  useEffect(() => {
    if (current) setDomain(current.domain)
  }, [current])

  const statOf = useMemo(() => new Map(stats.map(s => [s.expert, s])), [stats])
  const searching = query.trim() !== ''
  const shown = searching ? searchExperts(query, experts, domains) : experts.filter(e => e.domain === domain)
  const domainName = (id: string) => domains.find(d => d.id === id)?.name ?? id
  const readyToSell = experts.find(e => e.id === READY_TO_SELL)
  const builder = experts.find(e => e.id === BUILDER)
  const withoutExpert = outcomeLabel(statOf.get(''))

  return (
    <div className="space-y-2.5 rounded-xl border border-border/70 p-3">
      <div className="flex flex-wrap items-baseline justify-between gap-x-3 gap-y-1">
        <h4 className="text-[13px] font-semibold text-foreground">Confier la boucle à un expert</h4>
        <span className="text-2xs text-muted-foreground">
          {experts.length} experts · {domains.length} domaines
        </span>
      </div>
      <p className="text-2xs text-muted-foreground">
        Un expert règle la boucle pour toi : ce que les agents cherchent, ce que le relecteur exige et les limites vérifiées par Atlas.
      </p>

      {current ? (
        <div className="flex flex-wrap items-center gap-x-2 gap-y-1 rounded-lg border border-primary/40 bg-primary/10 px-2.5 py-1.5" aria-label="Expert choisi">
          <Check size={13} strokeWidth={3} className="shrink-0 text-primary" aria-hidden="true" />
          <span className="min-w-0 flex-1 text-foreground">
            Expert choisi : <span className="font-medium">{current.name}</span> <span className="text-muted-foreground">· {domainName(current.domain)}</span>
          </span>
          <button type="button" onClick={() => onPick(null)} className="ui-focus-ring rounded-md px-2 py-0.5 text-muted-foreground underline-offset-2 hover:text-foreground hover:underline">
            Continuer sans expert
          </button>
        </div>
      ) : (
        <p className="flex items-start gap-2 rounded-lg border border-dashed border-border px-2.5 py-1.5 text-muted-foreground" aria-label="Aucun expert choisi">
          <UserRound size={13} className="mt-0.5 shrink-0" aria-hidden="true" />
          <span>
            Aucun expert choisi : les agents suivent ta phrase et cherchent des problèmes à corriger.{withoutExpert ? ` Chez toi, sans expert : ${withoutExpert}.` : ''}
          </span>
        </p>
      )}

      <div className="grid gap-2 sm:grid-cols-2">
        {readyToSell && picked !== READY_TO_SELL && (
          <button
            type="button"
            onClick={() => onPick(READY_TO_SELL)}
            className="ui-focus-ring flex items-center gap-2.5 rounded-lg border border-success/40 bg-success/[0.07] px-3 py-2 text-left transition-colors hover:bg-success/[0.12]"
          >
            <ShieldCheck size={16} className="shrink-0 text-success" aria-hidden="true" />
            <span className="min-w-0">
              <span className="block font-medium text-foreground">Ton produit est-il prêt à être vendu ?</span>
              <span className="block text-2xs text-muted-foreground">« {readyToSell.name} » fait le bilan de ce qui manque, du plus bloquant au moins bloquant.</span>
            </span>
          </button>
        )}
        {builder && picked !== BUILDER && (
          <button
            type="button"
            onClick={() => onPick(BUILDER)}
            className="ui-focus-ring flex items-center gap-2.5 rounded-lg border border-primary/40 bg-primary/[0.07] px-3 py-2 text-left transition-colors hover:bg-primary/[0.12]"
          >
            <Hammer size={16} className="shrink-0 text-primary" aria-hidden="true" />
            <span className="min-w-0">
              <span className="block font-medium text-foreground">Tu veux une nouvelle fonctionnalité ?</span>
              <span className="block text-2xs text-muted-foreground">« {builder.name} » propose un plan, puis la construit étape par étape après ton accord.</span>
            </span>
          </button>
        )}
      </div>

      <label className="relative block">
        <Search size={13} className="pointer-events-none absolute left-2.5 top-1/2 -translate-y-1/2 text-muted-foreground" aria-hidden="true" />
        <input
          type="search"
          value={query}
          onChange={e => setQuery(e.target.value)}
          placeholder="Chercher un expert : paiement, accessibilité, mots de passe…"
          aria-label="Chercher un expert"
          className="w-full rounded-lg border border-border bg-input py-1.5 pl-8 pr-2.5 text-xs text-foreground outline-none placeholder:text-muted-foreground focus:border-primary"
        />
      </label>

      <div className="grid gap-3 sm:grid-cols-[190px_minmax(0,1fr)]">
        <nav aria-label="Domaines d’experts" className={`flex flex-wrap content-start gap-1 sm:flex-col sm:flex-nowrap ${searching ? 'opacity-50' : ''}`}>
          {ordered.map((g, i) => (
            <div key={g.id} className="contents sm:block sm:space-y-0.5">
              <div className={`w-full px-2 pb-0.5 text-[10px] font-semibold uppercase tracking-wide text-muted-foreground ${i > 0 ? 'pt-2.5' : ''}`}>{g.label}</div>
              {g.domains.map(d => {
                const on = !searching && d.id === domain
                return (
                  <button
                    key={d.id}
                    type="button"
                    aria-pressed={on}
                    title={d.hint}
                    onClick={() => {
                      setQuery('')
                      setDomain(d.id)
                    }}
                    className={`ui-focus-ring flex items-center justify-between gap-2 rounded-md px-2 py-1 text-left transition-colors sm:w-full ${
                      on ? 'bg-primary/12 font-medium text-foreground' : 'text-muted-foreground hover:bg-secondary/60 hover:text-foreground'
                    }`}
                  >
                    <span className="truncate">{d.name}</span>
                    <span className="shrink-0 font-mono text-[10px] text-muted-foreground">{experts.filter(e => e.domain === d.id).length}</span>
                  </button>
                )
              })}
            </div>
          ))}
        </nav>

        <div className="min-w-0 space-y-2">
          {!searching && <p className="text-2xs text-muted-foreground">{domains.find(d => d.id === domain)?.hint}</p>}
          <div className="grid gap-1.5 sm:grid-cols-2" role="radiogroup" aria-label="Expert">
            {shown.map(e => {
              const on = e.id === picked
              const result = outcomeLabel(statOf.get(e.id))
              return (
                <button
                  key={e.id}
                  type="button"
                  role="radio"
                  aria-checked={on}
                  aria-label={`Expert ${e.name}`}
                  onClick={() => onPick(on ? null : e.id)}
                  className={`ui-focus-ring rounded-lg border px-2.5 py-2 text-left ${on ? 'border-primary/60 bg-primary/10' : 'border-border hover:border-border-strong'}`}
                >
                  <span className="flex flex-wrap items-baseline gap-x-1.5 font-medium text-foreground">
                    {on && <Check size={13} strokeWidth={3} className="shrink-0 self-center text-primary" aria-hidden="true" />}
                    <span className="min-w-0">{e.name}</span>
                    {searching && <span className="shrink-0 text-2xs font-normal text-muted-foreground">· {domainName(e.domain)}</span>}
                  </span>
                  <span className="block text-2xs leading-snug text-muted-foreground">{e.short}</span>
                  {result && <span className="mt-0.5 block text-[10px] text-success">Chez toi : {result}</span>}
                </button>
              )
            })}
          </div>
          {searching && shown.length === 0 && <p className="text-muted-foreground">Aucun expert pour « {query.trim()} ». Écris simplement ton objectif : la boucle marche aussi sans expert.</p>}
        </div>
      </div>

      {current && <ExpertDetail expert={current} domain={domainName(current.domain)} />}
    </div>
  )
}

/** What the picked expert sets, so that nothing is decided behind the user's back. */
function ExpertDetail({ expert, domain }: { expert: Expert; domain: string }) {
  const limits = [
    expert.max_files ? `${expert.max_files} fichiers au plus par tâche` : null,
    ...expert.forbidden.map(f => `chemin interdit : ${f}`),
    expert.allow_test_edits ? 'peut modifier les tests existants' : 'tests existants protégés',
  ].filter((x): x is string => x !== null)
  return (
    <section aria-label={`Ce que règle l’expert ${expert.name}`} className="space-y-2 rounded-lg border border-primary/30 bg-primary/[0.05] p-3">
      <div>
        <div className="text-2xs text-muted-foreground">
          {domain} · {expert.mode === 'build' ? 'construit avec un plan' : 'cherche et corrige'}
        </div>
        <p className="text-[13px] font-medium leading-snug text-foreground">{expert.mission}</p>
      </div>
      <div className="grid gap-x-4 gap-y-2 sm:grid-cols-2">
        {expert.scouts.length > 0 && <DetailList title="Les agents cherchent d’abord" items={expert.scouts} />}
        {expert.review.length > 0 && <DetailList title="Le relecteur exige en plus" items={expert.review} />}
        <DetailList title="Limites vérifiées par Atlas" items={limits} />
        <DetailList
          title="Feu vert"
          items={[expert.auto_start ? 'automatique pour les pistes sûres, modifiable dans « Plus de réglages »' : 'toujours donné par toi : rien n’est codé sans ton accord']}
        />
      </div>
      {expert.rule && (
        <p className="text-2xs text-muted-foreground">
          <span className="font-medium text-foreground">Règle donnée aux agents :</span> {expert.rule}
        </p>
      )}
      {expert.human && (
        <p role="note" className="rounded-md border border-warning/40 bg-warning/10 px-2.5 py-1.5 text-foreground">
          <span className="font-medium">Reste à ta main :</span> {expert.human}
        </p>
      )}
    </section>
  )
}

function DetailList({ title, items }: { title: string; items: string[] }) {
  return (
    <div className="min-w-0">
      <div className="text-2xs font-medium text-foreground">{title}</div>
      <ul className="mt-0.5 list-disc space-y-0.5 pl-4 text-2xs leading-snug text-muted-foreground">
        {items.map(item => (
          <li key={item}>{item}</li>
        ))}
      </ul>
    </div>
  )
}
