#!/usr/bin/env bash
# security-audit.sh — audits the security settings of this server and writes
# the result to $TF_OPS_DIR/security.json (schema 1) for the TmuxAtlas
# "Sécurité du serveur" panel.
#
# Runs as root from a system timer, once an hour. It is READ-ONLY: it changes
# nothing on the system, it only reads files and runs listing commands
# (sshd -T, ufw status, ss, docker ps/inspect, apt-get -s...).
#
# It never writes a secret value: only names, paths, counters and key
# fingerprints. It never prints the content of a .env file, a private key or
# sudoers rule other than the name of the principal.
#
# A check that cannot be done is reported "unknown" with the reason, never a
# false "ok".
#
# Install a reviewed copy in a path only root can write
# (/usr/local/libexec/tf-ops/security-audit.sh). See docs/securite-serveur.md.
set -uo pipefail
umask 027
export LC_ALL=C
PATH=${TF_SECURITY_PATH:-/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin}
export PATH

OUT_DIR=${TF_OPS_DIR:-/srv/tf-ops}
OWNER=${TF_OPS_OWNER:-}
# Prefix for every file read (tests only; empty in production).
ROOT=${TF_SECURITY_ROOT:-}
ALLOWED_PORTS=${TF_SECURITY_ALLOWED_PORTS:-22/tcp 80/tcp 443/tcp 443/udp}
DOCKER_ALLOWED_PORTS=${TF_SECURITY_DOCKER_ALLOWED_PORTS:-80 443}
DOCKER_USERS=${TF_SECURITY_DOCKER_USERS:-}
# "owner:grantee" pairs: ACL on owner's home granted to grantee is expected.
HOME_ACL_ALLOWED=${TF_SECURITY_HOME_ACL_ALLOWED:-}
STALE_DAYS=${TF_SECURITY_STALE_DAYS:-90}
SSH_FAIL_WARN=${TF_SECURITY_SSH_FAIL_WARN:-1000}
CMD_TIMEOUT=60
MAX_LIST=15

[[ $STALE_DAYS =~ ^[0-9]+$ ]] || STALE_DAYS=90
[[ $SSH_FAIL_WARN =~ ^[0-9]+$ ]] || SSH_FAIL_WARN=1000
if [ -n "$OWNER" ] && ! [[ $OWNER =~ ^[a-z_][a-z0-9_-]*(:[a-z_][a-z0-9_-]*)?$ ]]; then
  echo "TF_OPS_OWNER invalide : compte ou compte:groupe attendu" >&2
  exit 2
fi

# --- helpers -----------------------------------------------------------------

declare -A TITLE CAT
def() { CAT[$1]=$2; TITLE[$1]=$3; }
def os_support system "Version du système encore supportée"
def security_updates system "Mises à jour de sécurité"
def reboot_required system "Redémarrage en attente"
def apparmor system "AppArmor"
def ssh_root_login ssh "Connexion SSH de root"
def ssh_password_auth ssh "Connexion SSH par mot de passe"
def ssh_forwarding ssh "Redirections SSH (X11, TCP, tunnels)"
def ssh_allowusers ssh "Comptes autorisés en SSH"
def ssh_failures_24h ssh "Tentatives SSH sur 24 h"
def firewall network "Pare-feu"
def fail2ban network "fail2ban (jail sshd)"
def exposed_ports network "Ports ouverts sur toutes les interfaces"
def docker_published docker "Ports Docker publiés"
def docker_risky_containers docker "Conteneurs à privilèges"
def docker_group docker "Groupe docker"
def sudo_users accounts "Comptes sudo"
def empty_passwords accounts "Comptes sans mot de passe"
def stale_accounts accounts "Comptes inactifs"
def authorized_keys accounts "Clés SSH autorisées"
def home_permissions accounts "Droits des dossiers personnels"
def plaintext_secret_copies secrets "Copies de fichiers de secrets"
def ssh_keys_without_passphrase secrets "Clés privées sans phrase de passe"

json_string() { # escapes $1 as a JSON string (one line, at most 2000 bytes)
  local s=${1:0:2000}
  s=${s//\\/\\\\}
  s=${s//\"/\\\"}
  s=$(printf '%s' "$s" | tr '\000-\037' ' ')
  printf '"%s"' "$s"
}

emit() { # id status detail [advice]
  printf '{"id":"%s","category":%s,"title":%s,"status":"%s","detail":%s,"advice":%s}\n' \
    "$1" "$(json_string "${CAT[$1]}")" "$(json_string "${TITLE[$1]}")" "$2" \
    "$(json_string "$3")" "$(json_string "${4:-}")"
}

have() { command -v "$1" >/dev/null 2>&1; }
run() { timeout "$CMD_TIMEOUT" "$@" </dev/null; }
first_line() { printf '%s\n' "$1" | sed -n '/./{p;q;}' | cut -c1-200 | sed 's/[.[:space:]]*$//'; }

join_limit() { # items... → "a, b, c et 2 autres"
  local out="" n=0 item
  for item in "$@"; do
    [ -n "$item" ] || continue
    n=$((n + 1))
    [ "$n" -le "$MAX_LIST" ] && out+="${out:+, }$item"
  done
  [ "$n" -gt "$MAX_LIST" ] && out+=" et $((n - MAX_LIST)) autre(s)"
  printf '%s' "$out"
}

plural() { # n singular plural
  if [ "$1" -le 1 ]; then printf '%s %s' "$1" "$2"; else printf '%s %s' "$1" "$3"; fi
}

in_words() { # word list → 0 if word is one of the space-separated list
  case " $2 " in *" $1 "*) return 0 ;; esac
  return 1
}

show() { printf '%s' "${1#"$ROOT"}"; } # path as seen on the real system

NOW=$(date +%s)

# --- accounts ----------------------------------------------------------------

declare -a P_NAME=() P_UID=() P_GID=() P_HOME=() P_SHELL=()
PASSWD_OK=0
if [ -r "$ROOT/etc/passwd" ]; then
  PASSWD_OK=1
  while IFS=: read -r name _ uid gid _ home shell; do
    [ -n "$name" ] && [[ $uid =~ ^[0-9]+$ ]] || continue
    P_NAME+=("$name") P_UID+=("$uid") P_GID+=("$gid") P_HOME+=("$home") P_SHELL+=("$shell")
  done <"$ROOT/etc/passwd"
fi

declare -A SH_PW=() SH_EXP=()
SHADOW_OK=0
if [ -r "$ROOT/etc/shadow" ]; then
  SHADOW_OK=1
  while IFS=: read -r name pw _ _ _ _ _ expire _; do
    [ -n "$name" ] || continue
    SH_PW[$name]=$pw
    SH_EXP[$name]=$expire
  done <"$ROOT/etc/shadow"
fi

declare -A GR_MEM=() GR_GID=()
GROUP_OK=0
if [ -r "$ROOT/etc/group" ]; then
  GROUP_OK=1
  while IFS=: read -r g _ gid mem; do
    [ -n "$g" ] || continue
    GR_MEM[$g]=$mem
    GR_GID[$g]=$gid
  done <"$ROOT/etc/group"
fi

group_exists() { [ -n "${GR_GID[$1]+x}" ]; }

group_of_gid() { # the name /etc/group of the audited root gives to a gid
  local g
  [ -n "$1" ] || return 0
  for g in "${!GR_GID[@]}"; do
    [ "${GR_GID[$g]}" = "$1" ] && { printf '%s\n' "$g"; return 0; }
  done
}

group_members() { # one name per line, sorted: listed members and primary group
  local g=$1 i
  {
    printf '%s\n' "${GR_MEM[$g]:-}" | tr ',' '\n'
    for i in "${!P_NAME[@]}"; do
      [ "${P_GID[$i]}" = "${GR_GID[$g]:-none}" ] && printf '%s\n' "${P_NAME[$i]}"
    done
  } | sed '/^$/d' | sort -u
}

login_shell() {
  case "${1##*/}" in '' | nologin | false | sync | halt | shutdown) return 1 ;; esac
  return 0
}

