import type { Expert, ExpertDomain, ExpertStat } from './autoloopApi'

/** Lower case, no accent, plain apostrophes: what keywords and searches are matched on. */
export function plain(text: string): string {
  return text
    .normalize('NFD')
    .replace(/[̀-ͯ]/g, '')
    .replace(/[’‘`]/g, "'")
    .toLowerCase()
    .replace(/\s+/g, ' ')
    .trim()
}

/** A keyword matches at the start of a word: "test" finds "tests", not "contester". */
function hasKeyword(text: string, keyword: string): boolean {
  let from = 0
  for (;;) {
    const i = text.indexOf(keyword, from)
    if (i < 0) return false
    if (i === 0 || !/[a-z0-9]/.test(text[i - 1])) return true
    from = i + 1
  }
}

/**
 * Experts whose keywords appear in the user's sentence, best first. It costs no
 * token: the sentence never leaves the browser. An expert that builds from a plan
 * comes after the others: its keywords are verbs anyone uses (« ajouter », « créer »),
 * while an expert of a domain matched on what the sentence is about.
 */
export function suggestExperts(sentence: string, experts: Expert[], max = 3): Expert[] {
  const text = plain(sentence)
  if (text.length < 3) return []
  const scored: { expert: Expert; score: number; order: number }[] = []
  experts.forEach((expert, order) => {
    let score = 0
    for (const k of expert.keywords) {
      // A longer keyword says more than a short one ("mot de passe" over "prix").
      if (hasKeyword(text, plain(k))) score += 1 + k.length / 10
    }
    if (score > 0) scored.push({ expert, score, order })
  })
  return scored
    .sort((a, b) => Number(a.expert.mode === 'build') - Number(b.expert.mode === 'build') || b.score - a.score || a.order - b.order)
    .slice(0, max)
    .map(s => s.expert)
}

/** Experts whose name, summary, domain or keywords contain every word of the search. */
export function searchExperts(query: string, experts: Expert[], domains: ExpertDomain[]): Expert[] {
  const words = plain(query).split(' ').filter(Boolean)
  if (words.length === 0) return []
  const domainName = new Map(domains.map(d => [d.id, d.name]))
  return experts.filter(e => {
    const hay = plain([e.name, e.short, e.mission, domainName.get(e.domain) ?? '', ...e.keywords, ...e.scouts].join(' '))
    return words.every(w => hay.includes(w))
  })
}

/**
 * What became of the leads of an expert, once decided: merged out of merged, refused
 * and failed. Null while nothing is decided, so that the page shows no made-up rate.
 */
export function outcome(stat: ExpertStat | undefined): { merged: number; decided: number } | null {
  if (!stat) return null
  const decided = stat.merged + stat.rejected + stat.failed
  return decided > 0 ? { merged: stat.merged, decided } : null
}

/**
 * What reviewers and Atlas observed of an expert's tasks: approved at the first review,
 * and passed by Atlas's check, out of the tasks reviewed. Unlike the merge rate, it
 * does not depend on what the user chose to merge: a task merged against two refusals
 * counts as merged, never as approved. Null while nothing was reviewed.
 */
export function reviewOutcome(stat: ExpertStat | undefined): { firstPass: number; verified: number; reviewed: number } | null {
  const reviewed = stat?.reviewed ?? 0
  return stat && reviewed > 0 ? { firstPass: stat.first_pass ?? 0, verified: stat.verified ?? 0, reviewed } : null
}

export function outcomeLabel(stat: ExpertStat | undefined): string | null {
  const o = reviewOutcome(stat)
  if (!o) return null
  const s = (n: number) => (n > 1 ? 's' : '')
  const approved = `${o.firstPass} approuvée${s(o.firstPass)} du premier coup sur ${o.reviewed} tâche${s(o.reviewed)} relue${s(o.reviewed)}`
  const verified = o.verified > 0 ? `${o.verified} vérifiée${s(o.verified)} par un contrôle` : 'aucune vérifiée par un contrôle'
  return `${approved} · ${verified}`
}
