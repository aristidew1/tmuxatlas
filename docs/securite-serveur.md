# Sécurité du serveur

Le panneau **Sécurité du serveur** (onglet Conteneurs, section *Sauvegardes
et alertes*, réservé aux admins)
montre si le serveur reste correctement protégé : version d'Ubuntu encore
supportée, SSH, pare-feu, ports ouverts, Docker, comptes, copies de secrets.
Quand une vérification passe en échec, Atlas l'envoie sur le téléphone, avec
les mêmes canaux que les autres alertes ops ([ops.md](ops.md)).

## Comment ça marche

```
 root (timer système, toutes les heures)          compte du hub
 ───────────────────────────────────────          ─────────────
 security-audit.sh ──écrit──▶ ~docker-ops/.local/state/tf-ops/security.json ──lu──▶ pkg/ops ──▶ /api/ops, alertes
   (lecture seule du système)  (0640, propriétaire TF_OPS_OWNER)
```

- Le script tourne **en root** parce que beaucoup de réglages ne sont lisibles
  qu'en root (`sshd -T`, `/etc/shadow`, `ufw status`, les dossiers personnels).
  Il ne **modifie rien** : il lit des fichiers et lance des commandes de
  consultation (`sshd -T`, `ufw status`, `ss`, `docker ps`/`inspect`,
  `apt-get -s`, `journalctl`, `ssh-keygen -l`/`-y`).
- Il n'écrit **jamais une valeur secrète** : seulement des noms, des chemins,
  des compteurs et des empreintes de clés. Il n'ouvre pas les `.env` (seul leur
  nom compte) et ne lit que la première ligne d'une clé privée, pour savoir si
  c'en est une.
- Une vérification impossible (outil absent, commande en erreur) donne
  `unknown` avec la raison, jamais un faux `ok`.
- Le hub ne fait que lire `security.json`, avec les mêmes protections que
  `containers.json` : pas de lien symbolique, fichier ordinaire, 256 Kio au
  plus, schéma vérifié. Un rapport de plus de **3 h** est marqué périmé.

## Ce qui est vérifié

| id | Échec (`fail`) | À surveiller (`warn`) | Pourquoi |
|---|---|---|---|
| `os_support` | version d'Ubuntu en fin de vie | seulement ESM, ou fin dans moins de 60 j | sans support, plus aucun correctif de sécurité |
| `security_updates` | correctifs en attente **et** pas de mises à jour automatiques | correctifs en attente, mises à jour automatiques coupées, listes apt de plus de 7 j | une faille corrigée mais non installée reste exploitable |
| `reboot_required` | — | `/var/run/reboot-required` présent | le noyau et les bibliothèques corrigés ne servent qu'après redémarrage |
| `apparmor` | désactivé | — | confine les services exposés |
| `ssh_root_login` | `PermitRootLogin yes` | `prohibit-password` | une clé volée donne directement root |
| `ssh_password_auth` | mots de passe acceptés, ou `PermitEmptyPasswords yes` | `KbdInteractiveAuthentication yes` avec PAM | les robots devinent les mots de passe en continu |
| `ssh_forwarding` | — | X11, TCP, tunnels ou sockets ouverts à tous | une clé volée sert de tunnel vers les services en 127.0.0.1 |
| `ssh_allowusers` | — | ni `AllowUsers` ni `AllowGroups` | tout compte avec un shell et une clé peut entrer |
| `ssh_failures_24h` | — | connexion acceptée par mot de passe, ou échecs au-delà du seuil | signe d'attaque ou de configuration trop ouverte |
| `firewall` | ufw inactif, ou entrant autorisé par défaut | pas d'ufw et pas de politique drop trouvée | sans pare-feu, tout service qui écoute est joignable |
| `fail2ban` | — | absent ou jail `sshd` inactive | ralentit les essais en force brute |
| `exposed_ports` | — | port en écoute sur `0.0.0.0`/`[::]` hors liste autorisée | un service interne exposé par erreur |
| `docker_published` | — | port Docker publié sur toutes les interfaces hors 80/443 | **Docker contourne ufw** : le port est ouvert même si ufw le refuse |
| `docker_risky_containers` | conteneur `privileged` | montage de `/var/run/docker.sock` ou de `/` | une faille dans ce conteneur donne root sur l'hôte |
| `docker_group` | membre hors `TF_SECURITY_DOCKER_USERS` | — | le groupe docker équivaut à root |
| `sudo_users` | — | règle `NOPASSWD` | une clé SSH volée devient root sans mot de passe |
| `empty_passwords` | compte avec shell et mot de passe vide | — | connexion locale sans rien |
| `stale_accounts` | — | compte ouvrable (mot de passe ou clé) sans connexion depuis 90 j | compte oublié = porte d'entrée que personne ne surveille |
| `authorized_keys` | — | fichier modifiable par d'autres, autre propriétaire, clé sur un compte sans shell | inventaire des clés (empreintes seulement) : une clé inconnue est un signe d'intrusion |
| `home_permissions` | — | dossier personnel ouvert à tous, à un groupe partagé, ou par ACL | les autres comptes lisent les fichiers (et les `.env`) |
| `plaintext_secret_copies` | — | `.env.*` (sauf `.example`, `.sample`, `.template`), `*.env.bak*`, `*env-before*` sous `/home` et `/root` | des copies oubliées de secrets, souvent plus lisibles que l'original |
| `ssh_keys_without_passphrase` | — | clé privée dans `~/.ssh` sans phrase de passe, ou trop ouverte | une copie du disque suffit pour se connecter ailleurs |

