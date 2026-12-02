package ops

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

// These tests run contrib/ops/security-audit.sh against a fake root
// directory (TF_SECURITY_ROOT) and fake commands (TF_SECURITY_PATH). They
// never read the real system and never need root.

// Real tools the script relies on; everything else is faked or absent.
var auditBaseTools = []string{
	"awk", "cat", "chmod", "chown", "cut", "date", "find", "grep", "head", "mktemp", "mv",
	"od", "paste", "rm", "sed", "sort", "stat", "tail", "timeout", "tr", "uname", "uniq",
}

// The secret values planted in the fake root. None may reach security.json.
const (
	plantedEnvSecret = "SENTINEL_ENV_VALUE_7f3a"
	plantedComment   = "sentinel-key-comment@example.invalid"
)

type auditEnv struct {
	t    *testing.T
	root string // fake /
	bin  string // fake PATH
	out  string // TF_OPS_DIR
	env  []string
	// uid and gid are alice's, the account whose home the tests build: the test
	// user's own ids, or, when the tests run as root, ids no account of the fake
	// /etc/passwd has (root's 0 would make alice and root the same account).
	uid, gid int
}

// homeOwnerAsRoot is alice's id when the tests run as root.
const homeOwnerAsRoot = 4242

func newAuditEnv(t *testing.T) *auditEnv {
	t.Helper()
	a := &auditEnv{t: t, root: t.TempDir(), bin: t.TempDir(), out: t.TempDir(), uid: os.Getuid(), gid: os.Getgid()}
	switch {
	case a.uid == 0:
		a.uid, a.gid = homeOwnerAsRoot, homeOwnerAsRoot
	case a.uid < 1000 || a.uid >= 60000:
		// The audit only looks at human accounts (human_uid in the script): alice must
		// be one, and only root can give her home to another id.
		t.Skipf("l’audit ne regarde que les comptes humains (UID 1000 à 59999) : lance ces tests depuis un tel compte ou en root, pas avec l’UID %d", a.uid)
	}
	for _, tool := range auditBaseTools {
		path, err := exec.LookPath(tool)
		if err != nil {
			t.Skipf("%s absent", tool)
		}
		if err := os.Symlink(path, filepath.Join(a.bin, tool)); err != nil {
			t.Fatal(err)
		}
	}
	return a
}

func (a *auditEnv) file(rel, content string, mode os.FileMode) string {
	a.t.Helper()
	path := filepath.Join(a.root, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		a.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		a.t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		a.t.Fatal(err)
	}
	a.ownHome(rel)
	return path
}

// ownHome gives what the tests write under home/ to alice, as on a server. Only
// root has to: a user's own files are already theirs.
func (a *auditEnv) ownHome(rel string) {
	a.t.Helper()
	if os.Getuid() != 0 || !strings.HasPrefix(rel, "home/") {
		return
	}
	for p := rel; p != "home" && p != "."; p = filepath.Dir(p) {
		if err := os.Lchown(filepath.Join(a.root, p), a.uid, a.gid); err != nil {
			a.t.Fatal(err)
		}
	}
}

func (a *auditEnv) dir(rel string, mode os.FileMode) string {
	a.t.Helper()
	path := filepath.Join(a.root, rel)
	if err := os.MkdirAll(path, mode); err != nil {
		a.t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		a.t.Fatal(err)
	}
	a.ownHome(rel)
	return path
}

// fake installs a command that runs body (bash) and logs its arguments.
func (a *auditEnv) fake(name, body string) {
	a.t.Helper()
	script := "#!" + bashPath(a.t) + "\nprintf '%s\\n' \"" + name + " $*\" >>\"" + filepath.Join(a.bin, "calls.log") + "\"\n" + body + "\n"
	if err := os.WriteFile(filepath.Join(a.bin, name), []byte(script), 0o755); err != nil {
		a.t.Fatal(err)
	}
}

