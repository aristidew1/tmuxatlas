# Veille des CLI

Atlas lit l’écran de Claude Code, Codex et Antigravity pour connaître l’état des agents, pour la dictée et pour le quota d’Antigravity. Quand un CLI se met à jour, son écran peut changer et Atlas ne plus le comprendre. La veille le signale tout de suite, au lieu de laisser une fonction cesser de marcher en silence.

## Ce qu’elle fait

- **Versions** : au démarrage puis toutes les 30 minutes, Atlas lit `claude --version`, `codex --version` et `agy --version` (le vrai binaire, jamais les relais de comptes). Une nouvelle version est enregistrée, notifiée sur le téléphone (push et ntfy, comme les boucles), et la liste des modèles de ce CLI est relue.
- **Écrans non reconnus** :
  - un écran d’agent (Claude, Codex ou AGY) qu’aucun lecteur ne comprend et qui reste identique 30 secondes est gardé une fois ; une sortie qui défile n’est jamais gardée ;
  - l’écran d’un Claude de dictée qui n’a pas démarré est gardé aussi.
  - un écran `/usage` d’Antigravity que le lecteur de quotas ne comprend pas, ou une réponse de quota Claude d’une forme inconnue (clés seulement) ;
  - le message d’un agent de boucle arrêté sur un compte épuisé que les règles ne reconnaissent pas : Atlas relit alors le quota du compte, et s’il est bien à 100 %, l’agent attend sa remise à zéro au lieu de passer en erreur.

Les écrans sont rangés par CLI et par version, sans couleurs, en 40 lignes au plus. Les doublons (à l’heure ou au compteur près) ne font qu’augmenter un compteur. Au plus 25 écrans par version et 200 en tout. Ils restent sur la machine, dans `<données>/tui-watch` (fichiers privés) ; rien n’est envoyé ailleurs. Ils peuvent contenir du texte des sessions : la page est réservée aux administrateurs.

## Où la voir

Page **Agents**, section **Veille des CLI** : la version de chaque CLI et la précédente, le nombre d’écrans non reconnus depuis la dernière version, et la liste des écrans. Un clic affiche l’écran ; **Copier comme cas de test** donne un cas prêt à coller, avec l’attendu à compléter : `pkg/toolevents/screen_test.go` (agents), `pkg/dictation/screen_test.go` (dictée), `pkg/monitor/quota_sources_test.go` (quotas) ou `pkg/loops/ratelimit_test.go` (messages de limite). **Supprimer** retire un écran une fois traité.

## API

- `GET /api/tui-watch` : versions et écrans (administrateurs).
- `GET /api/tui-watch/sample?id=…` : un écran et son cas de test.
- `POST /api/tui-watch/delete` : `{ "id": … }` ou `{ "all": true }`.
