# Boucles autonomes

Une boucle autonome confie un objectif à quelques comptes d’IA (Claude, Codex, Antigravity) sur un projet git. Tu donnes l’objectif, tu reviens plus tard, tu fusionnes ce qui est prêt. Rien n’est fusionné, poussé ou déployé sans toi.

C’est la page Boucles. Les boucles d’avant (missions et propositions) restent sous « Anciennes boucles ».

## Le principe

Atlas fait tout ce qui ne coûte pas de token. Les IA ne font que ce qui demande du jugement, chacune avec le plus petit contexte qui suffit.

| Étape | Qui | Coût |
|---|---|---|
| Contrôle du projet (`check_command`) sur la branche de base. Un échec devient une piste, avec sa sortie pour preuve. Sans contrôle, Atlas en cherche un et l’essaie avant de l’adopter (voir « Réglages »). | Atlas | 0 token |
| Recherche de pistes, en lecture seule. Les familles d’IA passent à tour de rôle et confirment les pistes des autres. | Un agent | effort bas, ou celui de l’agent |
| Dédoublonnage : une piste déjà connue est confirmée au lieu d’être ajoutée. | Atlas | 0 token |
| Feu vert : automatique pour une piste de priorité 1 vue par deux familles (ou par le contrôle d’Atlas), sinon par toi. | Atlas ou toi | 0 token |
| Correctif, sur la branche de la tâche. | Un agent | effort moyen, élevé après un échec, ou celui de l’agent |
| Commit, puis contrôle. Si le contrôle échoue, Atlas le relance sur la base : s’il y échoue aussi, la tâche n’y est pour rien et le codeur n’est pas relancé. | Atlas | 0 token |
| Relecture du diff par une autre famille d’IA. Deux familles pour une importance 5. | Un agent | effort moyen, ou celui de l’agent |
| Fusion, une tâche ou toutes. | Toi | 0 token |

Ces efforts sont ceux d’un agent sans réglage. Un effort choisi pour un agent, à la création ou plus tard, vaut pour tous ses rôles : recherches, correctifs (sans passer à « élevé » après un échec), relectures et plan. Antigravity ne reçoit pas d’effort : il suit la variante du modèle choisi.

## Économie de tokens

- **Sessions chaudes.** Chaque agent garde une session par rôle (recherche, correctif, relecture) et la reprend (`claude --resume`, `codex exec resume`, `agy --conversation`). Une session reprise ne reçoit que la nouvelle consigne : l’objectif, la carte et les règles ne sont envoyés qu’à l’ouverture.
  - Mesure sur Claude Code : un lancement à froid écrit environ 14 500 tokens en cache avant tout travail ; une reprise en écrit 71 et relit le reste depuis le cache.
  - Une session n’est plus reprise après 50 minutes d’inactivité (le cache est froid), au-delà de 160 000 tokens de contexte ou après 25 appels.
  - La taille d’une session est celle de son dernier message, pas le total de l’action : une action de vingt appels sur 50 000 tokens en compte un million sans que la session grossisse. Claude et Antigravity donnent cette taille à chaque appel. Codex ne donne pas cette taille : Atlas ajoute à la session ce que l’action a envoyé hors cache et écrit. C’est une estimation, qui ne compte pas les consignes du CLI déjà en cache chez le fournisseur.
  - Chaque action est comptée pour ce qu’elle a consommé elle-même, quel que soit le CLI. Codex et Antigravity donnent un total cumulé sur toute la session : sans correction, une action reprise recompterait toutes celles d’avant. Pour Codex, Atlas retient le cumul de la session et compte la différence. Pour Antigravity, il additionne les appels de l’action, que le CLI donne un par un (son total d’entrée ne contient pas la part lue en cache).
  - Une session Claude n’est pas abandonnée quand elle grossit : au-delà de 110 000 tokens, Atlas la compacte (`/compact`, en gardant l’objectif, les décisions et les fichiers touchés) puis la reprend, jusqu’à 80 appels.