Les textes (constat et conseil) sont produits par le script, en français.

## Alertes

| Clé | Notifie | Quand |
|---|---|---|
| `ops:security:check:<id>` | tout de suite | une vérification est en `fail` |
| `ops:security:stale` | tout de suite | pas de nouveau rapport depuis 3 h |
| `ops:security:missing` | non (page seulement) | aucun rapport encore |

Les règles anti-spam sont celles de [ops.md](ops.md#anti-spam) (une
notification à l'apparition, une au retour à la normale, 5 min minimum entre
deux, regroupement, plafond), avec une différence : le **rappel** d'une
vérification en échec arrive toutes les **24 h** au lieu de 6 h, parce que ces
problèmes durent souvent des jours (une version en fin de vie).

Une vérification qui passait en `fail` et devient `unknown` (une commande qui
ne répond plus) reste en alerte : elle n'est pas annoncée comme rétablie tant
qu'elle n'est pas repassée `ok` ou `warn`. Les avertissements (`warn`) restent
sur la page et ne notifient pas.

## Installation (par un humain, en root)

Rien ici n'est installé par TmuxAtlas. Lire `contrib/ops/security-audit.sh`
avant de le copier : il tourne en root.

Comme pour le collecteur Docker ([ops.md](ops.md)), copier depuis **le clone
de docker-ops**, au commit relu et vérifié, jamais depuis un dossier qu'un
autre compte peut modifier (`/home/agents`, un worktree partagé).

```bash
# 1. Vérifier le clone
cd ~docker-ops/src/tmuxatlas
test "$(git rev-parse HEAD)" = "$EXPECTED_SHA" || { echo "mauvais commit"; exit 1; }
test -z "$(git status --porcelain)" || { echo "clone modifié"; exit 1; }

# 2. Copier le script dans un chemin que seul root peut écrire
sudo install -d -o root -g root -m 0755 /usr/local/libexec/tf-ops
sudo install -o root -g root -m 0755 contrib/ops/security-audit.sh /usr/local/libexec/tf-ops/security-audit.sh

# 3. Les unités système (pas --user)
sudo install -o root -g root -m 0644 contrib/ops/systemd/tf-ops-security-audit.service /etc/systemd/system/
sudo install -o root -g root -m 0644 contrib/ops/systemd/tf-ops-security-audit.timer /etc/systemd/system/
sudo systemctl edit tf-ops-security-audit.service   # adapter les variables si besoin
sudo systemctl daemon-reload
sudo systemctl enable --now tf-ops-security-audit.timer

# 4. Premier rapport tout de suite, puis vérifier
sudo systemctl start tf-ops-security-audit.service
systemctl status tf-ops-security-audit.service
sudo ls -l /home/docker-ops/.local/state/tf-ops/security.json   # -rw-r----- docker-ops …
```

L'unité d'exemple porte les valeurs de **ce serveur** : le hub tourne sous
docker-ops et lit `TMUXATLAS_OPS_DIR=/home/docker-ops/.local/state/tf-ops`
(dossier 0700, propriétaire docker-ops), d'où `TF_OPS_OWNER=docker-ops`,
`TF_SECURITY_DOCKER_USERS=docker-ops` et
`TF_SECURITY_HOME_ACL_ALLOWED=agents:docker-ops` (l'ACL qui laisse
docker-ops lire `/home/agents` est voulue). Ailleurs, adapter `TF_OPS_DIR`
**et** `ReadWritePaths=` au dossier du hub.

Le dossier `TF_OPS_DIR` doit exister (le script ne le crée pas) et être celui
que lit le hub. Le dossier étant sous `/home`, le durcissement est réglé pour
les deux besoins à la fois : `ProtectHome=read-only` laisse `/home` et `/root`
**lisibles** (copies de secrets, clés, `authorized_keys`, droits des dossiers),
et `ReadWritePaths=` rouvre en écriture ce seul dossier. Root y écrit grâce à
`CAP_DAC_OVERRIDE` (le dossier est en 0700 à docker-ops), puis donne le
fichier à docker-ops (`CAP_CHOWN`, `CAP_FOWNER`). Ne pas passer à
`ProtectHome=yes` ni `tmpfs` : les vérifications verraient des dossiers vides.