human_uid() { [ "$1" -eq 0 ] || { [ "$1" -ge 1000 ] && [ "$1" -lt 60000 ]; }; }

# Home directories to inspect: accounts with a login shell or a human uid.
home_of() { # index → home path on disk, or "" if absent or a symlink
  local h="$ROOT${P_HOME[$1]}"
  [ -n "${P_HOME[$1]}" ] && [ "${P_HOME[$1]}" != / ] && [ -d "$h" ] && [ ! -L "$h" ] && printf '%s' "$h"
}

account_expired() { # name
  local e=${SH_EXP[$1]:-}
  [[ $e =~ ^[0-9]+$ ]] && [ "$e" -gt 0 ] && [ $((e * 86400)) -lt "$NOW" ]
}

# Number of keys in an authorized_keys file, without reading the keys out.
key_lines() { grep -cEv '^[[:space:]]*(#|$)' -- "$1" 2>/dev/null || true; }

# --- system ------------------------------------------------------------------

check_os() {
  local f="$ROOT/etc/os-release" id ver code pretty sup esm days
  if [ ! -r "$f" ]; then
    emit os_support unknown "/etc/os-release est illisible." "Vérifier que le script tourne en root."
    return
  fi
  osr() { sed -n "s/^$1=//p" "$f" | head -n 1 | tr -d '"'; }
  id=$(osr ID) ver=$(osr VERSION_ID) code=$(osr VERSION_CODENAME) pretty=$(osr PRETTY_NAME)
  if [ "$id" != ubuntu ]; then
    emit os_support unknown "Système « $pretty » : seule la fin de support d'Ubuntu est évaluée." "Vérifier à la main la date de fin de support de cette distribution."
    return
  fi
  if ! have ubuntu-distro-info; then
    emit os_support unknown "Ubuntu $ver ($code) : ubuntu-distro-info est absent, impossible de connaître la fin de support." "Installer le paquet distro-info (apt install distro-info)."
    return
  fi
  if ! sup=$(run ubuntu-distro-info --supported 2>/dev/null) || [ -z "$sup" ]; then
    emit os_support unknown "ubuntu-distro-info --supported a échoué." "Vérifier le paquet distro-info-data."
    return
  fi
  esm=$(run ubuntu-distro-info --supported-esm 2>/dev/null || true)
  days=$(run ubuntu-distro-info --series "$code" --days=eol 2>/dev/null || true)
  local when=""
  if [[ $days =~ ^-?[0-9]+$ ]]; then
    if [ "$days" -lt 0 ]; then when=" depuis $(( -days )) jours"; else when=", fin de support dans $days jours"; fi
  fi
  if printf '%s\n' "$sup" | grep -qx -- "$code"; then
    if [[ $days =~ ^[0-9]+$ ]] && [ "$days" -lt 60 ]; then
      emit os_support warn "Ubuntu $ver ($code) est supporté$when." "Préparer la mise à niveau vers une version LTS supportée avant la fin de support."
    else
      emit os_support ok "Ubuntu $ver ($code) est supporté$when."
    fi
  elif printf '%s\n' "$esm" | grep -qx -- "$code"; then
    emit os_support warn "Ubuntu $ver ($code) n'a plus que le support étendu ESM (Ubuntu Pro)." "Vérifier qu'Ubuntu Pro est actif (pro status), sinon aucun correctif n'arrive. Prévoir la mise à niveau vers une LTS."
  else
    emit os_support fail "Ubuntu $ver ($code) n'est plus supporté$when : plus aucun correctif de sécurité." \
      "Mettre à niveau vers une version supportée, de préférence une LTS (24.04 ou 26.04), après une sauvegarde vérifiée. Les dépôts d'une version en fin de vie passent sur old-releases.ubuntu.com : suivre la procédure de mise à niveau d'une version EOL."
  fi
}