- **Relais entre comptes Claude.** Quand le compte d’un agent Claude est épuisé, l’agent passe sur un autre compte Claude libre, dans le même dossier. Il ne prend jamais le compte d’une autre personne : seulement les comptes CLI attribués à celle qui a lancé la boucle et, si elle est administratrice, ceux qui ne sont attribués à personne (les attributions sont réglées par un administrateur). Si elles ne peuvent pas être lues, il n’y a pas de relais. Atlas copie les fichiers de ses sessions dans la configuration du nouveau compte, et la conversation continue. La carte de l’agent affiche « relais de … ».
- **Notes de l’équipe.** Un codeur laisse en une ou deux phrases ce que les tâches suivantes doivent savoir (`notes.md`, 8 Ko au plus). Les relecteurs gardent les pièges repérés (`memoire-relecteur.md`, 4 Ko). Les deux sont donnés à l’ouverture d’une session et figés pour elle, pour que le cache continue de servir.
- **Un dossier fixe par agent.** Claude range ses sessions par dossier : chaque agent travaille toujours dans le même dossier (`<données>/autoloop/loops/<boucle>/ws/<agent>`, une copie git détachée du projet), et Atlas y change de branche selon la tâche. Les fichiers ignorés (dépendances, caches de build) y restent d’une tâche à l’autre.
- **Carte du projet.** Atlas écrit `carte.md` : dossiers, commandes déclarées (scripts npm, cibles make, Go…), documentation et derniers commits. Les agents la lisent au lieu d’explorer.
- **Réponses au format imposé.** Chaque action rend un JSON validé par le CLI (`--json-schema`, `--output-schema`) : pas de passe perdue sur un format raté.
- **Garde-fous.** Une seule recherche à la fois par boucle ; la recherche s’arrête quand N pistes attendent ta décision ; la boucle se termine quand chaque famille a cherché deux fois sans rien trouver ; budget de tokens par jour.
- **Quotas.** Claude donne l’utilisation de ses fenêtres de 5 heures et de 7 jours pendant chaque action. Le travail va au compte qui a le plus de marge ; un compte au-delà de 97 % ou épuisé est mis de côté jusqu’à sa remise à zéro.
- **Journal.** Chaque action est enregistrée dans `ledger.jsonl` : rôle, agent, modèle, session reprise ou non, tokens (frais, écrits en cache, lus du cache, sortie), durée. Les tokens « pondérés » comptent une lecture de cache pour un dixième.

## Confiance

- **Verdict.** Chaque version d’une tâche porte ce qu’Atlas a observé, pas ce que dit l’agent : **vérifiée** (contrôle vert, règles respectées), **réfutée** (Atlas l’a refusée) ou **non vérifiée** (aucun contrôle : lis le diff).
- **Tests protégés** (par défaut). Un codeur ne peut pas affaiblir un test pour passer : Atlas remet les tests existants qu’il a modifiés ou supprimés comme sur la base, sans relancer d’agent, et refuse une version qui change les scripts de test (`package.json`, ou le `Makefile` si le contrôle passe par make).
  - **Ajouter des tests reste permis** : dans un nouveau fichier, ou en ajoutant des lignes à un fichier de tests existant sans modifier ni supprimer aucune de ses lignes. Un ajout qui contient de quoi désactiver un test (`skip` sous toutes ses formes, `only`, `xit`, un échec attendu, `exit(…)`, une contrainte de build Go) n’est pas accepté. Un fichier de tests est reconnu à son nom, ou parce que c’est du code dans `__tests__/`, `test/` ou `tests/`. La configuration des tests, les instantanés et les jeux de données restent protégés en entier.
  - Quand Atlas remet un fichier de tests, ce que le codeur y avait ajouté disparaît avec. Le relecteur en est prévenu dans sa consigne, et le codeur à sa passe suivante, avec la marche à suivre (un nouveau fichier).
  - Limite : un ajout peut changer la façon dont les tests existants tournent sans aucun de ces marqueurs (un `return` placé tôt, une fonction redéfinie). Atlas ne le voit pas ; le relecteur d’une autre famille lit le diff, et le contrôle doit toujours passer.