Comme le compte propriétaire du dossier peut y créer des liens symboliques, le
script crée son fichier temporaire sous un nom imprévisible en exclusif et fait
chown/chmod sur le descripteur ouvert ; même trompé, il ne pourrait écrire
nulle part ailleurs à cause de `ProtectSystem=strict`.

Le hub n'a rien à configurer de plus : il lit `security.json` à côté de
`containers.json` dès qu'il est là.

Si le service échoue sur une option de durcissement (`status=218/CAPABILITIES`,
`226/NAMESPACE`) ou si une vérification devient `unknown` avec une erreur de
permission, retirer l'option en cause avec `systemctl edit` plutôt que de
lancer le script à la main.

### Variables

| Variable | Défaut | Rôle |
|---|---|---|
| `TF_OPS_DIR` | `/srv/tf-ops` (unité : `/home/docker-ops/.local/state/tf-ops`) | où écrire `security.json` |
| `TF_OPS_OWNER` | vide (reste à root ; unité : `docker-ops`) | `compte` ou `compte:groupe` propriétaire du rapport, le compte du hub |
| `TF_SECURITY_ALLOWED_PORTS` | `22/tcp 80/tcp 443/tcp 443/udp` | écoutes acceptées sur toutes les interfaces |
| `TF_SECURITY_DOCKER_ALLOWED_PORTS` | `80 443` | ports Docker acceptés sur toutes les interfaces |
| `TF_SECURITY_DOCKER_USERS` | vide (unité : `docker-ops`) | comptes acceptés dans le groupe docker |
| `TF_SECURITY_HOME_ACL_ALLOWED` | vide (unité : `agents:docker-ops`) | ACL voulues sur un dossier personnel, `propriétaire:compte` |
| `TF_SECURITY_STALE_DAYS` | `90` | jours sans connexion avant « compte inactif » |
| `TF_SECURITY_SSH_FAIL_WARN` | `1000` | échecs SSH sur 24 h au-delà desquels avertir |
| `TF_SECURITY_PATH`, `TF_SECURITY_ROOT` | — | réservés aux tests (`pkg/ops/security_audit_test.go`) |

## `security.json` (schéma 1)

```json
{
  "schema": 1,
  "generated_at": "2026-11-23T17:00:00Z",
  "host": "srv",
  "checks": [
    {"id": "os_support", "category": "system", "title": "Version du système encore supportée",
     "status": "fail", "detail": "Ubuntu 25.04 (plucky) n'est plus supporté depuis 312 jours…",
     "advice": "Mettre à niveau vers une version supportée…"}
  ]
}
```

`status` vaut `ok`, `warn`, `fail` ou `unknown`. Le hub ignore les
vérifications dont l'`id` n'est pas `[a-z0-9_]+` ou est répété, ramène un
statut inconnu à `unknown`, et borne chaque texte à 2000 caractères.

## Tests

`pkg/ops/security_audit_test.go` lance le script sur une fausse racine
(`TF_SECURITY_ROOT`) avec de fausses commandes (`TF_SECURITY_PATH`) : un
serveur sain (tout `ok`), un serveur dégradé (statut attendu pour chaque
vérification, aucune valeur secrète plantée ne ressort), et un serveur où rien
n'est lisible (tout `unknown`, sauf `reboot_required` et `fail2ban` absent).

## Limites

- **Ce n'est pas un IDS.** Le script compare des réglages à de bonnes
  pratiques une fois par heure. Il ne détecte pas une intrusion en cours, un
  binaire modifié, un processus caché ni une fuite de données.
- **Un root compromis peut mentir.** Le rapport est écrit par root sur la
  machine surveillée : quelqu'un qui a pris root peut modifier le script,
  arrêter le timer (le rapport devient périmé, ce qui alerte) ou écrire un faux
  `security.json`. Le compte du dossier (`TF_OPS_DIR`), qui a déjà Docker donc
  root, peut aussi le remplacer.
- Le hub tourne sur le même serveur : si la machine tombe, rien n'est notifié
  (voir [ops.md](ops.md#limits)).
- `sshd -T` donne la configuration effective **hors blocs `Match`** : un
  `Match User` qui rouvre les mots de passe n'est pas vu.
- Seules les écoutes sur `0.0.0.0`/`[::]` sont relevées ; un service lié à
  l'adresse publique précise n'est pas signalé par `exposed_ports`.
- Les clés autorisées sont cherchées dans `~/.ssh/authorized_keys` et
  `authorized_keys2`, pas dans un `AuthorizedKeysFile` personnalisé.
- La date de dernière connexion vient de `lslogins` (lastlog et wtmp) :
  « jamais connecté » peut vouloir dire que l'historique a été tourné.
- La recherche de copies de `.env` s'arrête à 8 niveaux et saute
  `node_modules`, `.git`, `.cache` et les caches de paquets.
- Un fichier `.env.local` ou `.env.test` actif est signalé comme une copie : le
  ranger ou l'accepter en connaissance de cause.
