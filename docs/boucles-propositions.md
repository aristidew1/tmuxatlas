# Boucles par propositions

Une boucle par propositions confie un projet git à un relais d’agents (Claude, Codex, Antigravity), chacun sur un compte choisi. Chaque passe traite un seul problème. Chaque correctif attend ta décision : rien n’est fusionné dans ta branche, poussé ou déployé sans toi.

C’est le mode proposé par « Nouvelle boucle ». La mission classique, où l’agent modifie directement le dossier, reste disponible depuis la même fenêtre.

## Réglages

- **Projet** : un dépôt git avec au moins un commit. La recherche des projets descend dans les dépôts imbriqués (`~/Project/Atelier/Project/Voyagio`), sans parcourir `node_modules`, `vendor`, `dist`, `build`…
- **Missions** : une ou plusieurs parmi Améliorer le projet, Corriger les bugs connus, Trouver et corriger des bugs, Sécurité, Tests manquants, Interface & UX, Performance, plus un choix libre. Les recherches de pistes alternent les missions.
- **Relais** : les couples agent + compte, dans l’ordre choisi. « Changer d’agent à chaque passe » passe au suivant à chaque action ; « Garder un agent jusqu’à sa limite » le garde tant que son quota tient. Un compte à court est sauté, comme dans les autres boucles.
- **Pistes repérées** : « je valide chacune », ou acceptées seules à partir d’une importance (de 5/5 à « toutes »).
- **Pause à N décisions** : le relais s’arrête de travailler quand N propositions attendent ta décision (3 par défaut).
- **Revue croisée** : un autre agent relit les correctifs d’importance 3 et 4, deux autres agents pour une importance 5. Sans revue croisée, ou pour une importance 1 et 2, il n’y a pas de relecture.
- **Tests complets** (`verify_command`) et **tests rapides** (`proposal.quick_verify_command`, importance 1 à 3). Atlas les lance lui-même dans le dossier de la proposition, avec un délai de 15 minutes. Ce dossier est une copie neuve du projet : la commande installe les dépendances (`npm ci && npm test`).

L’importance, l’acceptation automatique, la limite de décisions et la revue croisée se changent pendant que la boucle tourne. Le reste demande d’arrêter la boucle.

## Cycle d’une proposition

1. **Recherche** : un agent explore le projet sur une copie à jour (`<données>/loops/worktrees/<boucle>/exploration`) et rend au plus 3 pistes, chacune avec une importance de 1 à 5 et sa raison. Atlas efface tout changement fait pendant la recherche. Les pistes déjà connues sont ignorées ; les pistes refusées, avec ta raison, sont rappelées aux agents.
2. **Piste repérée** : elle part seule en correction si son importance atteint le seuil, sinon elle attend « Corrige » ou « Ignore ».
3. **Correctif** : un agent corrige ce seul problème dans un dossier dédié, sur la branche `atlas/<projet>-<id>/p<n>-<titre>`. Atlas commite, puis lance les tests. Un échec observé est transmis à l’agent suivant ; après deux échecs, la proposition arrive quand même chez toi, marquée « tests en échec ». Un agent qui ne change rien abandonne la proposition (« Rien à changer »).
4. **Revue croisée** : l’agent suivant relit le diff. « reject » renvoie en correction avec sa note, une fois ; au second rejet, tu décides. Si aucun autre agent ne peut relire dans les 15 minutes (quotas épuisés), l’agent relit son propre correctif et c’est indiqué.
5. **À toi de décider** :
   - **Accepter** fusionne la branche dans `atlas/<projet>-<id>/acceptees` par un commit de fusion, sans toucher à ton dossier ni à ta branche. Pour récupérer le travail : `git merge atlas/<projet>-<id>/acceptees`. Si cette branche est ouverte dans un dossier, Atlas refuse de la déplacer. En cas de conflit avec une proposition déjà acceptée, la proposition repart en correction pour l’intégrer.
   - **Retoucher** renvoie la branche au prochain agent avec ta remarque.
   - **Refuser** supprime la branche ; ta raison guide les recherches suivantes.

Les agents prennent toujours le travail le plus important d’abord : relectures, puis correctifs, par importance décroissante. Une recherche n’a lieu que lorsque rien n’est à corriger ni à relire.

## Plusieurs agents à la fois

Chaque agent libre du relais prend une action différente, en même temps que les autres : un correctif ou une relecture par proposition, chacun dans le dossier de sa proposition, et une seule recherche de pistes à la fois. Un compte ne fait qu’une action à la fois, même entre boucles. « En parallèle » (tableau et fenêtre de création) limite le nombre d’agents au travail ; par défaut, tous ceux du relais.

La limite de décisions compte les correctifs en cours : avec une limite de 3, au plus trois correctifs sont lancés tant que rien n’attend ta décision. Pause et arrêt laissent finir ou coupent les actions en cours, puis s’appliquent. Les opérations git communes au dépôt (créer une branche ou un dossier, fusionner) passent l’une après l’autre.

## Modèle de chaque agent