check_updates() {
  if ! have apt-get; then
    emit security_updates unknown "apt-get est absent : impossible de compter les mises à jour."
    return
  fi
  local out sec total pkgs ua="non" timer="inconnu" age_days="" newest status detail advice=""
  if ! out=$(run apt-get -s -o Debug::NoLocking=true -o Dir::Cache::pkgcache= -o Dir::Cache::srcpkgcache= dist-upgrade 2>&1); then
    emit security_updates unknown "apt-get -s dist-upgrade a échoué : $(first_line "$out")"
    return
  fi
  sec=$(printf '%s\n' "$out" | grep '^Inst ' | grep -c -- '-security' || true)
  total=$(printf '%s\n' "$out" | grep -c '^Inst ' || true)
  pkgs=$(printf '%s\n' "$out" | grep '^Inst ' | grep -- '-security' | awk '{print $2}' | head -n "$MAX_LIST" | paste -sd, - | sed 's/,/, /g')
  if have apt-config; then
    local v
    v=$(run apt-config dump APT::Periodic::Unattended-Upgrade 2>/dev/null | sed -n 's/^APT::Periodic::Unattended-Upgrade "\(.*\)";$/\1/p' | tail -n 1)
    if [ -n "$v" ] && [ "$v" != 0 ] && have unattended-upgrade; then ua=oui; fi
  fi
  if have systemctl; then
    timer=$(run systemctl is-active apt-daily-upgrade.timer 2>/dev/null | head -n 1)
    [ -n "$timer" ] || timer=inconnu
  fi
  if [ -d "$ROOT/var/lib/apt/lists" ]; then
    newest=$(find "$ROOT/var/lib/apt/lists" -maxdepth 1 -type f -name '*Release' -printf '%T@\n' 2>/dev/null | sort -n | tail -n 1)
    newest=${newest%.*}
    [[ $newest =~ ^[0-9]+$ ]] && age_days=$(((NOW - newest) / 86400))
  fi
  detail="$(plural "$sec" "mise à jour de sécurité en attente" "mises à jour de sécurité en attente") ($total au total)"
  [ -n "$pkgs" ] && detail+=" : $pkgs"
  detail+=". unattended-upgrades : $ua, timer apt-daily-upgrade : $timer."
  [ -n "$age_days" ] && detail+=" Listes de paquets mises à jour il y a $age_days j."
  local auto=0
  [ "$ua" = oui ] && [ "$timer" != inactive ] && auto=1
  if [ "$sec" -gt 0 ] && [ "$auto" -eq 0 ]; then
    status=fail
  elif [ "$sec" -gt 0 ] || [ "$auto" -eq 0 ] || { [ -n "$age_days" ] && [ "$age_days" -gt 7 ]; }; then
    status=warn
  else
    status=ok
  fi
  if [ "$status" != ok ]; then
    advice="Installer les correctifs (apt update && apt upgrade) et activer les mises à jour automatiques (dpkg-reconfigure -plow unattended-upgrades)."
    if [ -n "$age_days" ] && [ "$age_days" -gt 7 ]; then
      advice+=" Les listes de paquets ont plus de 7 jours : apt update échoue peut-être (version en fin de vie ?)."
    fi
  fi
  emit security_updates "$status" "$detail" "$advice"
}

check_reboot() {
  local f="$ROOT/var/run/reboot-required" pkgs
  if [ -e "$f" ]; then
    pkgs=$(sort -u "$f.pkgs" 2>/dev/null | head -n "$MAX_LIST" | paste -sd, - | sed 's/,/, /g')
    emit reboot_required warn "Un redémarrage est demandé${pkgs:+ par : $pkgs}. Les correctifs du noyau ou des bibliothèques ne s'appliquent qu'après." \
      "Redémarrer le serveur à un moment calme (sauvegarde vérifiée avant)."
  else
    emit reboot_required ok "Aucun redémarrage en attente."
  fi
}

check_apparmor() {
  local f="$ROOT/sys/module/apparmor/parameters/enabled" v profiles=""
  if [ ! -r "$f" ]; then
    emit apparmor unknown "Le module AppArmor n'est pas chargé ou son état est illisible." "Vérifier avec aa-status."
    return
  fi
  v=$(head -c 1 "$f")
  if [ "$v" != Y ]; then
    emit apparmor fail "AppArmor est désactivé dans le noyau." "Réactiver AppArmor (paramètre de démarrage apparmor=1, paquet apparmor) puis redémarrer."
    return
  fi
  if have aa-status; then
    profiles=$(run aa-status --enforced 2>/dev/null | head -n 1)
  fi
  if [[ $profiles =~ ^[0-9]+$ ]]; then
    emit apparmor ok "AppArmor est activé, $profiles profils en mode enforce."
  else
    emit apparmor ok "AppArmor est activé."
  fi
}

# --- SSH ---------------------------------------------------------------------

SSHD_T="" SSHD_ERR=""
load_sshd() {
  if ! have sshd; then
    SSHD_ERR="sshd est introuvable"
  elif ! SSHD_T=$(run sshd -T 2>&1); then
    SSHD_ERR="sshd -T a échoué : $(first_line "$SSHD_T")"
    SSHD_T=""
  fi
}
sshv() { printf '%s\n' "$SSHD_T" | awk -v k="$1" '$1 == k { $1 = ""; sub(/^ /, ""); out = out (out == "" ? "" : " ") $0 } END { print out }'; }

check_ssh() {
  if [ -n "$SSHD_ERR" ]; then
    local id
    for id in ssh_root_login ssh_password_auth ssh_forwarding ssh_allowusers; do
      emit "$id" unknown "Configuration effective de SSH illisible : $SSHD_ERR." "Lancer sshd -T en root pour voir l'erreur."
    done
    return
  fi
  local v pa kbd pam empty
  v=$(sshv permitrootlogin)
  case "$v" in
    no) emit ssh_root_login ok "PermitRootLogin no : root ne peut pas se connecter en SSH." ;;
    prohibit-password | without-password)
      emit ssh_root_login warn "PermitRootLogin $v : root peut se connecter en SSH avec une clé." \
        "Mettre PermitRootLogin no dans /etc/ssh/sshd_config.d/ et passer par un compte nominatif + sudo. Garder une session ouverte pendant le test." ;;
    forced-commands-only) emit ssh_root_login ok "PermitRootLogin forced-commands-only : root ne peut lancer que les commandes imposées par ses clés." ;;
    yes) emit ssh_root_login fail "PermitRootLogin yes : root peut se connecter en SSH, y compris par mot de passe." \
      "Mettre PermitRootLogin no dans /etc/ssh/sshd_config.d/, vérifier avec sshd -t puis recharger ssh, en gardant une session ouverte." ;;
    *) emit ssh_root_login unknown "Valeur PermitRootLogin inattendue : « $v »." ;;
  esac

  pa=$(sshv passwordauthentication) kbd=$(sshv kbdinteractiveauthentication) pam=$(sshv usepam) empty=$(sshv permitemptypasswords)
  [ -n "$kbd" ] || kbd=$(sshv challengeresponseauthentication)
  local advice="Mettre PasswordAuthentication no et KbdInteractiveAuthentication no dans /etc/ssh/sshd_config.d/, vérifier qu'une clé fonctionne, puis recharger ssh."
  if [ "$empty" = yes ]; then
    emit ssh_password_auth fail "PermitEmptyPasswords yes : un compte sans mot de passe peut se connecter." "Mettre PermitEmptyPasswords no. $advice"
  elif [ "$pa" = yes ]; then
    emit ssh_password_auth fail "PasswordAuthentication yes : SSH accepte les mots de passe, cible des robots qui les devinent." "$advice"
  elif [ "$kbd" = yes ] && [ "$pam" = yes ]; then
    emit ssh_password_auth warn "PasswordAuthentication no, mais KbdInteractiveAuthentication yes avec PAM : un mot de passe peut encore être demandé." "$advice"
  elif [ -z "$pa" ]; then
    emit ssh_password_auth unknown "PasswordAuthentication absent de sshd -T."
  else
    emit ssh_password_auth ok "Connexion par clé uniquement (PasswordAuthentication $pa, KbdInteractiveAuthentication ${kbd:-no})."
  fi

  local open=()
  [ "$(sshv x11forwarding)" = yes ] && open+=("X11Forwarding yes")
  v=$(sshv allowtcpforwarding)
  [ -n "$v" ] && [ "$v" != no ] && open+=("AllowTcpForwarding $v")
  v=$(sshv permittunnel)
  [ -n "$v" ] && [ "$v" != no ] && open+=("PermitTunnel $v")
  v=$(sshv allowstreamlocalforwarding)
  [ -n "$v" ] && [ "$v" != no ] && open+=("AllowStreamLocalForwarding $v")
  if [ "${#open[@]}" -gt 0 ]; then
    emit ssh_forwarding warn "Redirections permises à tous les comptes : $(join_limit "${open[@]}")." \
      "Mettre X11Forwarding no et AllowTcpForwarding no par défaut, puis ne les rouvrir que pour les comptes qui en ont besoin (bloc Match User). Une clé volée sert sinon de tunnel vers les services locaux (127.0.0.1)."
  else
    emit ssh_forwarding ok "X11, TCP et tunnels SSH sont fermés."
  fi

  local users groups
  users=$(sshv allowusers) groups=$(sshv allowgroups)
  if [ -n "$users$groups" ]; then
    emit ssh_allowusers ok "SSH limité à${users:+ AllowUsers $users}${groups:+ AllowGroups $groups}."
  else
    emit ssh_allowusers warn "Ni AllowUsers ni AllowGroups : tout compte ayant un shell et une clé ou un mot de passe peut se connecter en SSH." \
      "Ajouter AllowUsers <comptes> (ou AllowGroups) dans /etc/ssh/sshd_config.d/, vérifier avec sshd -t, recharger ssh en gardant une session ouverte."
  fi
}