- **Ce qui sort du dépôt.** Une piste peut désigner autre chose que le projet : un dépôt voisin, la configuration d’un hébergeur, une décision à prendre. Un codeur n’a pas de bac à sable : envoyé dessus, il irait modifier l’autre dossier, hors branche et hors relecture. Atlas trie donc lui-même les fichiers de chaque piste.
  - Compte comme hors du dépôt : ce que l’éclaireur écrit « hors dépôt : … » (sa consigne le lui demande), un chemin absolu ou avec `..` qui sort du projet, une phrase à la place d’un chemin, et un chemin qui existe sur la machine à côté ou au-dessus du projet. Un dossier qui n’existe pas encore n’en fait pas partie : la tâche peut le créer.
  - **Rien dans le dépôt** : la carte le dit, il n’y a pas de feu vert, et l’API le refuse. Une tâche déjà acceptée dans ce cas (étape d’un plan, ancienne boucle, « Recoder ») échoue avec sa raison, sans appeler d’agent.
  - **Une part dans le dépôt** : la carte le dit, la piste ne part jamais seule, et le codeur reçoit la liste de ce qui n’est pas pour lui.
  - Tout codeur reçoit la consigne de n’écrire que dans son dossier et de ne pas trancher à la place de l’utilisateur (texte juridique, prix, choix de produit) : il code la part qui n’en dépend pas, ou répond « bloqué » en disant ce qui te revient.
  - Limite : c’est un tri et une consigne, pas un confinement. Un agent qui ignore sa consigne peut toujours écrire ailleurs ; seul un bac à sable ou un compte sans droits l’en empêcherait.
- **Règles du diff.** Chemins interdits (motifs comme `migrations/**`, `*.lock`) et nombre de fichiers changés au plus. Une version hors règles repart au codeur avec la raison.
- **Métriques.** Des commandes qui affichent un nombre (le dernier imprimé compte), avec un sens (plus petit ou plus grand = mieux) et une dégradation tolérée (5 % par défaut). Atlas les mesure sur la base, une fois par commit, puis sur la tâche.
- **Agents orphelins.** Atlas note chaque CLI qu’il lance (PID et date de démarrage). Au démarrage suivant du serveur, il arrête ceux qu’un serveur précédent a laissés tourner, en vérifiant que le PID désigne toujours le même processus.
- **Lecture seule.** Les actions de recherche, de relecture et de plan d’Antigravity tournent en `--mode plan`.

## Plusieurs regards

- Les familles d’IA (Anthropic, OpenAI, Google) cherchent à tour de rôle. Une piste vue par deux familles est marquée « vue par Claude et Codex » et peut partir seule si elle est importante.
- Un correctif est relu par une autre famille que celle qui l’a écrit. Si la boucle n’a qu’une famille, un autre compte relit, et c’est indiqué.
- Une relecture porte sur une version précise du code : si le codeur refait la tâche, les anciennes approbations ne comptent plus.
- Un relecteur qui demande une retouche renvoie la tâche au codeur avec sa note. Au second refus, la tâche arrive chez toi avec les deux avis.
- Antigravity peut faire tourner des modèles Claude ou GPT : sa famille suit le modèle choisi.

## Réglages

- **Projet** : un dépôt git avec au moins un commit. La branche de base est celle du projet à la création ; les tâches en partent et y sont fusionnées.
- **Comptes** : deux familles par défaut. Sous chaque compte choisi, son modèle et son effort ; laissés vides, c’est le modèle du compte et l’effort du rôle (voir « Le principe »). « Agents en même temps » borne le travail en parallèle ; chacun prend une tâche différente.
- **Contrôle** : la commande qu’Atlas lance lui-même. Elle tourne dans le dossier de l’agent, une copie du projet : installe les dépendances (`npm ci && npm test`). Sans contrôle, rien n’est vérifié : chaque tâche sort « non vérifiée » et la seule preuve est ce que l’agent dit avoir lancé. Atlas en cherche donc un quand tu n’en donnes pas :
  - **Dans les fichiers du projet**, sans rien lancer, dès que tu choisis le projet : `go.mod` ou un `package.json` avec un script de test, à la racine, sinon dans les sous-dossiers directs (trois au plus, par exemple `cd frontend && npm ci && npm test`). Le formulaire affiche la commande trouvée, ou prévient qu’il n’y en a pas.
  - **Par les agents**, si rien n’est trouvé : le plan d’une boucle « construire » et les éclaireurs donnent la commande qui lance les tests existants.
  - **Une commande trouvée ou proposée n’est qu’une candidate.** Atlas l’essaie sur la branche de base et ne l’adopte que si elle réussit. Si elle échoue, elle est écartée avec sa sortie, la boucle continue sans contrôle et tu es prévenu : une commande devinée ne devient jamais une piste. Trois candidates au plus par boucle. Aucune tâche n’est codée pendant l’essai, pour que les premières soient vérifiées aussi.
  - Tant qu’il reste un essai (trois au plus), les agents suivants reçoivent la fin de la sortie de la dernière commande en échec, pour proposer une commande qui évite cette cause au lieu de la même avec une autre fin.
  - Une candidate doit tenir sur une ligne, sans chemin absolu ni `..` (elle doit marcher sur une copie neuve du projet), et vérifier quelque chose (`true` ou `echo` seuls sont refusés).
  - Le journal et une notification donnent la commande adoptée et qui l’a proposée ; les réglages de la boucle le rappellent sous le champ. Si tu changes la commande, elle devient la tienne ; si tu la vides, Atlas n’en propose plus.
