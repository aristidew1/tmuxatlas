# Temps réel et écritures sans attente

Le serveur annonce ce qui change. Les onglets ouverts relisent aussitôt la partie concernée, sans
recharger la page et sans relecture périodique. Les actions changent l'écran avant la réponse du
serveur.

## Côté serveur : `pkg/live`

- Un gestionnaire appelle `Changed(sujet)` après une écriture. L'appel ne bloque jamais : il marque
  le sujet et réveille une goroutine. Il peut donc être fait sous le verrou du gestionnaire.
- L'annonceur tient un compteur par sujet et le publie dans le flux d'état (`/ws/events`), comme
  métadonnée : `live` pour les sujets que tous les comptes entendent (`autoloop`, `loops`),
  `live-admin` pour ceux des pages d'administration.
- Une rafale donne une seule annonce. Un sujet est annoncé tout de suite après une période calme,
  puis au plus une fois toutes les 2 secondes (la relecture la plus rapide qu'elle remplace).
- Un compte au rôle « user » ne reçoit que `live` ; un changement qui ne touche que `live-admin`
  ne lui envoie rien (`DeltaEnvelope.OnlyAdminLive`).

Un sujet est **listé** quand son gestionnaire prend un crochet (`announcer.Hook(sujet)` ou
`Register`). Le navigateur n'arrête de relire un sujet que s'il est listé.

**Règle :** on ne liste un sujet que si chaque changement de ses données appelle `Changed`, y
compris les changements faits hors d'une requête (une action d'agent qui commence, une ligne de
sortie, une tâche de fond). Sinon la page reste figée. Le test
`TestEveryChangeOfALoopIsAnnounced` de `pkg/autoloop` vérifie les cas des boucles : ajoute-y
chaque nouveau cas.

| Sujet | Annoncé par | Ce qui reste relu à intervalle |
| --- | --- | --- |
| `autoloop` | `pkg/autoloop` : sauvegarde, action, journal, quota | une vérification par minute tant qu'une boucle tourne |
| `loops` | `pkg/loops` : sauvegarde | 10 s tant qu'une boucle est active ; la sortie d'une itération en cours, 2 s |
| `sudo` | `sudoService.onChange` | rien |
| `tui-watch` | `tuiwatch.Watch.OnSave` | rien |
| `db-backups` | `pkg/dbbackup` : début, fin, réglages, étapes d'une restauration | 3 s pendant un travail (progression), 15 s sinon (les bases sont des conteneurs) |
| `deploy` | `pkg/deploy` : début, étape, fin | 2 s pendant une opération (sortie des commandes), 20 s sinon |

Ne sont pas annoncés, parce que le serveur ne les change pas lui-même : les métriques et les
quotas (échantillons), les conteneurs, images et volumes (Docker), le statut ops (fichiers d'un
collecteur), les équipes d'agents (fichiers des CLI). Ces lectures restent périodiques ; elles
passent par le même cache, donc une page déjà ouverte s'affiche tout de suite.

## Côté navigateur

- `web/src/lib/query.ts` : un seul cache (TanStack Query) pour tout ce qui est lu.
  - `useData(clé, lecture, options)` lit. Le premier élément de la clé est le sujet
    (`['autoloop', 'list']`). `poll` est la période de secours tant que le sujet n'est pas annoncé
    (connexion coupée, serveur plus ancien) ; `always` est une période gardée même quand il l'est.
  - `write({ keys, apply, send })` écrit : `apply` retouche le cache tout de suite, `send` suit ;
    un refus remet le cache en place et relit le serveur. `scope` envoie les écritures d'un même
    objet l'une après l'autre : une tâche, un agent, jamais une commande longue, qui retiendrait
    tout ce qui la suit. `mark` signale une commande en route (`usePendingMarks`).
  - Une clé placée sous un sujet est relue à chaque annonce. Ce qui coûte ou ne change pas avec
    le sujet reste hors du préfixe (`['autoloop-diff', …]`, `['loops-meta']`).
- `web/src/lib/live.ts` lit les compteurs du flux d'état. Un compteur qui bouge relit toutes les
  requêtes dont la clé commence par le sujet.
  - Une rafale d'annonces donne un seul rafraîchissement, au bout de 120 ms.
  - Si une écriture optimiste de l'onglet est en route, la relecture attend qu'elle aboutisse (4 s au plus),
    pour ne pas écraser l'affichage optimiste par un état dépassé.
  - Après une coupure ou un redémarrage du serveur, tout ce qui est affiché est relu.
- Un onglet caché ne lit rien ; au retour, seules les données non annoncées sont relues.
- Le cache se vide à la déconnexion et quand le compte ou son rôle change.

**Ce qui est deviné, ce qui ne l'est pas.** Une modification de données dont le résultat est
connu d'avance s'affiche tout de suite : feu vert, refus, retouche, marche et arrêt d'une boucle
ou d'un projet, pause d'un agent, modèle et effort, rôle et activation d'un compte, attribution
d'un compte CLI, nom d'une passkey. Une commande qui agit sur le monde (fusion, contrôle,
déploiement, action sur un conteneur, sauvegarde, restauration) n'est jamais devinée : l'objet
passe « en cours » et le serveur dit le résultat.

**Hors du cache :** la page Secrets (rien n'y survit à la page) et le contenu des fichiers ouverts
dans l'éditeur. L'explorateur ne garde que les listes de dossiers déjà visités.

## Tests

- `pkg/live`, `pkg/state` (vue par compte), `pkg/autoloop` (`changed_test.go`).
- `web/src/lib/query.test.ts`, `web/src/lib/live.test.ts`, et les cas optimistes de
  `AutoLoopsPage.test.tsx`.
- `web/e2e/live.spec.ts` : un serveur à part, dans un vrai navigateur. Aucune relecture périodique,
  un changement vu en une seconde, l'écran qui change avant la réponse, le retour arrière sur un
  refus, la reprise des relectures pendant une coupure, et le tout avec un compte « user ».