// fakeOutput installs a command printing out and exiting with rc.
func (a *auditEnv) fakeOutput(name, out string, rc int) {
	a.t.Helper()
	data := filepath.Join(a.bin, name+".out")
	if err := os.WriteFile(data, []byte(out), 0o644); err != nil {
		a.t.Fatal(err)
	}
	a.fake(name, fmt.Sprintf("cat %q\nexit %d", data, rc))
}

func bashPath(t *testing.T) string {
	t.Helper()
	p, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash absent")
	}
	return p
}

func (a *auditEnv) sshKey(rel, passphrase string) {
	a.t.Helper()
	keygen, err := exec.LookPath("ssh-keygen")
	if err != nil {
		a.t.Skip("ssh-keygen absent")
	}
	path := filepath.Join(a.root, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		a.t.Fatal(err)
	}
	if out, err := exec.Command(keygen, "-q", "-t", "ed25519", "-N", passphrase, "-C", plantedComment, "-f", path).CombinedOutput(); err != nil {
		a.t.Fatalf("ssh-keygen : %v %s", err, out)
	}
	a.ownHome(rel)
	a.ownHome(rel + ".pub")
	if _, err := os.Stat(filepath.Join(a.bin, "ssh-keygen")); err != nil {
		if err := os.Symlink(keygen, filepath.Join(a.bin, "ssh-keygen")); err != nil {
			a.t.Fatal(err)
		}
	}
}

func (a *auditEnv) run() (*SecurityReport, string) {
	a.t.Helper()
	cmd := exec.Command(bashPath(a.t), contribScript(a.t, "security-audit.sh"))
	cmd.Env = append([]string{"TF_SECURITY_PATH=" + a.bin, "TF_SECURITY_ROOT=" + a.root, "TF_OPS_DIR=" + a.out, "HOME=" + a.bin}, a.env...)
	if output, err := cmd.CombinedOutput(); err != nil {
		a.t.Fatalf("script : %v\n%s", err, output)
	}
	raw, err := os.ReadFile(filepath.Join(a.out, SecurityFile))
	if err != nil {
		a.t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(a.out, SecurityFile))
	if err != nil {
		a.t.Fatal(err)
	}
	if info.Mode().Perm() != 0o640 {
		a.t.Fatalf("droits : %v", info.Mode().Perm())
	}
	if entries, _ := os.ReadDir(a.out); len(entries) != 1 {
		a.t.Fatalf("fichiers temporaires laissés : %v", entries)
	}
	var strict struct {
		Schema      int    `json:"schema"`
		GeneratedAt string `json:"generated_at"`
		Host        string `json:"host"`
		Checks      []map[string]string
	}
	if err := json.Unmarshal(raw, &strict); err != nil {
		a.t.Fatalf("JSON invalide : %v\n%s", err, raw)
	}
	if _, err := time.Parse(time.RFC3339, strict.GeneratedAt); err != nil || strict.Schema != 1 {
		a.t.Fatalf("en-tête : %+v", strict)
	}
	for _, c := range strict.Checks {
		for _, k := range []string{"id", "category", "title", "status", "detail", "advice"} {
			if _, ok := c[k]; !ok {
				a.t.Fatalf("champ %s absent : %v", k, c)
			}
		}
	}
	r, err := readSecurity(NewSource(a.out))
	if err != nil {
		a.t.Fatal(err)
	}
	return r, string(raw)
}

var auditIDs = []string{
	"os_support", "security_updates", "reboot_required", "apparmor",
	"ssh_root_login", "ssh_password_auth", "ssh_forwarding", "ssh_allowusers", "ssh_failures_24h",
	"firewall", "fail2ban", "exposed_ports",
	"docker_published", "docker_risky_containers", "docker_group",
	"sudo_users", "empty_passwords", "stale_accounts", "authorized_keys", "home_permissions",
	"plaintext_secret_copies", "ssh_keys_without_passphrase",
}

