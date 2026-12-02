# Comptes des CLI (lanceur `ai`)

TmuxAtlas contient le lanceur de comptes des CLI Claude Code, Codex et Antigravity. Il remplace le script Python ai-accounts, dont il reprend le comportement et les fichiers : les deux peuvent tourner sur la même machine.

```bash
tmuxatlas ai                      # menu
tmuxatlas ai list --check         # comptes et état de connexion
tmuxatlas ai list --check --json  # même chose pour un script
tmuxatlas ai add claude "Alice Claude" --person Alice
tmuxatlas ai login "Alice Claude" --foreground
tmuxatlas ai use Alice            # personne de la session tmux
tmuxatlas ai use Alice --cli claude
tmuxatlas ai git-identity Alice --name "Alice Martin" --email alice@example.com
tmuxatlas ai models "Alice Claude"  # modèles du compte (--json pour un script)
tmuxatlas ai shims                # relais claude, codex et agy
```

Un lien nommé `ai` vers le binaire donne la même chose (`ai list --check`).

## Relais

`tmuxatlas ai shims` crée `<données>/shims/{claude,codex,agy}`, des liens vers le binaire TmuxAtlas. Ce dossier en tête du `PATH`, taper `claude` lance le compte de la personne choisie pour cette session tmux et pour ce CLI : choisir Aris2 pour Claude ne change jamais le compte de Codex. Hors terminal (boucles, dictée, scripts), `AI_PERSON` désigne la personne ; sans elle et sans personne dans la session, le lancement est refusé. Aucun compte par défaut n'est jamais utilisé.

Le menu ne propose que les personnes dont le compte est **connecté** pour ce CLI ; « Nouvelle connexion… » connecte ou reconnecte un compte. Une première connexion interrompue ne laisse aucun profil vide.

`tmuxatlas ai shims` remplace les liens qui pointaient vers l'ancien script Python. Il affiche aussi les lignes à mettre dans `~/.tmux.conf` (sessions groupées et personne dans la barre).

## Données

Même dossier qu'avant : `~/.local/share/ai-accounts`, ou `AI_ACCOUNTS_DIR`, ou `--data-dir`.

- `<id>/profile.json` : outil, nom, personne, adresse (Antigravity). Les champs inconnus sont conservés.
- `<id>/config/` : dossier du CLI (`CLAUDE_CONFIG_DIR`, `CODEX_HOME`, dossier monté pour Antigravity).
- `git-identities.json` : auteur des commits et compte GitHub de chaque personne.
- `launcher.json` : réglages propres à la machine. `root_bypass_people` liste les personnes dont Claude, lancé en root, reçoit `--permission-mode bypassPermissions` et `IS_SANDBOX=1`. Ce réglage n'est pas dans le code.

Les écritures sont atomiques, privées (0600/0700) et protégées par un verrou partagé avec l'ancien script.

## Isolation

- **Claude** : `CLAUDE_CONFIG_DIR` propre au profil ; connexion `auth login --claudeai` ; état `auth status --json`.
- **Codex** : `CODEX_HOME` propre au profil, identifiants dans un fichier ; connexion `login --device-auth` ; état `login status`.
- **Antigravity** : le dossier du profil est monté sur le dossier de données d'AGY dans un espace de montage privé (`unshare`, `mount`) ; le fichier global n'est jamais remplacé. Le trousseau système est désactivé. Le lancement vérifie que l'identité Google correspond à l'adresse enregistrée. Une reconnexion annulée garde le compte précédent ; une reconnexion est refusée tant que le profil est ouvert.

Les variables qui imposent une autre identité (clés d'API, jetons) sont retirées de l'environnement du CLI. Chaque lancement reçoit l'auteur Git de la personne (`GIT_AUTHOR_*`, `GIT_COMMITTER_*`, `user.name`, `user.email`) sans toucher à la configuration Git ; sans identité, les commits sont bloqués. Avec un compte GitHub associé, `GH_TOKEN` et `GIT_SSH_COMMAND` suivent la personne.

## Dans TmuxAtlas

- Les boucles lisent l'état réel de chaque compte (le même que `ai list --check`, gardé une minute). Un compte déconnecté n'est jamais proposé comme agent ; dans une boucle, son agent passe « déconnecté » au lieu d'échouer, et revient tout seul une fois reconnecté. Si plus aucun compte du relais n'est connecté, la boucle attend.
- « Reconnecter » (fenêtre de création et tableau d'une boucle, administrateurs) ouvre la connexion du compte dans un terminal Atlas : `tmuxatlas ai login <profil> --foreground`.

## Lecture des quotas

Le monitoring lit le quota de chaque compte par la source la plus stable de son CLI. Une lecture qui échoue garde les dernières valeurs connues, et le compte affiche pourquoi (« Lecture du quota en échec : … »).

| CLI | Source | Si le CLI change |
|---|---|---|
| Claude | `GET /api/oauth/usage`, l’adresse que Claude Code lit pour `/usage`, avec le jeton du compte | Réponse JSON : aucun écran à lire. Une forme inconnue est envoyée à la veille des CLI (clés seulement, sans valeurs). |
| Codex | `codex app-server` (JSON-RPC `account/rateLimits/read`) | Toutes les limites sont lues, y compris celles d’un seul modèle (`rateLimitsByLimitId`) ; les champs inconnus sont ignorés. |
| Antigravity | l’écran `/usage` du vrai CLI, lancé par le lanceur Go dans l’espace isolé du compte | Lecteur générique : un titre en majuscules ouvre un groupe, une ligne qui nomme une limite (semaine, 5 heures, jour…) ouvre une fenêtre, le pourcentage suivant est sa valeur (« restant » ou « utilisé »), les jours comptent dans « Refreshes in 6d 0h 19m ». Un écran non compris est envoyé à la veille des CLI. |

Règles de sûreté :

- Atlas ne renouvelle jamais un jeton et n’écrit jamais dans les identifiants. Un jeton Claude qui expire dans moins de 2 minutes n’est pas utilisé : la prochaine session Claude le renouvelle, puis Atlas relit.
- Un jeton refusé (HTTP 401/403) n’est plus envoyé pendant 30 minutes, sauf si les identifiants changent (nouvelle connexion) ; une autre erreur attend 5 minutes.
- Un compte Claude dont la session est terminée (identifiants vidés par une déconnexion) est affiché « Non connecté ».
- La sonde AGY quitte le CLI par `/quit`, puis SIGTERM ; elle ne le tue qu’en dernier recours.

Chaque fenêtre porte une portée : vide pour tous les modèles du compte, un nom de modèle ou de groupe sinon (« Opus (7 j) », un groupe AGY, une limite Codex propre à un modèle). Une boucle ne saute un agent que si une fenêtre qui couvre **son** modèle est à 100 % ; sans modèle choisi, AGY utilise son modèle par défaut.

Après une mise à jour d’un CLI, Atlas relit aussitôt tous les quotas : un lecteur que la mise à jour aurait cassé se voit tout de suite.