check_ssh_failures() {
  if ! have journalctl; then
    emit ssh_failures_24h unknown "journalctl est absent : impossible de lire les journaux SSH."
    return
  fi
  local out fails accepted pw_ok users
  if ! out=$(run journalctl -q --no-pager -o cat -t sshd -t sshd-session --since "24 hours ago" 2>&1); then
    emit ssh_failures_24h unknown "Lecture du journal SSH impossible : $(first_line "$out")"
    return
  fi
  fails=$(printf '%s\n' "$out" | grep -cE '^(Invalid user |Failed (password|publickey|keyboard-interactive)|Connection (closed|reset) by authenticating user )' || true)
  accepted=$(printf '%s\n' "$out" | grep -c '^Accepted ' || true)
  pw_ok=$(printf '%s\n' "$out" | grep -cE '^Accepted (password|keyboard-interactive)' || true)
  users=$(printf '%s\n' "$out" | awk '/^Accepted / {print $4}' | sort | uniq -c | sort -rn | awk '{print $2 " (" $1 ")"}' | head -n "$MAX_LIST" | paste -sd, - | sed 's/,/, /g')
  local detail
  detail="$(plural "$fails" "tentative échouée" "tentatives échouées") et $(plural "$accepted" "connexion acceptée" "connexions acceptées") sur 24 h${users:+ (comptes : $users)}."
  if [ "$pw_ok" -gt 0 ]; then
    emit ssh_failures_24h warn "$detail Dont $pw_ok par mot de passe." "Passer à la connexion par clé uniquement (voir « Connexion SSH par mot de passe »)."
  elif [ "$fails" -ge "$SSH_FAIL_WARN" ]; then
    emit ssh_failures_24h warn "$detail Seuil d'alerte : $SSH_FAIL_WARN." \
      "Vérifier que fail2ban bannit (fail2ban-client status sshd) et que seuls des comptes attendus se connectent. Restreindre le port 22 aux IP connues si possible."
  else
    emit ssh_failures_24h ok "$detail"
  fi
}

# --- network -----------------------------------------------------------------

check_firewall() {
  local out incoming
  local advice="ufw default deny incoming ; ufw allow 22/tcp ; ufw allow 80,443/tcp ; ufw allow 443/udp ; ufw enable (garder une session SSH ouverte pendant le test). Les ports publiés par Docker contournent ufw : voir « Ports Docker publiés »."
  if have ufw; then
    if ! out=$(run ufw status verbose 2>&1); then
      emit firewall unknown "ufw status a échoué : $(first_line "$out")"
    elif printf '%s\n' "$out" | grep -q '^Status: active'; then
      incoming=$(printf '%s\n' "$out" | sed -n 's/^Default: \([a-z]*\) (incoming).*/\1/p')
      case "$incoming" in
        deny | reject) emit firewall ok "ufw est actif et refuse les connexions entrantes par défaut ($incoming)." ;;
        "") emit firewall unknown "ufw est actif mais sa politique entrante est illisible." ;;
        *) emit firewall fail "ufw est actif mais accepte les connexions entrantes par défaut ($incoming)." "$advice" ;;
      esac
    else
      emit firewall fail "ufw est installé mais inactif : aucun filtrage des connexions entrantes." "$advice"
    fi
  elif have nft && out=$(run nft list ruleset 2>/dev/null); then
    if printf '%s\n' "$out" | grep -Eq 'hook input .*policy drop'; then
      emit firewall ok "Pas d'ufw ; nftables a une chaîne input en politique drop."
    else
      emit firewall warn "Pas d'ufw ; aucune chaîne nftables input en politique drop trouvée." "Installer ufw ou vérifier les règles nftables à la main. $advice"
    fi
  elif have iptables && out=$(run iptables -S INPUT 2>/dev/null); then
    if printf '%s\n' "$out" | grep -q '^-P INPUT DROP'; then
      emit firewall ok "Pas d'ufw ; iptables INPUT en politique DROP."
    else
      emit firewall warn "Pas d'ufw ; la politique iptables INPUT n'est pas DROP." "Installer ufw. $advice"
    fi
  else
    emit firewall unknown "Ni ufw, ni nft, ni iptables ne répondent : état du pare-feu inconnu." "Installer et activer ufw. $advice"
  fi
}

check_fail2ban() {
  local out banned total
  if ! have fail2ban-client; then
    emit fail2ban warn "fail2ban n'est pas installé." "Installer fail2ban : la jail sshd est active par défaut sur Ubuntu."
    return
  fi
  if ! out=$(run fail2ban-client status sshd 2>&1); then
    if printf '%s\n' "$out" | grep -qiE 'permission denied|must be root'; then
      emit fail2ban unknown "fail2ban-client n'a pas accès au socket : lancer le script en root."
      return
    fi
    emit fail2ban warn "La jail sshd ne répond pas : $(first_line "$out")" "Démarrer fail2ban (systemctl enable --now fail2ban) et activer la jail sshd dans /etc/fail2ban/jail.local."
    return
  fi
  banned=$(printf '%s\n' "$out" | sed -n 's/.*Currently banned:[[:space:]]*\([0-9]*\).*/\1/p' | head -n 1)
  total=$(printf '%s\n' "$out" | sed -n 's/.*Total banned:[[:space:]]*\([0-9]*\).*/\1/p' | head -n 1)
  emit fail2ban ok "Jail sshd active : ${banned:-?} adresse(s) bannie(s) en ce moment, ${total:-?} au total."
}