- **Feu vert automatique** : activé par défaut. Une piste de priorité 1 (importance 4 ou 5) confirmée par deux familles, ou un contrôle rouge, part seule en code.
- **Pistes qui peuvent t’attendre** : 1, 3 ou 6.
- **Budget par jour** : en tokens pondérés. Atteint, la boucle s’arrête jusqu’au lendemain et te prévient.
- **Tests protégés, chemins interdits, fichiers au plus, métriques** : voir « Confiance ». Ils se règlent dans le panneau de la boucle (icône de réglages sur sa ligne).

## Experts

Un expert est un réglage prêt à l’emploi : à la création, tu choisis un domaine puis un expert, et il remplit la boucle pour toi. Tu peux aussi écrire une phrase : Atlas propose les experts dont les mots-clés y figurent, sans appeler d’IA. Le formulaire ne demande plus le type de boucle : l’expert le fixe, et une boucle sans expert cherche et corrige.

Le catalogue compte 49 experts dans 12 domaines, en deux groupes :

- **Rendre le produit vendable** : expérience utilisateur, marketing, vente et paiement, mise en ligne, stores mobiles, confiance et légal, support et documentation. L’expert « Prêt à vendre ? » fait le bilan de ce qui manque, du plus bloquant au moins bloquant, en suivant le parcours d’un acheteur inconnu puis celui de l’exploitant : ce n’est pas une revue de code, et un bug n’y compte que s’il empêche d’acheter ou de démarrer, ou s’il expose à coup sûr les données d’un client. L’expert « Prêt pour les stores ? » fait le même bilan pour publier une app mobile, en suivant le relecteur de Google Play puis celui d’Apple ; « Google Play », « App Store » et « Achats intégrés » corrigent ce qui se règle dans le dépôt. Leurs consignes citent les exigences datées des stores (niveau d’API Android ciblé, SDK d’iOS) : à mettre à jour chaque année.
- **Code** : sécurité, fiabilité et bugs, tests, performance, code.

Ce qu’un expert règle :

- **L’objectif** : sa mission, si tu n’écris rien. Ce que tu écris reste l’objectif, et la mission est alors donnée en plus aux agents.
- **Ce que les agents cherchent d’abord** : ajouté à la consigne des éclaireurs.
- **Ce que le relecteur exige en plus** : ajouté à la consigne du relecteur, et annoncé au codeur.
- **Une règle** pour tous les agents (par exemple « n’invente ni chiffre ni témoignage », ou « ne rédige aucun texte juridique définitif »).
- **Les limites vérifiées par Atlas** : fichiers au plus par tâche, chemins interdits, tests protégés. Elles s’appliquent seulement si la demande n’en fixe pas.
- **Le feu vert** : les experts du groupe « Rendre le produit vendable » ne lancent jamais rien seuls, et ont leur propre échelle d’importance (5 = empêche de vendre).

Le texte de l’expert est figé dans la boucle à sa création : modifier le catalogue ne change pas une boucle en cours. Une boucle sans expert reçoit exactement les mêmes consignes qu’avant.

Chaque expert doit viser des choses vérifiables dans le dépôt, car les éclaireurs ne rapportent que des problèmes vérifiés dans le code : la page d’accueil, les balises, les écrans, la page de prix, les modèles d’emails, les pages légales. Un expert ne rédige pas tes conditions de vente et ne fixe pas tes prix : la fiche de l’expert dit ce qui reste à ta main.

