import { describe, expect, it } from 'vitest'
import rawCatalog from '../../../../pkg/autoloop/experts.json?raw'
import type { Expert, ExpertDomain } from './autoloopApi'
import { outcome, outcomeLabel, plain, reviewOutcome, searchExperts, suggestExperts } from './experts'

// The real catalogue: a keyword that stops matching a usual sentence fails here.
const catalog = JSON.parse(rawCatalog) as { domains: ExpertDomain[]; experts: Expert[] }
const experts = catalog.experts.map(e => ({ ...e, scouts: e.scouts ?? [], review: e.review ?? [], forbidden: e.forbidden ?? [] }))
const first = (sentence: string) => suggestExperts(sentence, experts)[0]?.id

describe('plain', () => {
  it('drops accents, case and typographic apostrophes', () => {
    expect(plain('  Données d’un AUTRE   client ')).toBe("donnees d'un autre client")
  })
})

describe('suggestExperts', () => {
  it('finds the expert of a usual sentence', () => {
    expect(first('Je veux être sûr qu’un client ne puisse jamais voir les données d’un autre.')).toBe('sec-acces')
    expect(first('Est-ce que mon produit est prêt à être vendu ?')).toBe('lancement-pret')
    expect(first('La page d’accueil ne donne pas envie.')).toBe('mkt-accueil')
    expect(first('Des clients n’arrivent pas à payer par carte bancaire')).toBe('vente-paiement')
    expect(first('Il y a des tests qui échouent de temps en temps')).toBe('test-instables')
    expect(first('Un nouvel utilisateur ne comprend pas quoi faire la première fois')).toBe('ux-premier-usage')
    expect(first('Il me faut des CGV et des mentions légales')).toBe('legal-pages')
    expect(first('Le site est illisible sur téléphone')).toBe('ux-mobile')
    expect(first('Est-ce que mon app est prête pour les stores ?')).toBe('stores-pret')
    expect(first('Mon app Android va-t-elle passer sur le Play Store ?')).toBe('stores-play')
    expect(first('Apple risque de refuser l’app iOS à la revue')).toBe('stores-apple')
    expect(first('Vendre le Premium par achats intégrés dans l’app')).toBe('stores-achats')
  })

  it('is not hijacked by the way a request is phrased', () => {
    expect(first('J’aimerais que la page de prix soit plus claire')).toBe('vente-prix')
    expect(first('J’aimerais que le paiement marche')).toBe('vente-paiement')
    expect(first('Il faudrait créer une page d’accueil qui donne envie')).toBe('mkt-accueil')
    expect(first('J’aimerais ajouter une nouvelle fonctionnalité d’export')).toBe('code-batisseur')
  })

  it('offers the builder for a sentence that asks to add something, after the expert of the domain', () => {
    const ids = (sentence: string) => suggestExperts(sentence, experts).map(e => e.id)
    expect(ids('Ajoute un export CSV')).toEqual(['code-batisseur'])
    expect(ids('Il faut créer un écran de réglages')).toEqual(['code-batisseur'])
    expect(ids('Ajouter un bouton pour annuler son abonnement')).toEqual(['vente-abonnement', 'code-batisseur'])
    expect(ids('Ajouter des tests sur la synchro')).not.toContain('code-batisseur')
    expect(ids('Corriger les bugs de la synchro')).not.toContain('code-batisseur')
  })

  it('suggests nothing when no keyword matches', () => {
    expect(suggestExperts('Bonjour, comment ça va ?', experts)).toEqual([])
    expect(suggestExperts('ab', experts)).toEqual([])
  })

  it('matches a keyword at the start of a word only', () => {
    const one = [{ ...experts[0], id: 'x', keywords: ['tester'] }]
    expect(suggestExperts('Je veux tester le paiement', one).map(e => e.id)).toEqual(['x'])
    expect(suggestExperts('Je veux contester une facture', one)).toEqual([])
  })

  it('returns at most three experts, best first', () => {
    const many = suggestExperts('sécurité : connexion, mot de passe, session, secret, injection sql, paiement', experts)
    expect(many).toHaveLength(3)
    expect(many[0].id).toBe('sec-connexion')
  })
})

describe('searchExperts', () => {
  it('searches names, summaries, domains and keywords without accents', () => {
    expect(searchExperts('stripe', experts, catalog.domains).map(e => e.id)).toEqual(['vente-paiement'])
    expect(searchExperts('ACCESSIBILITE', experts, catalog.domains).map(e => e.id)).toContain('ux-accessibilite')
    const security = searchExperts('sécurité', experts, catalog.domains).map(e => e.id)
    for (const e of experts.filter(e => e.domain === 'securite')) expect(security).toContain(e.id)
    expect(searchExperts('zzz', experts, catalog.domains)).toEqual([])
    expect(searchExperts('  ', experts, catalog.domains)).toEqual([])
  })
})

describe('outcome', () => {
  it('gives no rate while nothing is decided', () => {
    expect(outcome(undefined)).toBeNull()
    expect(outcome({ expert: 'x', loops: 2, leads: 4, merged: 0, rejected: 0, failed: 0 })).toBeNull()
    expect(outcomeLabel(undefined)).toBeNull()
  })

  it('counts merged leads out of the decided ones', () => {
    const stat = { expert: 'x', loops: 1, leads: 9, merged: 2, rejected: 1, failed: 1 }
    expect(outcome(stat)).toEqual({ merged: 2, decided: 4 })
  })

  it('shows what reviewers and Atlas observed, not what the user merged', () => {
    // Eleven tasks merged out of eleven, yet six were refused at their first review
    // and none was checked: the label must not read as a perfect score.
    const stat = { expert: 'x', loops: 1, leads: 11, merged: 11, rejected: 0, failed: 0, reviewed: 11, first_pass: 5, verified: 0 }
    expect(reviewOutcome(stat)).toEqual({ firstPass: 5, verified: 0, reviewed: 11 })
    expect(outcomeLabel(stat)).toBe('5 approuvées du premier coup sur 11 tâches relues · aucune vérifiée par un contrôle')
    expect(outcomeLabel({ ...stat, reviewed: 1, first_pass: 1, verified: 1 })).toBe('1 approuvée du premier coup sur 1 tâche relue · 1 vérifiée par un contrôle')
    expect(outcomeLabel({ ...stat, reviewed: 3, first_pass: 0, verified: 2 })).toBe('0 approuvée du premier coup sur 3 tâches relues · 2 vérifiées par un contrôle')
  })

  it('gives no figure while nothing was reviewed, or from a server that does not count reviews', () => {
    expect(reviewOutcome(undefined)).toBeNull()
    expect(outcomeLabel({ expert: 'x', loops: 1, leads: 4, merged: 2, rejected: 1, failed: 0 })).toBeNull()
    expect(outcomeLabel({ expert: 'x', loops: 1, leads: 4, merged: 0, rejected: 0, failed: 0, reviewed: 0, first_pass: 0, verified: 0 })).toBeNull()
  })
})