check_ports() {
  if ! have ss; then
    emit exposed_ports unknown "ss est absent : impossible de lister les ports en écoute."
    return
  fi
  local out netid local_addr rest addr port iface proc key
  if ! out=$(run ss -H -l -n -t -u -p 2>&1); then
    emit exposed_ports unknown "ss a échoué : $(first_line "$out")"
    return
  fi
  declare -A seen=()
  local found=()
  while read -r netid _ _ _ local_addr _ rest; do
    [ -n "${local_addr:-}" ] || continue
    addr=${local_addr%:*} port=${local_addr##*:} iface=""
    if [[ $addr == *%* ]]; then iface=${addr#*%} addr=${addr%%\%*}; fi
    [ "$iface" = lo ] && continue
    case "$addr" in 0.0.0.0 | '*' | '[::]' | '::' | '[::ffff:0.0.0.0]') ;; *) continue ;; esac
    key="$port/$netid"
    in_words "$key" "$ALLOWED_PORTS" && continue
    [ -n "${seen[$key]+x}" ] && continue
    proc=$(printf '%s' "${rest:-}" | sed -n 's/.*users:(("\([^"]*\)".*/\1/p')
    seen[$key]=1
    found+=("$key${proc:+ ($proc)}")
  done <<<"$out"
  if [ "${#found[@]}" -gt 0 ]; then
    emit exposed_ports warn "$(plural "${#found[@]}" "port écoute" "ports écoutent") sur toutes les interfaces hors liste autorisée : $(join_limit "${found[@]}")." \
      "Faire écouter ces services sur 127.0.0.1 ou les bloquer au pare-feu. Si un port est voulu, l'ajouter à TF_SECURITY_ALLOWED_PORTS (actuellement : $ALLOWED_PORTS)."
  else
    emit exposed_ports ok "Seuls des ports autorisés écoutent sur toutes les interfaces ($ALLOWED_PORTS)."
  fi
}

# --- Docker ------------------------------------------------------------------

DOCKER_ERR=""
docker_ready() {
  if ! have docker; then
    DOCKER_ERR="la commande docker est introuvable"
    return 1
  fi
  return 0
}

check_docker_published() {
  if ! docker_ready; then
    emit docker_published unknown "Ports Docker non vérifiés : $DOCKER_ERR."
    return
  fi
  local out name ports p host hip hport
  if ! out=$(run docker ps --format '{{.Names}}	{{.Ports}}' 2>&1); then
    emit docker_published unknown "docker ps a échoué : $(first_line "$out")"
    return
  fi
  declare -A seen=()
  local found=()
  while IFS=$'\t' read -r name ports; do
    [ -n "$name" ] || continue
    IFS=',' read -ra list <<<"${ports:-}"
    for p in "${list[@]}"; do
      p=${p# }
      [[ $p == *'->'* ]] || continue
      host=${p%%->*} hip=${host%:*} hport=${host##*:}
      case "$hip" in 0.0.0.0 | '[::]' | '::' | '') ;; *) continue ;; esac
      in_words "$hport" "$DOCKER_ALLOWED_PORTS" && continue
      [ -n "${seen[$name:$hport]+x}" ] && continue
      seen[$name:$hport]=1
      found+=("$name → $hport->${p##*->}")
    done
  done <<<"$out"
  if [ "${#found[@]}" -gt 0 ]; then
    emit docker_published warn "Publiés sur toutes les interfaces : $(join_limit "${found[@]}")." \
      "Docker ouvre ces ports en contournant ufw. Les publier sur 127.0.0.1 (ports: \"127.0.0.1:8080:80\") ou les servir via le reverse proxy."
  else
    emit docker_published ok "Aucun port Docker publié sur toutes les interfaces hors $DOCKER_ALLOWED_PORTS."
  fi
}

check_docker_risky() {
  if ! docker_ready; then
    emit docker_risky_containers unknown "Conteneurs non vérifiés : $DOCKER_ERR."
    return
  fi
  local ids out name priv mounts priv_list=() sock_list=()
  if ! ids=$(run docker ps -q --no-trunc 2>&1); then
    emit docker_risky_containers unknown "docker ps a échoué : $(first_line "$ids")"
    return
  fi
  if [ -z "$ids" ]; then
    emit docker_risky_containers ok "Aucun conteneur en marche."
    return
  fi
  # Only the name, the privileged flag and the mount sources (paths) are read.
  # shellcheck disable=SC2086 # ids are hex strings from docker ps
  if ! out=$(run docker inspect --format '{{.Name}}|{{.HostConfig.Privileged}}|{{range .Mounts}}{{printf "%q" .Source}} {{end}}' $(printf '%s\n' "$ids" | head -n 200) 2>/dev/null); then
    [ -n "$out" ] || { emit docker_risky_containers unknown "docker inspect a échoué."; return; }
  fi
  while IFS='|' read -r name priv mounts; do
    [ -n "$name" ] || continue
    name=${name#/}
    [ "$priv" = true ] && priv_list+=("$name")
    case " $mounts" in
      *' "/var/run/docker.sock" '* | *' "/run/docker.sock" '*) sock_list+=("$name (docker.sock)") ;;
      *' "/" '*) sock_list+=("$name (racine de l'hôte)") ;;
    esac
  done <<<"$out"
  local detail=""
  [ "${#priv_list[@]}" -gt 0 ] && detail+="Privileged : $(join_limit "${priv_list[@]}"). "
  [ "${#sock_list[@]}" -gt 0 ] && detail+="Accès root à l'hôte par montage : $(join_limit "${sock_list[@]}"). "
  local advice="Un conteneur privileged ou qui monte /var/run/docker.sock contrôle tout l'hôte : une faille dans ce conteneur donne root. Retirer privileged: true ; pour le socket, passer par un docker-socket-proxy en lecture seule (ex. tecnativa/docker-socket-proxy avec CONTAINERS=1 et POST=0)."
  if [ "${#priv_list[@]}" -gt 0 ]; then
    emit docker_risky_containers fail "${detail% }" "$advice"
  elif [ "${#sock_list[@]}" -gt 0 ]; then
    emit docker_risky_containers warn "${detail% }" "$advice"
  else
    emit docker_risky_containers ok "Aucun conteneur privileged ni montage du socket Docker parmi les conteneurs en marche."
  fi
}