Pour comparer, la carte d’un expert affiche ce que les relecteurs et Atlas ont observé de ses tâches : combien ont été approuvées dès la première relecture, et combien ont passé le contrôle d’Atlas, sur les tâches relues. Le taux de fusion ne sert pas à comparer : il dépend de ce que tu choisis de fusionner, et une tâche fusionnée malgré deux refus y compte comme une réussite. La ligne « Aucun expert choisi » donne le même chiffre pour les boucles à objectif libre. Les boucles supprimées ne comptent plus.

### Skills

Une skill est le savoir d'un expert, au format `SKILL.md` que lisent Claude Code, Codex et Antigravity : le contexte que l'agent ne peut pas deviner depuis le dépôt et les critères qui jugeront son travail, pas une marche à suivre. La [charte des skills](skills-charte.md) dit ce qu'on y met et ce qu'on n'y met pas, et ce que le banc a mesuré. L'expert garde ce qu'Atlas vérifie (limites, feu vert, échelle) et nomme sa skill dans `experts.json` (champ `skill`). Les skills sont dans `pkg/autoloop/skills/`. « Audit de sécurité », « Premier usage » et « Prêt à vendre ? » en ont une.

- À la création, la boucle fige la skill de son expert : son texte avec l'expert, ses fichiers dans le dossier de la boucle. Une mise à jour du catalogue ne change donc pas une boucle en cours.
- Avant chaque action, Atlas copie la skill dans le dossier de l'agent, sous `.claude/skills/` et `.agents/skills/`. Ces copies sont cachées de git par le fichier `info/exclude` du projet (motifs `atlas-*`) : aucun commit ne les emporte et `git clean` les garde. Si le projet suit déjà une skill du même nom, Atlas ne l'écrase pas et le note dans l'activité.
- Pour un agent qui réfléchit peu (effort bas ou moyen, ou effort du rôle : les éclaireurs cherchent en effort bas), le texte de la skill est dans l'en-tête de sa session, présenté comme du contexte et des critères. Seulement nommer la skill ne suffit pas pour lui : dans une vraie consigne d'éclaireur, Claude ne l'ouvre pas toujours.
- Un agent réglé en effort élevé ou au-delà, ou un modèle Fable, reçoit seulement le nom de la skill et l'ouvre s'il en a besoin : au banc, la skill ne l'aidait pas de façon mesurable et lui coûtait environ 20 % de tokens en plus.
- Le registre des tokens (`ledger.jsonl`) note pour chaque action comment l'agent avait la skill (`header` ou `folder`), pour comparer les deux sur de vraies boucles.
- Les fichiers de référence restent dans le dossier, et l'agent les ouvre quand il en a besoin. Pour ne pas retrouver la copie de la skill, les recherches passent par `git grep`, qui ne lit que les fichiers suivis.

Les agents Claude des boucles tournent sans les serveurs MCP du compte (`--strict-mcp-config`) : un agent de boucle ne travaille que sur le dépôt, sans demander de permission, sur du code qui peut contenir des instructions. Ces serveurs coûtaient aussi environ 4 000 tokens à chaque nouvelle session. Les skills et plugins du compte restent chargés : leur liste coûte environ 1 000 tokens, et les couper retirerait aussi les skills du projet.

Le banc d'essai `skills_realcli_test.go` compare, avec les vrais CLI, un expert seul et le même expert avec sa skill, sur un dépôt dont les problèmes sont connus. Les réponses sont ensuite notées à l'aveugle contre le corrigé. Le projet de test, son corrigé et les résultats sont gardés hors du dépôt public : le projet de test contient une fausse clé Stripe au format réel. `AUTOLOOP_BENCH_EFFORT` règle l'effort (bas par défaut, comme dans une boucle) et `AUTOLOOP_BENCH_SKILLS` lit les skills dans un dossier plutôt que dans le catalogue embarqué, pour essayer une nouvelle version avant qu'elle remplace l'ancienne :

```sh
AUTOLOOP_REAL_AGENTS="claude:Aris,codex:Aris" go test -tags realcli -run TestRealSkillDiscovery -v ./pkg/autoloop/
AUTOLOOP_REAL_AGENTS="claude:Aris,codex:Aris" AUTOLOOP_BENCH_FIXTURE=<dépôt> AUTOLOOP_BENCH_OUT=<dossier> \
  AUTOLOOP_BENCH_EXPERTS="sec-audit=atlas-audit-securite" AUTOLOOP_BENCH_VARIANTS=expert,inline \
  go test -tags realcli -run TestRealSkillBench -v -timeout 3h ./pkg/autoloop/
```