func statuses(t *testing.T, r *SecurityReport) map[string]SecurityCheck {
	t.Helper()
	got := map[string]SecurityCheck{}
	for _, c := range r.Checks {
		if _, dup := got[c.ID]; dup {
			t.Fatalf("vérification en double : %s", c.ID)
		}
		got[c.ID] = c
	}
	var missing []string
	for _, id := range auditIDs {
		if _, ok := got[id]; !ok {
			missing = append(missing, id)
		}
	}
	if len(missing) > 0 || len(got) != len(auditIDs) {
		var ids []string
		for id := range got {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		t.Fatalf("vérifications manquantes %v (reçues %v)", missing, ids)
	}
	return got
}

func iso(d time.Duration) string { return time.Now().Add(-d).UTC().Format("2006-01-02T15:04:05+00:00") }

func baseAccounts(a *auditEnv, uid int) {
	a.file("etc/passwd", fmt.Sprintf(`root:x:0:0:root:/root:/bin/bash
daemon:x:1:1:daemon:/usr/sbin:/usr/sbin/nologin
alice:x:%d:%d:Alice:/home/alice:/bin/bash
`, uid, uid), 0o644)
	a.file("etc/shadow", "root:*:19000:0:99999:7:::\ndaemon:*:19000:0:99999:7:::\nalice:$6$salt$hash:19000:0:99999:7:::\n", 0o640)
	a.file("etc/group", fmt.Sprintf("root:x:0:\nsudo:x:27:alice\ndocker:x:987:alice\nalice:x:%d:\n", uid), 0o644)
	a.file("etc/sudoers", "Defaults env_reset\nroot ALL=(ALL:ALL) ALL\n%sudo ALL=(ALL:ALL) ALL\n#includedir /etc/sudoers.d\n", 0o440)
}

func TestSecurityAuditScriptHealthyServer(t *testing.T) {
	a := newAuditEnv(t)
	baseAccounts(a, a.uid)
	a.file("etc/os-release", "PRETTY_NAME=\"Ubuntu 24.04.3 LTS\"\nID=ubuntu\nVERSION_ID=\"24.04\"\nVERSION_CODENAME=noble\n", 0o644)
	a.file("sys/module/apparmor/parameters/enabled", "Y\n", 0o644)
	a.dir("root", 0o700)
	a.dir("home/alice", 0o750)
	a.file("home/alice/.env", "KEY="+plantedEnvSecret+"\n", 0o600) // the active .env is not a copy
	a.file("home/alice/app/.env.example", "KEY=\n", 0o644)
	a.sshKey("home/alice/.ssh/id_ed25519", "correct horse")
	pub, err := os.ReadFile(filepath.Join(a.root, "home/alice/.ssh/id_ed25519.pub"))
	if err != nil {
		t.Fatal(err)
	}
	a.file("home/alice/.ssh/authorized_keys", string(pub), 0o600)
	a.env = append(a.env, "TF_SECURITY_DOCKER_USERS=alice")

	a.fake("ubuntu-distro-info", `case "$*" in
  --supported) printf 'jammy\nnoble\nresolute\n' ;;
  --supported-esm) printf 'focal\njammy\nnoble\n' ;;
  *--days=eol*) echo 900 ;;
  *) exit 1 ;;
esac`)
	a.fakeOutput("apt-get", "Reading package lists...\nInst libfoo [1.0] (1.1 Ubuntu:24.04/noble-updates [amd64])\nConf libfoo (1.1)\n", 0)
	a.fakeOutput("apt-config", "APT::Periodic::Unattended-Upgrade \"1\";\n", 0)
	a.fakeOutput("unattended-upgrade", "", 0)
	a.fakeOutput("systemctl", "active\n", 0)
	a.fakeOutput("aa-status", "42\n", 0)
	a.fakeOutput("sshd", "port 22\npermitrootlogin no\npasswordauthentication no\nkbdinteractiveauthentication no\nusepam yes\npermitemptypasswords no\nx11forwarding no\nallowtcpforwarding no\npermittunnel no\nallowstreamlocalforwarding no\nallowusers alice\n", 0)
	a.fakeOutput("journalctl", "Accepted publickey for alice from 192.0.2.1 port 5000 ssh2: ED25519 SHA256:x\nInvalid user bob from 198.51.100.7 port 1\n", 0)
	a.fakeOutput("ufw", "Status: active\nLogging: on (low)\nDefault: deny (incoming), allow (outgoing), deny (routed)\nNew profiles: skip\n", 0)
	a.fakeOutput("fail2ban-client", "Status for the jail: sshd\n|- Filter\n|  |- Currently failed: 1\n`- Actions\n   |- Currently banned: 3\n   |- Total banned: 40\n", 0)
	a.fakeOutput("ss", "tcp LISTEN 0 4096 0.0.0.0:22 0.0.0.0:* users:((\"sshd\",pid=1,fd=3))\ntcp LISTEN 0 4096 [::]:443 [::]:* users:((\"docker-proxy\",pid=2,fd=4))\ntcp LISTEN 0 4096 127.0.0.1:7654 0.0.0.0:* users:((\"tmuxatlas\",pid=3,fd=5))\nudp UNCONN 0 0 127.0.0.53%lo:53 0.0.0.0:* users:((\"systemd-resolve\",pid=4,fd=6))\n", 0)
	a.fake("docker", `case "$1 $2" in
  "ps --format") printf 'traefik\t0.0.0.0:443->443/tcp, [::]:443->443/tcp\ndb\t127.0.0.1:5432->5432/tcp\n' ;;
  "ps -q") printf 'aaa\nbbb\n' ;;
  inspect*) printf '/traefik|false|"/srv/traefik/config" \n/db|false|"/var/lib/docker/volumes/db/_data" \n' ;;
  *) exit 3 ;;
esac`)
	a.fake("lslogins", "printf '%s\\n' '"+iso(48*time.Hour)+"'")
	a.fakeOutput("getfacl", "user::rwx\ngroup::r-x\nother::---\n", 0)

	r, raw := a.run()
	got := statuses(t, r)
	for _, id := range auditIDs {
		if got[id].Status != SecurityOK {
			t.Errorf("%s : %s (%s)", id, got[id].Status, got[id].Detail)
		}
	}
	if !strings.Contains(got["authorized_keys"].Detail, "alice : 1 clé (ED25519 SHA256:") {
		t.Errorf("empreinte absente : %s", got["authorized_keys"].Detail)
	}
	if !strings.Contains(got["ssh_failures_24h"].Detail, "alice (1)") {
		t.Errorf("connexions : %s", got["ssh_failures_24h"].Detail)
	}
	assertNoSecret(t, a, raw)
}

// A home in 0750 whose group carries the owner's name is still shared when
// that group has another member.
func TestSecurityAuditHomeGroupNamedAfterTheOwner(t *testing.T) {
	for _, test := range []struct {
		name, members, want string
	}{
		{"another member", "bob", SecurityWarn},
		{"the owner only", "alice", SecurityOK},
		{"no listed member", "", SecurityOK},
	} {
		t.Run(test.name, func(t *testing.T) {
			a := newAuditEnv(t)
			baseAccounts(a, a.uid)
			a.file("etc/group", fmt.Sprintf("root:x:0:\nsudo:x:27:alice\ndocker:x:987:alice\nalice:x:%d:%s\n", a.gid, test.members), 0o644)
			a.dir("root", 0o700)
			a.dir("home/alice", 0o750)
			a.fakeOutput("getfacl", "user::rwx\ngroup::r-x\nother::---\n", 0)
			r, _ := a.run()
			got := statuses(t, r)["home_permissions"]
			if got.Status != test.want {
				t.Fatalf("home_permissions : %s (%s), attendu %s", got.Status, got.Detail, test.want)
			}
			if test.want == SecurityWarn && !strings.Contains(got.Detail, "ouvert au groupe partagé alice (750)") {
				t.Errorf("détail : %s", got.Detail)
			}
		})
	}
}

func TestSecurityAuditScriptDegradedServer(t *testing.T) {
	a := newAuditEnv(t)
	a.file("etc/passwd", `root:x:0:0:root:/root:/bin/bash
openclaw:x:1001:1001::/home/openclaw:/bin/bash
ubuntu:x:1002:1002::/home/ubuntu:/bin/bash
nopw:x:1003:1003::/home/nopw:/bin/sh
www-data:x:33:33::/var/www:/usr/sbin/nologin
`, 0o644)
	a.file("etc/shadow", "root:*:1::::::\nopenclaw:$6$a$b:1::::::\nubuntu:!:1::::::\nnopw::1::::::\nwww-data:*:1::::::\n", 0o640)
	a.file("etc/group", "sudo:x:27:openclaw,ubuntu\ndocker:x:987:openclaw,netdata\nnetdata:x:110:\n", 0o644)
	a.file("etc/sudoers", "root ALL=(ALL:ALL) ALL\n", 0o440)
	a.file("etc/sudoers.d/90-cloud-init-users", "# Created by cloud-init\nubuntu ALL=(ALL) NOPASSWD:ALL\n", 0o440)
	a.file("etc/sudoers.d/README.disabled~", "ghost ALL=(ALL) NOPASSWD:ALL\n", 0o440) // ignored by sudo
	a.file("etc/os-release", "PRETTY_NAME=\"Ubuntu 25.04\"\nID=ubuntu\nVERSION_ID=\"25.04\"\nVERSION_CODENAME=plucky\n", 0o644)
	a.file("sys/module/apparmor/parameters/enabled", "N\n", 0o644)
	a.file("var/run/reboot-required", "*** System restart required ***\n", 0o644)
	a.file("var/run/reboot-required.pkgs", "linux-image-6.14\nlibc6\nlibc6\n", 0o644)
	a.dir("root", 0o700)
	a.dir("home/openclaw", 0o755)
	a.dir("home/ubuntu", 0o750)
	a.dir("home/nopw", 0o750)
	a.file("home/openclaw/app/.env.production.bak", "KEY="+plantedEnvSecret+"\n", 0o644)
	a.file("home/openclaw/app/.env.local", "KEY="+plantedEnvSecret+"\n", 0o600)
	a.file("home/openclaw/app/env-before-rotation", "KEY="+plantedEnvSecret+"\n", 0o600)
	a.file("home/openclaw/app/node_modules/pkg/.env.test", "KEY=x\n", 0o600) // pruned
	a.file("home/openclaw/app/.env.example", "KEY=\n", 0o644)
	a.sshKey("home/openclaw/.ssh/id_ed25519", "")
	if err := os.Symlink("/etc/passwd", filepath.Join(a.root, "home/openclaw/.ssh/id_link")); err != nil {
		t.Fatal(err)
	}
	pub, err := os.ReadFile(filepath.Join(a.root, "home/openclaw/.ssh/id_ed25519.pub"))
	if err != nil {
		t.Fatal(err)
	}
	a.file("home/ubuntu/.ssh/authorized_keys", string(pub)+string(pub), 0o664)
	a.env = append(a.env, "TF_SECURITY_DOCKER_USERS=docker-ops")

	a.fake("ubuntu-distro-info", `case "$*" in
  --supported) printf 'jammy\nnoble\n' ;;
  --supported-esm) printf 'focal\njammy\nnoble\n' ;;
  *--days=eol*) echo -312 ;;
esac`)
	a.fakeOutput("apt-get", "Inst openssl [3.4.1-1] (3.4.1-1ubuntu1 Ubuntu:25.04/plucky-security [amd64])\nInst libssl3 [3.4.1-1] (3.4.1-1ubuntu1 Ubuntu:25.04/plucky-security [amd64])\nInst vim [2] (3 Ubuntu:25.04/plucky-updates [amd64])\n", 0)
	a.fakeOutput("apt-config", "APT::Periodic::Unattended-Upgrade \"0\";\n", 0)
	a.fakeOutput("systemctl", "inactive\n", 3)
	a.fakeOutput("sshd", "permitrootlogin yes\npasswordauthentication yes\nkbdinteractiveauthentication no\nusepam yes\nx11forwarding yes\nallowtcpforwarding yes\npermittunnel no\nallowstreamlocalforwarding yes\n", 0)
	a.fakeOutput("journalctl", "Failed password for root from 203.0.113.9 port 1 ssh2\nFailed password for invalid user admin from 203.0.113.9 port 2 ssh2\nInvalid user admin from 203.0.113.9 port 2\nAccepted password for openclaw from 203.0.113.10 port 3 ssh2\n", 0)
	a.fakeOutput("ufw", "Status: inactive\n", 0)
	a.fakeOutput("ss", "tcp LISTEN 0 4096 0.0.0.0:22 0.0.0.0:* users:((\"sshd\",pid=1,fd=3))\ntcp LISTEN 0 4096 0.0.0.0:5432 0.0.0.0:* users:((\"postgres\",pid=2,fd=3))\ntcp LISTEN 0 4096 [::]:5432 [::]:* users:((\"postgres\",pid=2,fd=4))\nudp UNCONN 0 0 *:41641 *:* users:((\"tailscaled\",pid=3,fd=5))\n", 0)
	a.fake("docker", `case "$1 $2" in
  "ps --format") printf 'web\t0.0.0.0:8080->80/tcp, [::]:8080->80/tcp, 0.0.0.0:443->443/tcp\nproxy\t:::9000-9001->9000-9001/tcp\n' ;;
  "ps -q") printf 'aaa\nbbb\nccc\n' ;;
  inspect*) printf '/web|true|\n/traefik|false|"/var/run/docker.sock" "/srv/x" \n/agent|false|"/" \n' ;;
esac`)
	a.fake("lslogins", `case "$*" in
  *openclaw*) echo '`+iso(200*24*time.Hour)+`' ;;
  *ubuntu*) echo '' ;;
  *) echo '`+iso(time.Hour)+`' ;;
esac`)
	a.fake("getfacl", `case "$*" in
  *openclaw*) printf 'user::rwx\nuser:agents:r-x\ngroup::---\nmask::r-x\nother::r-x\n' ;;
  *) printf 'user::rwx\ngroup::r-x\nother::---\n' ;;
esac`)

	r, raw := a.run()
	got := statuses(t, r)
	want := map[string]string{
		"os_support": "fail", "security_updates": "fail", "reboot_required": "warn", "apparmor": "fail",
		"ssh_root_login": "fail", "ssh_password_auth": "fail", "ssh_forwarding": "warn", "ssh_allowusers": "warn",
		"ssh_failures_24h": "warn", "firewall": "fail", "fail2ban": "warn", "exposed_ports": "warn",
		"docker_published": "warn", "docker_risky_containers": "fail", "docker_group": "fail",
		"sudo_users": "warn", "empty_passwords": "fail", "stale_accounts": "warn", "authorized_keys": "warn",
		"home_permissions": "warn", "plaintext_secret_copies": "warn", "ssh_keys_without_passphrase": "warn",
	}
	for id, status := range want {
		if got[id].Status != status {
			t.Errorf("%s : %s, attendu %s (%s)", id, got[id].Status, status, got[id].Detail)
		}
		if got[id].Status != SecurityOK && got[id].Advice == "" {
			t.Errorf("%s : pas de conseil", id)
		}
	}
	contains := map[string][]string{
		"os_support":                  {"25.04", "plucky", "depuis 312 jours"},
		"security_updates":            {"2 mises à jour de sécurité", "openssl, libssl3", "unattended-upgrades : non"},
		"reboot_required":             {"libc6, linux-image-6.14"},
		"exposed_ports":               {"5432/tcp (postgres)", "41641/udp (tailscaled)"},
		"docker_published":            {"web → 8080->80/tcp", "proxy → 9000-9001->9000-9001/tcp"},
		"docker_risky_containers":     {"Privileged : web", "traefik (docker.sock)", "agent (racine de l'hôte)"},
		"docker_group":                {"non prévus : netdata, openclaw"},
		"sudo_users":                  {"groupe sudo : openclaw, ubuntu", "/etc/sudoers.d/90-cloud-init-users (ubuntu)"},
		"empty_passwords":             {"nopw"},
		"stale_accounts":              {"openclaw (dernière connexion il y a 200 j, mot de passe)", "ubuntu (jamais connecté, clé SSH)"},
		"authorized_keys":             {"ubuntu : 2 clés", "modifiable par d'autres comptes (664)"},
		"home_permissions":            {"/home/openclaw ouvert à tous (755)", "user:agents:r-x"},
		"plaintext_secret_copies":     {"/home/openclaw/app/.env.production.bak (lisible par d'autres, 644)", "/home/openclaw/app/.env.local", "/home/openclaw/app/env-before-rotation"},
		"ssh_keys_without_passphrase": {"openclaw : id_ed25519"},
		"ssh_failures_24h":            {"3 tentatives échouées", "Dont 1 par mot de passe"},
	}
	for id, parts := range contains {
		for _, part := range parts {
			if !strings.Contains(got[id].Detail, part) {
				t.Errorf("%s : %q absent de %q", id, part, got[id].Detail)
			}
		}
	}
	for _, absent := range []string{"node_modules", ".env.example", "ghost", "443->443"} {
		if strings.Contains(raw, absent) {
			t.Errorf("%q ne devrait pas apparaître", absent)
		}
	}
	if strings.Contains(got["ssh_keys_without_passphrase"].Detail, "id_link") {
		t.Errorf("lien symbolique suivi : %s", got["ssh_keys_without_passphrase"].Detail)
	}
	assertNoSecret(t, a, raw)

	// The hub turns each failed check into an alert.
	m := New(a.out)
	m.Refresh()
	resp := m.Snapshot()
	if resp.Security.Fail != 9 || resp.Security.Stale || resp.Security.Tone != "critical" {
		t.Fatalf("vue : %+v", resp.Security)
	}
	keys := map[string]bool{}
	for _, s := range OpsSignals(resp) {
		keys[s.Key] = true
	}
	for id, status := range want {
		if keys[SecurityCheckKey(id)] != (status == "fail") {
			t.Errorf("signal %s : %v", id, keys[SecurityCheckKey(id)])
		}
	}
}

// With no tool and no readable file, nothing may be reported "ok" by default.
func TestSecurityAuditScriptNothingAvailable(t *testing.T) {
	a := newAuditEnv(t)
	r, _ := a.run()
	got := statuses(t, r)
	for _, id := range auditIDs {
		switch id {
		case "reboot_required": // the absence of the file is the information
			continue
		case "fail2ban":
			if got[id].Status != SecurityWarn {
				t.Errorf("%s : %s", id, got[id].Status)
			}
			continue
		}
		if got[id].Status != SecurityUnknown {
			t.Errorf("%s : %s au lieu de unknown (%s)", id, got[id].Status, got[id].Detail)
		}
		if got[id].Detail == "" {
			t.Errorf("%s : raison absente", id)
		}
	}
}

func TestSecurityAuditScriptRefusesSymlinkedOutput(t *testing.T) {
	a := newAuditEnv(t)
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(a.out, link); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bashPath(t), contribScript(t, "security-audit.sh"))
	cmd.Env = []string{"TF_SECURITY_PATH=" + a.bin, "TF_SECURITY_ROOT=" + a.root, "TF_OPS_DIR=" + link}
	if err := cmd.Run(); err == nil {
		t.Fatal("dossier de sortie en lien symbolique accepté")
	}
	cmd = exec.Command(bashPath(t), contribScript(t, "security-audit.sh"))
	cmd.Env = []string{"TF_SECURITY_PATH=" + a.bin, "TF_OPS_DIR=" + a.out, "TF_OPS_OWNER=root;id"}
	if err := cmd.Run(); err == nil {
		t.Fatal("TF_OPS_OWNER invalide accepté")
	}
}

func assertNoSecret(t *testing.T, a *auditEnv, raw string) {
	t.Helper()
	if strings.Contains(raw, plantedEnvSecret) || strings.Contains(raw, plantedComment) || strings.Contains(raw, "PRIVATE KEY") {
		t.Fatalf("une valeur secrète a fuité dans le rapport :\n%s", raw)
	}
	// The script must never have read a key or a .env through a fake
	// command either.
	if calls, err := os.ReadFile(filepath.Join(a.bin, "calls.log")); err == nil && strings.Contains(string(calls), ".env") {
		t.Fatalf("un fichier .env a été passé à une commande :\n%s", calls)
	}
}