check_docker_group() {
  if [ "$GROUP_OK" -eq 0 ]; then
    emit docker_group unknown "/etc/group est illisible."
    return
  fi
  if ! group_exists docker; then
    emit docker_group ok "Il n'y a pas de groupe docker."
    return
  fi
  local members=() m bad=()
  while IFS= read -r m; do members+=("$m"); done < <(group_members docker)
  for m in "${members[@]}"; do in_words "$m" "$DOCKER_USERS" || bad+=("$m"); done
  if [ "${#members[@]}" -eq 0 ]; then
    emit docker_group ok "Le groupe docker est vide."
  elif [ "${#bad[@]}" -gt 0 ]; then
    emit docker_group fail "Membres du groupe docker (équivalent root) non prévus : $(join_limit "${bad[@]}"). Membres : $(join_limit "${members[@]}")." \
      "Retirer le compte du groupe (gpasswd -d <compte> docker). Pour la supervision (netdata…), passer par un docker-socket-proxy en lecture seule. Les comptes acceptés se déclarent dans TF_SECURITY_DOCKER_USERS."
  else
    emit docker_group ok "Membres du groupe docker (équivalent root), tous prévus : $(join_limit "${members[@]}")."
  fi
}

# --- accounts ----------------------------------------------------------------

check_sudo() {
  if [ ! -r "$ROOT/etc/sudoers" ]; then
    emit sudo_users unknown "/etc/sudoers est illisible : lancer le script en root."
    return
  fi
  local g members=() m parts=() rules=() f line who
  for g in sudo admin wheel; do
    group_exists "$g" || continue
    members=()
    while IFS= read -r m; do members+=("$m"); done < <(group_members "$g")
    [ "${#members[@]}" -gt 0 ] && parts+=("groupe $g : $(join_limit "${members[@]}")")
  done
  local files=("$ROOT/etc/sudoers")
  if [ -d "$ROOT/etc/sudoers.d" ]; then
    for f in "$ROOT"/etc/sudoers.d/*; do
      # sudo ignores names with a dot or ending in ~.
      case "${f##*/}" in *.* | *~) continue ;; esac
      [ -f "$f" ] && [ ! -L "$f" ] && files+=("$f")
    done
  fi
  for f in "${files[@]}"; do
    while IFS= read -r line; do
      line=${line#"${line%%[![:space:]]*}"}
      case "$line" in '#'* | Defaults* | '') continue ;; esac
      case "$line" in *NOPASSWD*) ;; *) continue ;; esac
      who=${line%%[[:space:]]*}
      rules+=("$(show "$f") ($who)")
    done <"$f"
  done
  local detail
  detail="$(join_limit "${parts[@]}")"
  [ -n "$detail" ] || detail="aucun membre des groupes sudo/admin/wheel"
  if [ "${#rules[@]}" -gt 0 ]; then
    emit sudo_users warn "Administrateurs : $detail. Règles NOPASSWD (sudo sans mot de passe) : $(join_limit "${rules[@]}")." \
      "Une règle NOPASSWD fait d'une clé SSH volée un accès root immédiat. La supprimer (visudo -f <fichier>) ou la limiter à une commande précise. Retirer de sudo les comptes qui n'en ont pas besoin (gpasswd -d <compte> sudo)."
  else
    emit sudo_users ok "Administrateurs : $detail. Aucune règle NOPASSWD."
  fi
}

check_empty_passwords() {
  if [ "$SHADOW_OK" -eq 0 ] || [ "$PASSWD_OK" -eq 0 ]; then
    emit empty_passwords unknown "/etc/shadow ou /etc/passwd est illisible : lancer le script en root."
    return
  fi
  local i name found=()
  for i in "${!P_NAME[@]}"; do
    name=${P_NAME[$i]}
    login_shell "${P_SHELL[$i]}" || continue
    [ -n "${SH_PW[$name]+x}" ] || continue
    [ -z "${SH_PW[$name]}" ] && found+=("$name")
  done
  if [ "${#found[@]}" -gt 0 ]; then
    emit empty_passwords fail "Comptes avec un shell et un mot de passe vide : $(join_limit "${found[@]}")." \
      "Verrouiller tout de suite (passwd -l <compte>) ou définir un mot de passe."
  else
    emit empty_passwords ok "Aucun compte avec un shell n'a de mot de passe vide."
  fi
}

check_stale() {
  if [ "$SHADOW_OK" -eq 0 ] || [ "$PASSWD_OK" -eq 0 ]; then
    emit stale_accounts unknown "/etc/shadow ou /etc/passwd est illisible : lancer le script en root."
    return
  fi
  if ! have lslogins; then
    emit stale_accounts unknown "lslogins (util-linux) est absent : dates de dernière connexion inconnues."
    return
  fi
  local i name home pw has_pw has_keys how last epoch age found=() errors=() extra=()
  [ -n "$ROOT" ] && extra=(--lastlog "$ROOT/var/log/lastlog" --wtmp-file "$ROOT/var/log/wtmp")
  for i in "${!P_NAME[@]}"; do
    name=${P_NAME[$i]}
    [ "${P_UID[$i]}" -eq 0 ] && continue # root: see the SSH checks
    login_shell "${P_SHELL[$i]}" || continue
    account_expired "$name" && continue
    pw=${SH_PW[$name]:-}
    has_pw=0 has_keys=0
    case "$pw" in '' | '!'* | '*'*) ;; *) has_pw=1 ;; esac
    home=$(home_of "$i")
    if [ -n "$home" ]; then
      for f in "$home/.ssh/authorized_keys" "$home/.ssh/authorized_keys2"; do
        [ -f "$f" ] && [ "$(key_lines "$f")" -gt 0 ] && has_keys=1
      done
    fi
    [ "$has_pw" -eq 1 ] || [ "$has_keys" -eq 1 ] || continue
    how=""
    [ "$has_pw" -eq 1 ] && how="mot de passe"
    [ "$has_keys" -eq 1 ] && how+="${how:+ et }clé SSH"
    if ! last=$(run lslogins "${extra[@]}" --noheadings --raw -o LAST-LOGIN --time-format=iso -l "$name" 2>/dev/null); then
      errors+=("$name")
      continue
    fi
    last=$(first_line "$last")
    if [ -z "$last" ]; then
      found+=("$name (jamais connecté, $how)")
      continue
    fi
    if ! epoch=$(date -d "$last" +%s 2>/dev/null); then
      errors+=("$name")
      continue
    fi
    age=$(((NOW - epoch) / 86400))
    [ "$age" -ge "$STALE_DAYS" ] && found+=("$name (dernière connexion il y a $age j, $how)")
  done
  local note=""
  [ "${#errors[@]}" -gt 0 ] && note=" Date illisible pour : $(join_limit "${errors[@]}")."
  if [ "${#found[@]}" -gt 0 ]; then
    emit stale_accounts warn "Comptes ouvrables sans connexion depuis $STALE_DAYS jours : $(join_limit "${found[@]}").$note" \
      "Verrouiller les comptes inutilisés (usermod -L -e 1 <compte> : bloque aussi les clés SSH) ou les supprimer après avoir sauvegardé leurs données."
  elif [ "${#errors[@]}" -gt 0 ]; then
    emit stale_accounts unknown "Aucun compte inactif trouvé, mais${note# }"
  else
    emit stale_accounts ok "Tous les comptes qui peuvent se connecter l'ont fait depuis moins de $STALE_DAYS jours."
  fi
}