**Ajouter un expert** : ajoute une entrée à `pkg/autoloop/experts.json`. Le domaine porte ce que ses experts partagent (exigences du relecteur, règle, échelle, limites, feu vert) ; l’expert ne déclare que ce qui lui est propre. Les mots-clés s’écrivent en minuscules et sans accent, et chacun n’appartient qu’à un expert. `go test ./pkg/autoloop/ -run Expert` vérifie le catalogue, et `web/src/components/autoloop/experts.test.ts` vérifie que des phrases courantes mènent au bon expert.

## Construire avec un plan

À la création, prends l’expert « Bâtisseur » pour une fonctionnalité plutôt que des corrections : le raccourci « Tu veux une nouvelle fonctionnalité ? » le choisit, et le formulaire te le propose quand ta phrase demande d’ajouter ou de créer quelque chose. Sans expert, une boucle cherche des problèmes à corriger. Un agent (lecture seule, effort élevé sauf réglage de l’agent) découpe l’objectif en 12 étapes au plus. Le plan s’affiche au-dessus des colonnes. Clique sur **Accepter le plan**, ou écris ce qu’il faut changer et clique sur **Revoir le plan**. Les étapes indépendantes avancent en parallèle selon le nombre d’agents disponibles. Une étape démarre lorsque ses prérequis sont prêts et part de leurs correctifs, puis passe par le contrôle et la relecture. Les plans existants sans dépendances explicites suivent leur ordre initial.

## Panneau de la boucle

- **Activité** : le journal des décisions du moteur (feu vert automatique, compte mis de côté, relais, pause d’un agent, tests remis, version refusée, compaction), filtrable par type (`decisions.jsonl`).
- **Consommation** : tokens du jour, coût par tâche fusionnée, taux de cache, compactions ; par rôle et par modèle, les actions, échecs, tokens, et pour les codeurs les tâches vérifiées, fusionnées et refusées. De quoi comparer les modèles sur ce qu’ils livrent.
- **Notes** : les notes de l’équipe et la mémoire des relecteurs.
- **Réglages** : objectif, contrôle, feu vert automatique, tests protégés, règles du diff, budget, métriques.

La priorité (P1 à P3) est fixée par les agents et n’est pas modifiable : P1 pour une importance 4 ou 5, P2 pour 3, P3 pour 1 et 2.

## Fusion

- **Fusionner** une tâche prête, ou **Tout fusionner** les tâches prêtes d’un projet.
- Une tâche refusée deux fois en relecture arrive aussi dans « Faites », pour que tu décides. **Tout fusionner** la laisse de côté, avec les étapes construites dessus (prérequis déclaré ou branche empilée) : sa carte le dit, et le bouton ne compte que les autres. Fusionne-la, refuse-la ou demande une retouche ; les étapes qui en dépendent redeviennent alors fusionnables en lot.
- Atlas simule d’abord la fusion (`git merge-tree`). Si la branche de base n’est ouverte dans aucun dossier, il écrit le commit de fusion sans toucher à aucun dossier.
- Si elle est ouverte (ton dossier de travail), git fusionne dans ce dossier et refuse de lui-même d’écraser tes modifications en cours. Atlas n’annule une fusion que si git en a commencé une.
- En cas de conflit, la tâche repart chez un codeur, qui intègre la branche de base puis repasse par le contrôle et la relecture.

## Marche et arrêt

- L’interrupteur d’un projet arrête ou relance toutes ses boucles ; celui d’une boucle, cette boucle ; le bouton d’un agent, cet agent seul.
- Un arrêt garde le travail partiel sur la branche de la tâche ; la tâche retourne dans « Acceptées » et l’agent suivant reprend ce travail.
- Après un redémarrage du serveur, les boucles en marche reprennent seules.

## Notifications

Atlas prévient quand les agents attendent tes choix, quand un plan est prêt, quand une boucle est terminée, quand le budget du jour est atteint, et en cas de problème : aucun signe de vie des agents depuis 30 minutes, deux refus de relecture sur une tâche, un agent en échec trois fois de suite (une fois par heure au plus pour chaque alerte) (push et ntfy, comme les autres boucles ; `TMUXATLAS_LOOPS_NOTIFY=off` les coupe).

## API