Dans « Ordre du relais », chaque agent a son modèle : par défaut celui réglé sur son compte, ou un modèle de la liste de son CLI. La liste vient du compte lui-même : alias de Claude Code (`opus`, `sonnet`, `haiku`) et options propres au compte, catalogue de Codex (`models_cache.json`), et `agy models` pour Antigravity. Elle est gardée six heures et relue après une mise à jour du CLI. Le modèle choisi est passé avec `--model` à chaque action de cet agent.

## Fusionner dans ta branche

Dès qu’une proposition est acceptée, « Fusionner dans <branche> » (bandeau du tableau et carte de la proposition) amène les propositions acceptées dans la branche du projet d’où la boucle est partie.

- Atlas simule d’abord la fusion, sans rien toucher.
- Sans conflit : si la branche est ouverte dans ton dossier, Atlas fusionne directement s’il n’y a aucune modification indexée (`git add`) ni de modification locale sur les fichiers touchés par la fusion (sinon il le signale sans rien écraser) ; si elle n’est ouverte nulle part, Atlas déplace la branche sans toucher aucun dossier. Un commit de fusion est créé.
- Avec un conflit : ton dossier n’est jamais mis en conflit. Un agent du relais fusionne ta branche dans une copie des propositions acceptées, résout les conflits en gardant les deux intentions, puis Atlas lance les tests complets. S’ils passent, la branche des acceptées avance et la fusion dans ta branche se termine toute seule. S’ils échouent, rien n’est fusionné et le bandeau propose de réessayer. La boucle démarre si elle était à l’arrêt.
- Une proposition fusionnée porte « dans <branche> ».

## Comptes et fin d’usage

Les agents utilisent les comptes du lanceur intégré (voir [comptes-cli.md](comptes-cli.md)). Un compte déconnecté n’est pas proposé ; dans une boucle en cours, son agent passe « déconnecté » et revient tout seul après reconnexion. « Reconnecter » ouvre la connexion dans un terminal Atlas.

Lorsqu’un CLI (Claude, Codex ou Antigravity) affiche un épuisement de quota ou de crédits pendant l’exécution (même s’il reste bloqué en attente de réinitialisation), Atlas arrête immédiatement son processus, marque le compte en attente jusqu’à l’heure de remise à zéro annoncée et bascule sur l’agent suivant. Les quotas déjà connus à 100 % dans le monitoring évitent aussi de lancer inutilement le CLI correspondant, pour le modèle de l’agent (voir « Lecture des quotas » dans `docs/comptes-cli.md`). Si un agent s’arrête en erreur sans message de limite reconnu, Atlas relit le quota de son compte : s’il est épuisé, l’agent attend sa remise à zéro au lieu de passer en erreur, et le message rejoint la veille des CLI pour qu’une règle soit ajoutée.

## Pause et reprise

- **Pause d’une action** : le bouton Pause d’une carte en correction ou en relecture arrête l’agent tout de suite. La branche et le travail partiel sont conservés ; le relais passe à la carte suivante. « Reprendre » la remet dans la file, et l’agent est prévenu que du travail partiel existe.
- **Mise de côté d’une piste** : une piste en pause n’est jamais acceptée automatiquement.
- **Échecs répétés** : après trois erreurs de suite sur une même proposition, elle se met en pause d’elle-même.
- **Boucle** : « Pause » termine l’action en cours puis arrête le relais ; « Arrêter » coupe tout de suite, la proposition en cours reste en correction. Tes décisions restent possibles boucle arrêtée.

La boucle se termine d’elle-même quand une recherche par mission ne trouve plus rien et qu’aucune proposition n’est ouverte. Valider une piste, demander une retouche ou reprendre une proposition la relance alors toute seule. Une boucle que tu as mise en pause ou arrêtée ne redémarre jamais seule.

## Notifications

Quand une proposition arrive à décider, Atlas envoie une notification push aux appareils abonnés, et sur le sujet ntfy `TMUXATLAS_NTFY_URL` s’il est configuré. Elle ouvre la page Boucles. `TMUXATLAS_LOOPS_NOTIFY=off` la coupe.

## API

- `POST /api/loops/create` avec `mode: "proposals"`, `proposal: { missions, free_text, auto_accept_leads, max_waiting, cross_review, quick_verify_command }` et `rotation_mode` (`each` ou `quota`).
- `POST /api/loops/proposal` : `{ loop_id, proposal_id, action, note?, importance? }`, action parmi `approve`, `ignore`, `accept`, `reject`, `retouch`, `pause`, `resume`, `importance`.
- `POST /api/loops/proposal-settings` : `{ id, auto_accept_leads?, max_waiting?, cross_review? }`.
- `GET /api/loops/proposal-diff?id=…&proposal=…` : diff complet (256 Ko au plus) contre la branche des acceptées, ou le commit de fusion une fois acceptée.

Les agents répondent par des lignes `ATLAS_LEADS [...]`, `ATLAS_FIX {...}` et `ATLAS_REVIEW {...}`. Une réponse sans ces lignes est un échec de la passe, jamais un succès.

## Limites

- La fusion utilise `git merge-tree --write-tree` (git 2.38 ou plus).
- Chaque proposition ouverte occupe un dossier complet du projet jusqu’à ta décision ; supprimer la boucle les efface, avec les branches non acceptées. La branche des acceptées est conservée.
