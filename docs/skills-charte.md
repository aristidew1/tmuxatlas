# Charte des skills des boucles

Les agents des boucles sont des modèles forts (Opus, Fable, GPT-5, Gemini). Ils savent
coder, chercher et raisonner mieux que n'importe quelle marche à suivre qu'on pourrait leur
écrire. Ce qui leur manque, c'est ce qu'ils ne peuvent pas deviner depuis le dépôt, et la
façon dont on jugera leur travail. Une skill leur donne ces deux choses, et rien d'autre.

## Ce que le banc a montré (décembre 2026)

Banc des éclaireurs (voir « Skills » dans
[boucles-autonomes.md](boucles-autonomes.md)) : 3 experts, un dépôt de test aux problèmes
connus, 2 passes par cas, notation à l'aveugle. Somme des importances trouvées, sur 6 paires
par configuration :

| Configuration | Expert seul | Skill v1 (méthode) | Skill v2 (cette charte) | Tokens v2 / expert |
|---|---|---|---|---|
| Opus 5.5, effort bas | 61 | 72 | 77 | +15 % |
| Codex, effort bas | 53 | 72 | 77 | −2 % |
| Opus 5.5, effort élevé | 74 | — | 70 | +24 % |
| Fable 5.2, effort bas | 79 | — | 78 | +21 % |

- **Une skill aide quand le modèle réfléchit peu**, et l'effort bas est celui des éclaireurs
  dans une boucle. Au-dessus (Opus en effort élevé, Fable), elle n'apporte rien de
  mesurable et coûte environ 20 % de tokens en plus. Ces configurations atteignaient déjà
  presque le maximum seules : le dépôt de test est trop facile pour les départager.
- **La v2 fait au moins aussi bien que la v1** sur toutes les paires (3 gagnées, 9 égalités,
  aucune perdue), avec moins de tokens. La seule perte de la v1 venait d'une consigne de
  méthode (« arrête-toi à la première faille »), suivie à la lettre.
- **Les gains viennent des critères et du contexte.** Exemple : en sécurité, Opus passe de
  10 à 15 quand il mesure l'importance d'une faille à ce que gagne l'attaquant.
- **La bride ne se mesure pas encore bien** : avec trois pistes au plus, trouver les
  problèmes plantés laisse moins de place aux autres. Au premier banc, les éclaireurs
  trouvaient 5 vrais défauts hors du corrigé sans skill contre 1 avec ; ce chiffre venait
  surtout de passes Codex qui avaient manqué les problèmes principaux.

D'où la règle de la banque : une skill sert d'abord aux agents qui réfléchissent peu. Un
agent en effort élevé, ou un modèle plus fort, la trouve dans son dossier sans qu'on la lui
impose.

### La règle vérifiée

Un second banc a vérifié la règle telle qu'Atlas l'applique : la skill est imposée en
effort bas, et seulement nommée en effort élevé ou avec Fable. Il a tourné avec 3 passes
par cas et des dossiers aux noms neutres : rien ne disait à l'agent qu'il était testé, ni
quelle variante il jouait. Deux correcteurs ont noté chaque piste à l'aveugle,
indépendamment et dans un ordre différent. Ils ont pris la même décision sur les 216
pistes. Ce sont deux instances du même modèle : la notation est stable, ce qui ne dit pas
qu'un modèle d'une autre famille noterait pareil. Somme des importances trouvées, sur
9 paires par configuration :

| Configuration | La skill est… | Expert seul | Avec la skill | Paires gagnées / perdues | Tokens |
|---|---|---|---|---|---|
| Codex, effort bas | imposée | 89 | 112 | 5 / 0 | +13 % |
| Opus 5.5, effort bas | imposée | 104 | 115 | 3 / 2 | +31 % |
| Opus 5.5, effort élevé | nommée | 99 | 102 | 2 / 1 | +9 % |
| Fable 5.2, effort bas | nommée | 127 | 125 | 0 / 1 | +8 % |

- **Imposée en effort bas, la skill aide** : +26 % pour Codex, +11 % pour Opus. Pour Opus,
  le gain coûte cher en tokens.
- **Seulement nommée, elle ne gêne pas les modèles forts.** Au premier banc, son texte
  imposé à Opus en effort élevé lui faisait perdre des points (74 contre 70). Fable trouve
  déjà presque tout seul : le dépôt de test reste trop facile pour mesurer un gain chez lui.