Toutes les routes sont ouvertes à chaque compte, qui ne voit que ses boucles (l’administrateur les voit toutes). `TMUXATLAS_AUTOLOOP=off` désactive les boucles autonomes.

- `GET /api/autoloop` : les boucles, leurs agents (ce qu’ils font, quotas), leurs tâches et leurs dépenses. Une tâche prête porte `disputed` quand un relecteur a refusé sa version, ou `held_by` (le numéro de la tâche contestée sur laquelle elle est construite) : `merge-all` ne prend ni l’une ni l’autre. `check_proposal` (`command`, `by`, `detected`, `status` : `pending`, `adopted` ou `failed`, `output`, `head`) dit d’où vient un contrôle que tu n’as pas tapé.
- `GET /api/autoloop/experts` : `{ domains, experts, stats }`, le catalogue et, par expert, ce que tes boucles en ont fait (`loops`, `leads`, `merged`, `rejected`, `failed`, et sur les tâches relues `reviewed`, `first_pass`, `verified` ; `expert: ""` pour les boucles sans expert).
- `POST /api/autoloop/create` : `{ project, objective, expert?, agents: [{cli, person?, model?}], mode?: fix | build, check_command?, check_proposal?, base?, name?, parallel?, max_waiting?, auto_start?, daily_budget?, allow_test_edits?, forbidden?, max_files?, metrics?: [{name, command, lower?, max_regression?}], start }`. Avec `expert` (un identifiant du catalogue), `objective` peut rester vide, et `mode`, `auto_start`, `max_waiting`, `forbidden` et `max_files` prennent les valeurs de l’expert quand la demande ne les fixe pas. `check_proposal` est un contrôle trouvé mais jamais essayé : Atlas l’essaie sur la base et ne l’adopte que s’il réussit (ignoré avec `check_command`).
- `POST /api/autoloop/update` : `{ id, name?, objective?, check_command?, parallel?, max_waiting?, auto_start?, daily_budget?, allow_test_edits?, forbidden?, max_files?, metrics? }`.
- `POST /api/autoloop/preview` : `{ project, base?, command? }`. Sans `command`, lit les fichiers du projet et rend `suggestion`, le contrôle trouvé ; avec, lance la commande sur une copie du projet et rend `check`.
- `POST /api/autoloop/plan` : `{ id, action: accept | revise, note? }`.
- `GET /api/autoloop/journal?loop=…` : les 300 dernières décisions du moteur. `GET /api/autoloop/notes?loop=…` : `{ notes, memory }`.
- `POST /api/autoloop/start`, `/stop`, `/delete`, `/merge-all` : `{ id }`.
- `POST /api/autoloop/project` : `{ project, running }`.
- `POST /api/autoloop/agent` : `{ loop_id, agent_id, action: pause | resume | remove }` ou `{ loop_id, action: "add", cli, person?, model? }`.
- `POST /api/autoloop/task` : `{ loop_id, task_id, action: approve | reject | merge | rework | retry | restore, note? }`.
- `GET /api/autoloop/diff?loop=…&task=…` : le diff de la tâche (256 Ko au plus).

## Vérifier avec les vrais CLI

Le test de fumée lance une vraie boucle sur un petit dépôt jetable (un bug volontaire) et vérifie tout le circuit. Il dépense quelques milliers de tokens, donc il ne tourne que sur demande :

```sh
AUTOLOOP_REAL_AGENTS="claude:Aris:haiku,codex:Aris" go test -tags realcli -run TestRealCLIs -v ./pkg/autoloop/
```

Pour une vraie boucle sur la copie d’un vrai projet, sans toucher au hub ni à ses données, `TestRealServe` lance un moteur à part avec les options du hub et sert les mêmes routes que la page sur un socket Unix privé :

```sh
AUTOLOOP_REAL_DATA=<dossier> AUTOLOOP_REAL_PERSONS="Aris" go test -tags realcli -run TestRealServe -v -timeout 12h ./pkg/autoloop/
curl --unix-socket <dossier>/api.sock http://atlas/api/autoloop
```

Travaille sur un clone sans dépôt distant, pas sur le dossier du projet : les agents n’ont pas de bac à sable.

Les lecteurs de sortie des trois CLI sont testés sur des captures réelles (`pkg/autoloop/agent/testdata`). Après une mise à jour d’un CLI, refais une capture si son format change.