check_authorized_keys() {
  if [ "$PASSWD_OK" -eq 0 ]; then
    emit authorized_keys unknown "/etc/passwd est illisible."
    return
  fi
  local i name home f n mode owner fps parts=() issues=() total=0
  for i in "${!P_NAME[@]}"; do
    name=${P_NAME[$i]}
    home=$(home_of "$i") || continue
    [ -n "$home" ] || continue
    for f in "$home/.ssh/authorized_keys" "$home/.ssh/authorized_keys2"; do
      [ -e "$f" ] || [ -L "$f" ] || continue
      if [ -L "$f" ] || [ ! -f "$f" ]; then
        issues+=("$(show "$f") n'est pas un fichier ordinaire")
        continue
      fi
      n=$(key_lines "$f")
      [ "$n" -gt 0 ] || continue
      total=$((total + n))
      fps=""
      if have ssh-keygen; then
        # Fingerprint and type only: never the key nor its comment.
        fps=$(run ssh-keygen -l -f "$f" 2>/dev/null | awk '{t = $NF; gsub(/[()]/, "", t); print t " " $2}' | head -n 5 | paste -sd, - | sed 's/,/, /g')
      fi
      parts+=("$name : $(plural "$n" clé clés)${fps:+ ($fps)}")
      mode=$(stat -c %a -- "$f" 2>/dev/null) owner=$(stat -c %u -- "$f" 2>/dev/null)
      if [[ $mode =~ ^[0-7]+$ ]] && [ $((8#$mode & 8#022)) -ne 0 ]; then
        issues+=("$(show "$f") modifiable par d'autres comptes ($mode)")
      fi
      if [ -n "$owner" ] && [ "$owner" != "${P_UID[$i]}" ] && [ "$owner" != 0 ]; then
        issues+=("$(show "$f") appartient à un autre compte (uid $owner)")
      fi
      login_shell "${P_SHELL[$i]}" || issues+=("$name n'a pas de shell mais a des clés (tunnels possibles)")
    done
  done
  local detail
  if [ "${#parts[@]}" -eq 0 ]; then detail="Aucune clé SSH autorisée."; else detail="$(plural "$total" clé clés) au total. $(join_limit "${parts[@]}")."; fi
  if [ "${#issues[@]}" -gt 0 ]; then
    emit authorized_keys warn "$detail Problèmes : $(join_limit "${issues[@]}")." \
      "Mettre authorized_keys en 0600 et le dossier .ssh en 0700, propriété du compte. Retirer les clés des comptes sans shell. Vérifier chaque empreinte : une clé inconnue est un signe d'intrusion."
  else
    emit authorized_keys ok "$detail"
  fi
}

check_home_permissions() {
  if [ "$PASSWD_OK" -eq 0 ]; then
    emit home_permissions unknown "/etc/passwd est illisible."
    return
  fi
  local i name home mode group acl entries=() issues=() checked=0 grantee
  for i in "${!P_NAME[@]}"; do
    name=${P_NAME[$i]}
    human_uid "${P_UID[$i]}" || continue
    home=$(home_of "$i") || continue
    [ -n "$home" ] || continue
    checked=$((checked + 1))
    mode=$(stat -c %a -- "$home" 2>/dev/null) group=$(group_of_gid "$(stat -c %g -- "$home" 2>/dev/null)")
    if [[ $mode =~ ^[0-7]+$ ]]; then
      if [ $((8#$mode & 8#007)) -ne 0 ]; then
        issues+=("$(show "$home") ouvert à tous ($mode)")
      # A group named after the owner is shared as soon as it has another
      # member: only the members tell, never the name.
      elif [ $((8#$mode & 8#070)) -ne 0 ] && [ -n "$group" ] && [ -n "$(group_members "$group" | grep -vx -- "$name")" ]; then
        issues+=("$(show "$home") ouvert au groupe partagé $group ($mode)")
      fi
    fi
    if have getfacl; then
      entries=()
      while IFS= read -r acl; do
        grantee=${acl#*:} grantee=${grantee%%:*}
        in_words "$name:$grantee" "$HOME_ACL_ALLOWED" && continue
        entries+=("$acl")
      done < <(run getfacl -cp -- "$home" 2>/dev/null | grep -E '^(user|group):[^:]+:r')
      [ "${#entries[@]}" -gt 0 ] && issues+=("$(show "$home") ACL $(join_limit "${entries[@]}")")
    fi
  done
  if [ "${#issues[@]}" -gt 0 ]; then
    emit home_permissions warn "Dossiers personnels lisibles par d'autres comptes : $(join_limit "${issues[@]}")." \
      "chmod 750 (ou 700) sur le dossier ; retirer une ACL avec setfacl -x u:<compte> <dossier>. Si un accès est voulu, le déclarer dans TF_SECURITY_HOME_ACL_ALLOWED (propriétaire:compte)."
  elif ! have getfacl; then
    emit home_permissions unknown "Droits Unix corrects sur $checked dossier(s), mais getfacl est absent : ACL non vérifiées." "Installer le paquet acl."
  else
    emit home_permissions ok "$checked dossier(s) personnel(s) fermé(s) aux autres comptes (droits et ACL)."
  fi
}

# --- secrets -----------------------------------------------------------------

search_roots() {
  local d
  for d in "$ROOT/home" "$ROOT/root"; do [ -d "$d" ] && [ ! -L "$d" ] && printf '%s\n' "$d"; done
}

check_secret_copies() {
  local roots=() d found=() mode path n=0
  while IFS= read -r d; do roots+=("$d"); done < <(search_roots)
  if [ "${#roots[@]}" -eq 0 ]; then
    emit plaintext_secret_copies unknown "Ni /home ni /root ne sont lisibles."
    return
  fi
  # Names only: the files are never opened.
  while IFS=' ' read -r mode path; do
    [ -n "$path" ] || continue
    n=$((n + 1))
    if [[ $mode =~ ^[0-7]+$ ]] && [ $((8#$mode & 8#044)) -ne 0 ]; then
      found+=("$(show "$path") (lisible par d'autres, $mode)")
    else
      found+=("$(show "$path")")
    fi
  done < <(timeout 300 find "${roots[@]}" -xdev -maxdepth 8 \
    \( -name node_modules -o -name .git -o -name .cache -o -name .npm -o -name .cargo -o -name .rustup -o -path '*/go/pkg/mod' -o -path '*/.local/share/Trash' \) -prune -o \
    -type f \( -name '.env.*' -o -name '*.env.bak*' -o -name '*env-before*' \) \
    ! -name '*.example' ! -name '*.sample' ! -name '*.template' \
    -printf '%m %p\n' 2>/dev/null | sort -k2)
  if [ "$n" -gt 0 ]; then
    emit plaintext_secret_copies warn "$(plural "$n" "copie" "copies") de fichiers .env trouvée(s) : $(join_limit "${found[@]}")." \
      "Supprimer les copies devenues inutiles, ou les ranger hors des dossiers personnels en 0600. Si une copie a pu être lue par un autre compte, faire tourner les secrets qu'elle contient. Le .env actif n'est pas concerné."
  else
    emit plaintext_secret_copies ok "Aucune copie de .env (.env.*, *.env.bak*, *env-before*) sous /home ni /root."
  fi
}

check_private_keys() {
  if ! have ssh-keygen; then
    emit ssh_keys_without_passphrase unknown "ssh-keygen est absent : clés non vérifiées."
    return
  fi
  local i name home f head err nopass=() badperm=() checked=0
  local tmp_err
  tmp_err=$(mktemp) || { emit ssh_keys_without_passphrase unknown "mktemp a échoué."; return; }
  for i in "${!P_NAME[@]}"; do
    name=${P_NAME[$i]}
    home=$(home_of "$i") || continue
    [ -n "$home" ] && [ -d "$home/.ssh" ] && [ ! -L "$home/.ssh" ] || continue
    while IFS= read -r f; do
      case "${f##*/}" in *.pub | authorized_keys* | known_hosts* | config | environment | rc) continue ;; esac
      # Only the header line is read, under a timeout (a FIFO cannot block).
      head=$(timeout 5 head -c 80 -- "$f" 2>/dev/null | head -n 1)
      [[ $head =~ ^-----BEGIN\ ([A-Z]+\ )?PRIVATE\ KEY----- ]] || continue
      checked=$((checked + 1))
      [[ $head == *ENCRYPTED* ]] && continue
      if timeout 5 ssh-keygen -y -P '' -f "$f" </dev/null >/dev/null 2>"$tmp_err"; then
        nopass+=("$name : ${f##*/}")
      elif grep -q UNPROTECTED "$tmp_err"; then
        badperm+=("$name : ${f##*/}")
      fi
    done < <(find -P "$home/.ssh" -maxdepth 1 -type f -size -64k 2>/dev/null | sort)
  done
  rm -f "$tmp_err"
  local detail="$checked clé(s) privée(s) examinée(s)."
  [ "${#nopass[@]}" -gt 0 ] && detail+=" Sans phrase de passe : $(join_limit "${nopass[@]}")."
  [ "${#badperm[@]}" -gt 0 ] && detail+=" Lisibles par d'autres comptes : $(join_limit "${badperm[@]}")."
  if [ "${#nopass[@]}" -gt 0 ] || [ "${#badperm[@]}" -gt 0 ]; then
    emit ssh_keys_without_passphrase warn "$detail" \
      "Ajouter une phrase de passe (ssh-keygen -p -f <fichier>) et utiliser ssh-agent. Pour une clé d'automate, la limiter côté serveur distant (clé de déploiement en lecture seule, restrict dans authorized_keys). Droits 0600."
  else
    emit ssh_keys_without_passphrase ok "$detail Toutes ont une phrase de passe."
  fi
}

# --- main --------------------------------------------------------------------

# Each check runs in a subshell: a bug in one gives "unknown", not a missing
# report.
run_check() { # function id...
  local fn=$1 out id
  shift
  out=$("$fn") || true
  printf '%s\n' "$out" | grep '^{"id":'
  for id in "$@"; do
    grep -q "^{\"id\":\"$id\"," <<<"$out" || emit "$id" unknown "Vérification interrompue par une erreur du script."
  done
}

if [ -L "$OUT_DIR" ] || [ ! -d "$OUT_DIR" ]; then
  echo "dossier de sortie absent ou lien symbolique : $OUT_DIR" >&2
  exit 1
fi

load_sshd
checks=$(
  run_check check_os os_support
  run_check check_updates security_updates
  run_check check_reboot reboot_required
  run_check check_apparmor apparmor
  run_check check_ssh ssh_root_login ssh_password_auth ssh_forwarding ssh_allowusers
  run_check check_ssh_failures ssh_failures_24h
  run_check check_firewall firewall
  run_check check_fail2ban fail2ban
  run_check check_ports exposed_ports
  run_check check_docker_published docker_published
  run_check check_docker_risky docker_risky_containers
  run_check check_docker_group docker_group
  run_check check_sudo sudo_users
  run_check check_empty_passwords empty_passwords
  run_check check_stale stale_accounts
  run_check check_authorized_keys authorized_keys
  run_check check_home_permissions home_permissions
  run_check check_secret_copies plaintext_secret_copies
  run_check check_private_keys ssh_keys_without_passphrase
)

host=$(uname -n 2>/dev/null || true)
json=$(printf '{"schema":1,"generated_at":"%s","host":%s,"checks":[%s]}' \
  "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$(json_string "$host")" "$(printf '%s\n' "$checks" | paste -sd, -)")

# Atomic, symlink-safe write. The directory may be writable by another
# account, so the temporary name is unpredictable and created with O_EXCL
# (noclobber), then chown/chmod go through the open descriptor, never through
# a path that could have been swapped for a symlink.
tmp="$OUT_DIR/.security.json.$(od -An -N8 -tx1 /dev/urandom | tr -d ' \n')"
set -C
exec 3>"$tmp" || exit 1
set +C
trap 'rm -f -- "$tmp"' EXIT
printf '%s\n' "$json" >&3
if [ -n "$OWNER" ]; then chown -- "$OWNER" /proc/self/fd/3 || exit 1; fi
chmod 0640 /proc/self/fd/3 || exit 1
exec 3>&-
mv -fT -- "$tmp" "$OUT_DIR/security.json"
trap - EXIT