- **La bride reste à surveiller pour Codex.** Sans la skill, ses passes trouvent 5 vrais
  défauts hors du corrigé, contre 1 avec. Mais sans la skill, elles trouvent aussi moins de
  problèmes plantés, et chaque passe n'a que trois pistes. Les deux effets se mêlent.

## Ce qu'une skill contient

**Du contexte que le modèle ne peut pas deviner.** Le droit français et européen, les usages
d'un marché, le fonctionnement d'Atlas (le relecteur ne voit que `problem`, les tests
protégés, ce qu'une piste doit prouver), ce qui a changé récemment (versions corrigées d'une
faille, nouvelles règles), les leçons tirées des relectures passées. Date ce qui périme
(« en 2026 ») et dis de vérifier la version du projet.

**Des critères : à quoi ressemble un travail bien fait.** Le standard de preuve, l'échelle
d'importance ancrée dans ses conséquences (qui perd quoi), ce qui est hors sujet, ce qui
revient à l'humain. Un ou deux exemples par critère, qui illustrent un niveau, pas une liste
à cocher.

**Des pièges, en rappel.** Ce qu'un bon professionnel rate facilement, et les faux positifs
fréquents. Dis toujours que la liste n'est pas complète : ce que l'agent voit d'autre compte
autant.

**Les quelques règles qui protègent**, avec leur raison : ne jamais écrire la valeur d'un
secret, ne rien attaquer de réel, ne pas fixer de prix ni rédiger de texte juridique
définitif. Quand Atlas peut vérifier une règle dans son code (dossier en lecture seule,
fichiers interdits, tests protégés), c'est lui qui la vérifie : la skill n'a pas à la
répéter.

## Ce qu'une skill ne contient pas

- **Une marche à suivre** : budget d'appels, ordre imposé, « commence par… », « arrête-toi
  quand… ». L'agent choisit comment chercher. Une commande utile (un motif `git grep` pour
  une pile) peut figurer comme outil, pas comme étape.
- **Un style de code.** Il vient du projet : son code, son CLAUDE.md, ses conventions.
- **Des conseils que le modèle connaît déjà** : écrire du code lisible, tester, lire avant de
  modifier, ne pas inventer.
- **Des DOIT et JAMAIS en capitales**, sauf pour les règles qui protègent. Explique pourquoi
  à la place : un modèle fort suit mieux une raison qu'un ordre.
- **Une liste fermée** présentée comme complète.
- **Ce que la consigne d'Atlas dit déjà** : format de réponse, nombre de pistes, rôle de
  chacun.

## La forme

- `SKILL.md` court : 60 à 120 lignes. Le détail (une section par pile, les textes de loi)
  va dans `references/`, chaque fichier cité dans `SKILL.md` avec le moment où l'ouvrir.
- Écrit à un pair, en français, au tutoiement, comme le reste d'Atlas.
- Une description qui contient « : » (avec l'espace française) se met entre guillemets :
  les CLI lisent l'en-tête en YAML strict et ignoreraient la skill. `readSkill` le vérifie.
- Une partie commune, puis, si besoin, quelques lignes par rôle (éclaireur, codeur,
  relecteur) : seulement ce qui change d'un rôle à l'autre.
- Les skills de code restent minces : le modèle sait coder, il lui manque surtout le
  contexte. Les skills hors code (vendre, droit, marketing, mise en ligne) peuvent être plus
  riches : c'est là que le modèle manque le plus de savoir.

## Entrer dans la banque

Une skill n'entre dans la banque que si, sur le banc :

- elle fait mieux que l'expert seul, pour chaque famille de modèles et chaque effort où
  elle sera imposée ;
- elle ne réduit pas les vrais défauts trouvés hors de sa liste (la mesure de bride) ;
- son coût en tokens reste raisonnable au regard de ce qu'elle apporte.

Une skill qui n'aide que les agents en effort bas, ou les petits modèles, n'est imposée qu'à
eux. Pour juger une skill sur les modèles les plus forts, il faut un dépôt de test plus
difficile que celui du premier banc.

## Les experts

Le texte d'un expert (`pkg/autoloop/experts.json`) suit la même règle : sa mission, ce
qu'on regarde, ce qu'exige le relecteur, les règles qui protègent. Pas d'ordre imposé :
Atlas présente la liste des éclaireurs comme des rappels, et dit qu'elle n'est pas
complète.
