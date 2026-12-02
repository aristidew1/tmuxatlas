package aiaccounts

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// The test binary also serves as the launcher (`<test> ai ...`), so tmux
// windows and AGY workers run the code under test.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "ai" {
		os.Exit(Main(os.Args[2:]))
	}
	os.Exit(m.Run())
}

// fakeCLI records how it was launched in <config>/launch.json; "status"
// reports connected when <config>/connected exists.
const fakeCLI = `#!/bin/sh
name=$(basename "$0")
case "$name" in
  codex) config="$CODEX_HOME" ;;
  claude) config="$CLAUDE_CONFIG_DIR" ;;
  agy) config="$HOME/.gemini/antigravity-cli" ;;
esac
for a in "$@"; do
  if [ "$a" = "status" ]; then
    if [ -f "$config/connected" ]; then
      [ "$name" = claude ] && echo '{"loggedIn": true}' || echo 'Logged in using ChatGPT'
      exit 0
    fi
    [ "$name" = claude ] && echo '{"loggedIn": false}' || echo 'Not logged in'
    exit 1
  fi
done
argv=$(printf '%s' "$*" | sed 's/"/\\"/g')
{
  printf '{"argv":"%s",' "$argv"
  printf '"config":"%s",' "$config"
  printf '"cwd":"%s",' "$(pwd)"
  case "$name" in
    codex) key="${OPENAI_API_KEY:-}" ;;
    claude) key="${ANTHROPIC_API_KEY:-}" ;;
    *) key="${GEMINI_API_KEY:-}" ;;
  esac
  printf '"api_key":"%s",' "$key"
  printf '"sandbox":"%s",' "${IS_SANDBOX:-}"
  printf '"keyring":"%s",' "${DBUS_SESSION_BUS_ADDRESS:-}"
  printf '"agy_account":"%s",' "${AGY_ACCOUNT:-}"
  printf '"ai_person":"%s",' "${AI_PERSON:-}"
  printf '"author":"%s <%s>",' "${GIT_AUTHOR_NAME:-}" "${GIT_AUTHOR_EMAIL:-}"
  printf '"git_count":"%s"}' "${GIT_CONFIG_COUNT:-}"
} > "$config/launch.json"
if [ -n "$FAKE_CONNECT_ON_LOGIN" ]; then
  case "$*" in *login*) touch "$config/connected" ;; esac
fi
exit "${FAKE_EXIT:-0}"
`

type env struct {
	t     *testing.T
	store *Store
	bin   string
}

func setup(t *testing.T) *env {
	t.Helper()
	root := t.TempDir()
	bin := filepath.Join(root, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"claude", "codex", "agy"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(fakeCLI), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("HOME", filepath.Join(root, "home"))
	t.Setenv("TMUX", "")
	t.Setenv("TMUX_PANE", "")
	t.Setenv("AI_PERSON", "")
	if v, ok := os.LookupEnv("IS_SANDBOX"); ok {
		os.Unsetenv("IS_SANDBOX")
		t.Cleanup(func() { os.Setenv("IS_SANDBOX", v) })
	}
	t.Setenv("OPENAI_API_KEY", "sk-test")
	t.Setenv("ANTHROPIC_API_KEY", "sk-ant-test")
	s, err := OpenStore(filepath.Join(root, "profiles"))
	if err != nil {
		t.Fatal(err)
	}
	return &env{t: t, store: s, bin: bin}
}

func (e *env) add(provider, name, person string) Profile {
	e.t.Helper()
	p, err := e.store.Add(provider, name, "", person)
	if err != nil {
		e.t.Fatal(err)
	}
	return p
}

func (e *env) connect(p Profile) {
	e.t.Helper()
	dir, _ := e.store.Dir(p)
	if err := os.WriteFile(filepath.Join(dir, "config", "connected"), nil, 0o600); err != nil {
		e.t.Fatal(err)
	}
}

func readLaunch(t *testing.T, s *Store, p Profile) map[string]string {
	t.Helper()
	dir, _ := s.Dir(p)
	var out map[string]string
	data, err := os.ReadFile(filepath.Join(dir, "config", "launch.json"))
	if err != nil {
		t.Fatalf("pas de lancement enregistré : %v", err)
	}
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("launch.json : %v (%s)", err, data)
	}
	return out
}

func captureIO(t *testing.T, input string) (*bytes.Buffer, *bytes.Buffer) {
	t.Helper()
	var out, errBuf bytes.Buffer
	oldIn, oldOut, oldErr, oldReader := stdin, stdout, stderr, reader
	stdin, stdout, stderr, reader = strings.NewReader(input), &out, &errBuf, nil
	t.Cleanup(func() { stdin, stdout, stderr, reader = oldIn, oldOut, oldErr, oldReader })
	return &out, &errBuf
}

func TestProfilesHaveIndependentEnvironmentsAndPrivateFiles(t *testing.T) {
	e := setup(t)
	a := e.add("codex", "Alice Codex", "Alice")
	b := e.add("codex", "Bob Codex", "Bob")
	for _, p := range []Profile{a, b} {
		code, err := Execute(e.store, p, "run", []string{"--model", "x"})
		if err != nil || code != 0 {
			t.Fatalf("lancement : %d %v", code, err)
		}
	}
	la, lb := readLaunch(t, e.store, a), readLaunch(t, e.store, b)
	if la["config"] == lb["config"] || !strings.HasSuffix(la["config"], a.ID+"/config") {
		t.Fatalf("dossiers non isolés : %v / %v", la, lb)
	}
	if la["api_key"] != "" {
		t.Fatal("les clés d'API qui imposent une autre identité sont retirées")
	}
	if !strings.Contains(la["argv"], `-c cli_auth_credentials_store="file" --model x`) {
		t.Fatalf("arguments : %s", la["argv"])
	}
	for _, path := range []string{e.store.Root, filepath.Join(e.store.Root, a.ID), filepath.Join(e.store.Root, a.ID, "profile.json")} {
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm()&0o077 != 0 {
			t.Fatalf("%s doit être privé : %v", path, info.Mode())
		}
	}
}

func TestClaudeRootBypassFollowsTheSettingsFile(t *testing.T) {
	e := setup(t)
	if os.Geteuid() != 0 {
		t.Skip("le bypass ne concerne que root")
	}
	aris := e.add("claude", "Aris Claude", "Aris")
	other := e.add("claude", "Autre Claude", "Autre")
	if err := os.WriteFile(filepath.Join(e.store.Root, "launcher.json"), []byte(`{"root_bypass_people":["aris"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, p := range []Profile{aris, other} {
		if _, err := Execute(e.store, p, "run", []string{"--permission-mode", "plan"}); err != nil {
			t.Fatal(err)
		}
	}
	la, lo := readLaunch(t, e.store, aris), readLaunch(t, e.store, other)
	if la["sandbox"] != "1" || !strings.HasPrefix(la["argv"], "--permission-mode bypassPermissions --permission-mode plan") {
		t.Fatalf("bypass attendu pour Aris : %v", la)
	}
	if lo["sandbox"] != "" || strings.Contains(lo["argv"], "bypassPermissions") {
		t.Fatalf("pas de bypass pour les autres : %v", lo)
	}
	// Logins never get it.
	if _, err := Execute(e.store, aris, "login", nil); err != nil {
		t.Fatal(err)
	}
	if l := readLaunch(t, e.store, aris); l["sandbox"] != "" || !strings.Contains(l["argv"], "auth login --claudeai") {
		t.Fatalf("connexion sans bypass : %v", l)
	}
}

func TestStatusNeverConfusesRegisteredAndConnected(t *testing.T) {
	e := setup(t)
	claude := e.add("claude", "Alice Claude", "Alice")
	codex := e.add("codex", "Alice Codex", "Alice")
	agy := e.add("agy", "Alice Agy", "Alice")
	for _, p := range []Profile{claude, codex, agy} {
		if got := e.store.Status(p); got != StatusNotLoggedIn {
			t.Fatalf("%s : un profil ajouté n'est pas connecté (%q)", p.Provider, got)
		}
	}
	e.connect(claude)
	e.connect(codex)
	if e.store.Status(claude) != StatusConnected || e.store.Status(codex) != StatusConnected {
		t.Fatal("état connecté non lu")
	}
	if got := e.store.ConnectedPeople("claude"); len(got) != 1 || got[0] != "Alice" {
		t.Fatalf("personnes connectées = %v", got)
	}
	if _, err := e.store.KnownPerson("alice", "agy"); err == nil || !strings.Contains(err.Error(), "Personne inconnue avec un compte agy. Personnes : aucune") {
		t.Fatalf("message = %v", err)
	}
}

func TestGitAuthorshipAndGitHubFollowThePerson(t *testing.T) {
	e := setup(t)
	p := e.add("claude", "Alice Claude", "Alice")
	env, warnings := Providers["claude"].Environment(e.store, filepath.Join(e.store.Root, p.ID), p, "run", []string{"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=core.x", "GIT_CONFIG_VALUE_0=y", "GH_TOKEN=leak"})
	if v, _ := env.Get("GIT_AUTHOR_NAME"); v != "" || len(warnings) == 0 || !strings.Contains(warnings[0], "commits bloqués") {
		t.Fatalf("sans identité, les commits sont bloqués : %q %v", v, warnings)
	}
	if v, _ := env.Get("GIT_CONFIG_COUNT"); v != "3" {
		t.Fatalf("la configuration existante est gardée : %s", v)
	}
	if _, ok := env.Get("GH_TOKEN"); ok {
		t.Fatal("un jeton GitHub hérité est retiré")
	}
	name, email, gh, key := "Alice Martin", "alice@example.com", "alice-m", "/keys/id ed"
	if _, err := e.store.SetGitIdentity("alice", &name, &email, &gh, &key); err != nil {
		t.Fatal(err)
	}
	old := githubToken
	githubToken = func(login string) string { return map[string]string{"alice-m": "gho_alice"}[login] }
	defer func() { githubToken = old }()
	env, warnings = Providers["claude"].Environment(e.store, filepath.Join(e.store.Root, p.ID), p, "run", nil)
	get := func(k string) string { v, _ := env.Get(k); return v }
	if get("GIT_AUTHOR_NAME") != "Alice Martin" || get("GIT_COMMITTER_EMAIL") != "alice@example.com" || get("GIT_CONFIG_VALUE_1") != "alice@example.com" {
		t.Fatal("identité Git non appliquée")
	}
	if get("GH_TOKEN") != "gho_alice" || get("GIT_SSH_COMMAND") != `ssh -i '/keys/id ed' -o IdentitiesOnly=yes` || len(warnings) != 0 {
		t.Fatalf("compte GitHub : %s %s %v", get("GH_TOKEN"), get("GIT_SSH_COMMAND"), warnings)
	}
	empty := ""
	if id, err := e.store.SetGitIdentity("Alice", nil, nil, &empty, nil); err != nil || id.GitHub != "" || id.SSHKey != "/keys/id ed" || id.Name != "Alice Martin" {
		t.Fatalf("retrait du compte GitHub seul : %+v %v", id, err)
	}
	bad := "pas une adresse"
	if _, err := e.store.SetGitIdentity("Alice", &name, &bad, nil, nil); err == nil {
		t.Fatal("adresse invalide refusée")
	}
	if _, err := e.store.SetGitIdentity("Bob", nil, nil, &gh, nil); err == nil {
		t.Fatal("nom et adresse requis pour une nouvelle identité")
	}
}

func TestConcurrentCreationPreservesAllProfiles(t *testing.T) {
	e := setup(t)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if _, err := e.store.Add("codex", fmt.Sprintf("Compte %02d", i), "", ""); err != nil {
				t.Error(err)
			}
		}(i)
	}
	wg.Wait()
	profiles, err := e.store.Profiles()
	if err != nil || len(profiles) != 20 {
		t.Fatalf("profils = %d, %v", len(profiles), err)
	}
}

func TestNamesRenameResolveAndOnePersonPerTool(t *testing.T) {
	e := setup(t)
	p := e.add("codex", "Alice / ../Codex", "Alice")
	dir, _ := e.store.Dir(p)
	if filepath.Base(dir) != p.ID {
		t.Fatal("le nom ne sert jamais de chemin")
	}
	if err := e.store.Rename(p.ID[:6], "Travail"); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.store.Resolve("Travail"); got.ID != p.ID {
		t.Fatal("renommer garde le même profil et sa configuration")
	}
	e.add("claude", "Travail", "")
	if _, err := e.store.Resolve("Travail"); err == nil {
		t.Fatal("un nom ambigu demande l'identifiant")
	}
	if _, err := e.store.Add("codex", "travail", "", ""); err == nil {
		t.Fatal("nom en double pour le même outil refusé")
	}
	if _, err := e.store.Add("codex", "Autre", "", "alice"); err == nil || !strings.Contains(err.Error(), "a déjà un compte codex") {
		t.Fatalf("une personne a un seul compte par outil : %v", err)
	}
	other := e.add("codex", "Bob", "")
	if _, err := e.store.Assign(other.ID, "ALICE"); err == nil {
		t.Fatal("assigner une personne déjà pourvue est refusé")
	}
	if _, err := ValidName(strings.Repeat("é", 81)); err == nil {
		t.Fatal("81 caractères refusés")
	}
	if _, err := ValidName("a\tb"); err == nil {
		t.Fatal("caractères de contrôle refusés")
	}
}

func TestProfileFilesStayCompatible(t *testing.T) {
	e := setup(t)
	p := e.add("agy", "Alice <Agy> & co", "Alice")
	dir, _ := e.store.Dir(p)
	path := filepath.Join(dir, "profile.json")
	// A field written by another tool survives an update.
	data, _ := os.ReadFile(path)
	data = bytes.Replace(data, []byte(`"person"`), []byte(`"futur": {"a": 1},
  "person"`), 1)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.SetAccount(p.ID, "alice@example.com"); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(path)
	want := fmt.Sprintf("{\n  \"id\": %q,\n  \"provider\": \"agy\",\n  \"name\": \"Alice <Agy> & co\",\n  \"account\": \"alice@example.com\",\n  \"person\": \"Alice\",\n  \"futur\": {\n    \"a\": 1\n  }\n}\n", p.ID)
	if string(got) != want {
		t.Fatalf("profile.json =\n%s\nattendu\n%s", got, want)
	}
	if err := os.WriteFile(filepath.Join(e.store.Root, "deadbeef", "profile.json"), nil, 0o600); err == nil {
		t.Fatal("dossier inattendu")
	}
}

func writeAgyToken(t *testing.T, s *Store, p Profile, body string) {
	t.Helper()
	dir, _ := s.Dir(p)
	if err := os.WriteFile(filepath.Join(dir, "config", "antigravity-oauth-token"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestAntigravityIdentitySurvivesTokenFormatChange(t *testing.T) {
	e := setup(t)
	p, _ := e.store.Add("agy", "Alice Agy", "alice@example.com", "Alice")
	claims := base64.RawURLEncoding.EncodeToString([]byte(`{"email":"alice@example.com"}`))
	writeAgyToken(t, e.store, p, `{"token":{"refresh_token":"r"},"id_token":"h.`+claims+`.s"}`)
	if got := e.store.Status(p); got != StatusConnected+" : alice@example.com" {
		t.Fatalf("ancien format : %q", got)
	}
	writeAgyToken(t, e.store, p, `{"token":{"refresh_token":"r"},"id_token_email":"bob@example.com"}`)
	if got := e.store.Status(p); !strings.HasPrefix(got, "compte différent : bob@example.com") || e.store.Connected(p) {
		t.Fatalf("une autre identité est refusée : %q", got)
	}
	dir, _ := e.store.Dir(p)
	if err := AgyRequireConnected(dir, p); err == nil || !strings.Contains(err.Error(), "ai login "+p.ID[:8]) {
		t.Fatalf("message : %v", err)
	}
	writeAgyToken(t, e.store, p, `{"token":{"refresh_token":""},"id_token_email":"alice@example.com"}`)
	if e.store.Status(p) != StatusNotLoggedIn {
		t.Fatal("sans jeton de renouvellement, le profil n'est pas connecté")
	}
	env, _ := Providers["agy"].Environment(e.store, dir, p, "run", []string{"AGY_ACCOUNT=x", "AGY_CLI_HIDE_ACCOUNT_INFO=1"})
	if _, ok := env.Get("AGY_ACCOUNT"); ok {
		t.Fatal("AGY_ACCOUNT est retiré")
	}
	if v, _ := env.Get("DBUS_SESSION_BUS_ADDRESS"); v != "unix:path="+filepath.Join(dir, "no-keyring") {
		t.Fatal("le trousseau système est désactivé")
	}
}

func TestAntigravityWorkerRefusesTheHostNamespace(t *testing.T) {
	e := setup(t)
	p, _ := e.store.Add("agy", "Alice Agy", "alice@example.com", "Alice")
	dir, _ := e.store.Dir(p)
	if _, err := agyWorker(dir, "run", filepath.Join(e.bin, "agy"), nil); err == nil || !strings.Contains(err.Error(), "espace de montage privé") {
		t.Fatalf("un lancement direct ne monte jamais sur le dossier de l'hôte : %v", err)
	}
}

func TestAntigravityRealNamespaceLaunchAndLogin(t *testing.T) {
	e := setup(t)
	if os.Geteuid() != 0 {
		t.Skip("espaces de montage réservés à root ici")
	}
	if _, err := exec.LookPath("unshare"); err != nil {
		t.Skip("unshare absent")
	}
	if err := exec.Command("unshare", "--mount", "true").Run(); err != nil {
		t.Skip("espaces de montage indisponibles")
	}
	exe, _ := os.Executable()
	selfPathOverride = exe
	defer func() { selfPathOverride = "" }()

	p, _ := e.store.Add("agy", "Alice Agy", "", "Alice")
	// Login records the address returned by OAuth; the fake CLI writes it.
	login := `#!/bin/sh
config="$HOME/.gemini/antigravity-cli"
printf '{"token":{"refresh_token":"r"},"id_token_email":"%s"}' "$FAKE_EMAIL" > "$config/antigravity-oauth-token"
`
	if err := os.WriteFile(filepath.Join(e.bin, "agy"), []byte(login), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_EMAIL", "alice@example.com")
	captureIO(t, "")
	if code, err := Execute(e.store, p, "login", nil); err != nil || code != 0 {
		t.Fatalf("connexion : %d %v", code, err)
	}
	got, _ := e.store.Resolve(p.ID)
	if got.Account != "alice@example.com" || !e.store.Connected(got) {
		t.Fatalf("adresse enregistrée : %+v %s", got, e.store.Status(got))
	}
	home := os.Getenv("HOME")
	if _, err := os.Stat(filepath.Join(home, ".gemini", "antigravity-cli", "antigravity-oauth-token")); err == nil {
		t.Fatal("le fichier global n'est jamais écrit")
	}
	// A cancelled login keeps the previous account.
	t.Setenv("FAKE_EMAIL", "")
	if err := os.WriteFile(filepath.Join(e.bin, "agy"), []byte("#!/bin/sh\nexit 3\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if code, _ := Execute(e.store, got, "login", nil); code == 0 {
		t.Fatal("connexion annulée signalée")
	}
	if again, _ := e.store.Resolve(p.ID); !e.store.Connected(again) {
		t.Fatal("le compte précédent est conservé")
	}
	// A run uses the profile's identity, inside its own namespace.
	if err := os.WriteFile(filepath.Join(e.bin, "agy"), []byte(fakeCLI), 0o755); err != nil {
		t.Fatal(err)
	}
	if code, err := Execute(e.store, got, "run", []string{"--flag"}); err != nil || code != 0 {
		t.Fatalf("lancement : %d %v", code, err)
	}
	if l := readLaunch(t, e.store, got); l["argv"] != "--flag" || l["agy_account"] != "" {
		t.Fatalf("lancement AGY : %v", l)
	}
}

func TestShimWithAIPersonAndWithoutSession(t *testing.T) {
	e := setup(t)
	alice := e.add("claude", "Alice Claude", "Alice")
	e.add("claude", "Bob Claude", "Bob")
	e.connect(alice)
	var gotPath string
	var gotArgv, gotEnv []string
	old := execProcess
	execProcess = func(path string, argv, env []string) error {
		gotPath, gotArgv, gotEnv = path, argv, env
		return nil
	}
	defer func() { execProcess = old }()
	oldInteractive := isInteractive
	isInteractive = func() bool { return false }
	defer func() { isInteractive = oldInteractive }()
	captureIO(t, "")

	t.Setenv("AI_PERSON", "alice")
	if err := Shim(e.store, "claude", []string{"-p", "bonjour"}); err != nil {
		t.Fatal(err)
	}
	if gotPath != filepath.Join(e.bin, "claude") || strings.Join(gotArgv[1:], " ") != "-p bonjour" {
		t.Fatalf("exec %s %v", gotPath, gotArgv)
	}
	envs := strings.Join(gotEnv, "\n")
	dir, _ := e.store.Dir(alice)
	if !strings.Contains(envs, "CLAUDE_CONFIG_DIR="+dir+"/config") || strings.Contains(envs, "AI_PERSON=") || strings.Contains(envs, "ANTHROPIC_API_KEY") {
		t.Fatalf("environnement du CLI :\n%s", envs)
	}
	t.Setenv("AI_PERSON", "Bob")
	if err := Shim(e.store, "claude", nil); err == nil || err.Error() != "Personne inconnue avec un compte claude. Personnes : Alice." {
		t.Fatalf("un compte non connecté est refusé : %v", err)
	}
	t.Setenv("AI_PERSON", "")
	if err := Shim(e.store, "claude", nil); err == nil || !strings.Contains(err.Error(), "Aucune personne pour ce lancement de claude. Dans tmux : ai use Alice | Bob.") {
		t.Fatalf("sans personne ni terminal : %v", err)
	}
}

func TestExecutableSkipsShims(t *testing.T) {
	e := setup(t)
	shims := filepath.Join(e.store.Root, "shims")
	os.MkdirAll(shims, 0o700)
	py := filepath.Join(t.TempDir(), "ai_accounts.py")
	os.WriteFile(py, []byte("#!/bin/sh\n"), 0o755)
	os.Symlink(py, filepath.Join(shims, "claude"))
	t.Setenv("PATH", shims+string(os.PathListSeparator)+e.bin)
	got, err := Providers["claude"].Executable()
	if err != nil || got != filepath.Join(e.bin, "claude") {
		t.Fatalf("binaire = %s %v", got, err)
	}
}

// testTmux starts a dedicated tmux server and points $TMUX at it.
func testTmux(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux absent")
	}
	dir, err := os.MkdirTemp("", "ait")
	if err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(dir, "s")
	t.Cleanup(func() {
		_ = exec.Command("tmux", "-S", socket, "kill-server").Run()
		os.RemoveAll(dir)
	})
	cmd := exec.Command("tmux", "-S", socket, "-f", "/dev/null", "new-session", "-d", "-s", "main", "-x", "120", "-y", "30")
	cmd.Env = append(os.Environ(), "TMUX=")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("tmux : %v %s", err, out)
	}
	return socket
}

func tmuxOut(t *testing.T, socket string, args ...string) string {
	t.Helper()
	out, err := exec.Command("tmux", append([]string{"-S", socket}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("tmux %v : %v %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func enterSession(t *testing.T, socket, session string) {
	t.Helper()
	pane := tmuxOut(t, socket, "display-message", "-p", "-t", session, "#{pane_id}")
	t.Setenv("TMUX", socket+",1,0")
	t.Setenv("TMUX_PANE", pane)
}

func TestSessionPersonPerCLIAndGroupedSessions(t *testing.T) {
	e := setup(t)
	socket := testTmux(t)
	enterSession(t, socket, "main")
	for _, cli := range []string{"claude", "codex"} {
		for _, person := range []string{"Aris", "Aris2"} {
			p := e.add(cli, person+" "+cli, person)
			e.connect(p)
		}
	}
	captureIO(t, "")
	if code := Main([]string{"--data-dir", e.store.Root, "use", "aris"}); code != 0 {
		t.Fatal("ai use")
	}
	s := CurrentSession("", "")
	if s.Person(e.store, "claude") != "Aris" || s.Person(e.store, "codex") != "Aris" {
		t.Fatal("la personne par défaut vaut pour chaque CLI où elle a un compte")
	}
	if code := Main([]string{"--data-dir", e.store.Root, "use", "Aris2", "--cli", "claude"}); code != 0 {
		t.Fatal("ai use --cli")
	}
	if s.Person(e.store, "claude") != "Aris2" || s.Person(e.store, "codex") != "Aris" || s.Person(e.store, "agy") != "" {
		t.Fatal("choisir pour Claude ne change jamais Codex ; pas d'AGY sans compte")
	}
	// A grouped client session sees the group's people.
	tmuxOut(t, socket, "new-session", "-d", "-t", "main", "-s", "client")
	enterSession(t, socket, "client")
	if CurrentSession("", "").Person(e.store, "claude") != "Aris2" {
		t.Fatal("les sessions groupées partagent la personne")
	}
	if err := syncSession(socket, tmuxOut(t, socket, "display-message", "-p", "-t", "client", "#{session_id}")); err != nil {
		t.Fatal(err)
	}
	if got := tmuxOut(t, socket, "show-options", "-v", "-t", "client", CLIOption("claude")); got != "Aris2" {
		t.Fatalf("le crochet recopie la personne : %q", got)
	}
	if code := Main([]string{"--data-dir", e.store.Root, "use", "--off"}); code != 0 {
		t.Fatal("ai use --off")
	}
	if CurrentSession("", "").Person(e.store, "claude") != "" {
		t.Fatal("--off efface les choix")
	}
}

func TestLaunchMenuDefaultsSwitchesAndConnects(t *testing.T) {
	e := setup(t)
	socket := testTmux(t)
	enterSession(t, socket, "main")
	aris := e.add("claude", "Aris Claude", "Aris")
	e.add("claude", "Nolwenn Claude", "Nolwenn") // not connected: never offered
	codex := e.add("codex", "Bob Codex", "Bob")
	e.connect(aris)
	e.connect(codex)
	var gotEnv []string
	old := execProcess
	execProcess = func(path string, argv, env []string) error { gotEnv = env; return nil }
	defer func() { execProcess = old }()
	oldInteractive := isInteractive
	isInteractive = func() bool { return true }
	defer func() { isInteractive = oldInteractive }()

	// Only Aris is offered and is the default: Enter launches him.
	_, errOut := captureIO(t, "\n")
	if err := Shim(e.store, "claude", nil); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(errOut.String(), "Nolwenn") || !strings.Contains(errOut.String(), "Aris  (Entrée)") {
		t.Fatalf("menu :\n%s", errOut.String())
	}
	dir, _ := e.store.Dir(aris)
	if !strings.Contains(strings.Join(gotEnv, "\n"), "CLAUDE_CONFIG_DIR="+dir+"/config") {
		t.Fatal("le compte choisi est lancé")
	}
	if got := tmuxOut(t, socket, "show-options", "-v", "-t", "main", CLIOption("claude")); got != "Aris" {
		t.Fatalf("le choix est retenu pour la session : %q", got)
	}
	if v := tmuxOut(t, socket, "show-options", "-t", "main"); strings.Contains(v, CLIOption("codex")) {
		t.Fatal("le choix pour Claude ne touche pas Codex")
	}
	// New connection for Bob on Claude; the fake CLI connects on login.
	t.Setenv("FAKE_CONNECT_ON_LOGIN", "1")
	captureIO(t, "2\n2\n")
	if err := Shim(e.store, "claude", nil); err != nil {
		t.Fatal(err)
	}
	bob, ok := e.store.ForPerson("claude", "Bob", nil)
	if !ok || bob.Name != "Bob Claude" || !e.store.Connected(bob) {
		t.Fatalf("nouvelle connexion : %+v", bob)
	}
	// An aborted first login leaves no ghost profile.
	t.Setenv("FAKE_CONNECT_ON_LOGIN", "")
	t.Setenv("FAKE_EXIT", "1")
	captureIO(t, "3\n3\nCoralie\n")
	if err := Shim(e.store, "claude", nil); err == nil {
		t.Fatal("connexion interrompue signalée")
	}
	if _, ok := e.store.ForPerson("claude", "Coralie", nil); ok {
		t.Fatal("aucun profil fantôme après un échec")
	}
}

func TestLaunchOpensATmuxWindowAtTheCurrentDirectory(t *testing.T) {
	e := setup(t)
	socket := testTmux(t)
	enterSession(t, socket, "main")
	exe, _ := os.Executable()
	selfPathOverride = exe
	defer func() { selfPathOverride = "" }()
	p := e.add("codex", "Alice Codex", "Alice")
	project := t.TempDir()
	wd, _ := os.Getwd()
	os.Chdir(project)
	defer os.Chdir(wd)
	out, _ := captureIO(t, "")
	if code, err := Launch(e.store, p, "run", false, []string{"--model", "m"}); err != nil || code != 0 {
		t.Fatalf("lancement : %d %v", code, err)
	}
	if !strings.Contains(out.String(), "Fenêtre tmux ouverte : codex-Alice-Codex-"+p.ID[:6]) {
		t.Fatalf("sortie : %s", out.String())
	}
	deadline := time.Now().Add(10 * time.Second)
	dir, _ := e.store.Dir(p)
	// The window writes launch.json while we poll: wait for a complete file.
	for time.Now().Before(deadline) {
		var done map[string]string
		if data, err := os.ReadFile(filepath.Join(dir, "config", "launch.json")); err == nil && json.Unmarshal(data, &done) == nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	l := readLaunch(t, e.store, p)
	real, _ := filepath.EvalSymlinks(project)
	if l["cwd"] != project && l["cwd"] != real {
		t.Fatalf("dossier courant : %v", l)
	}
	if !strings.HasSuffix(l["argv"], "--model m") {
		t.Fatalf("arguments : %v", l)
	}
}

func TestCommandLineParsingAndJSONList(t *testing.T) {
	e := setup(t)
	p := e.add("claude", "Alice Claude", "Alice")
	e.connect(p)
	out, errOut := captureIO(t, "")
	if code := Main([]string{"--data-dir", e.store.Root, "list", "--check", "--json"}); code != 0 {
		t.Fatalf("list : %s", errOut.String())
	}
	var listed []ListedProfile
	if err := json.Unmarshal(out.Bytes(), &listed); err != nil || len(listed) != 1 || listed[0].Connected == nil || !*listed[0].Connected || listed[0].Person != "Alice" {
		t.Fatalf("liste JSON : %s", out.String())
	}
	_, errOut = captureIO(t, "")
	if code := Main([]string{"--data-dir", e.store.Root, "rename", "x", "--", "y"}); code != 2 || !strings.Contains(errOut.String(), "réservés à run") {
		t.Fatalf("arguments après -- hors run : %d %s", code, errOut.String())
	}
	_, errOut = captureIO(t, "")
	if code := Main([]string{"--data-dir", e.store.Root, "list", "--inconnue"}); code != 2 || !strings.Contains(errOut.String(), "Option inconnue") {
		t.Fatalf("option inconnue : %d", code)
	}
	_, errOut = captureIO(t, "")
	if code := Main([]string{"--data-dir", e.store.Root, "add", "gemini", "x"}); code != 2 {
		t.Fatalf("outil inconnu : %d %s", code, errOut.String())
	}
	out, _ = captureIO(t, "")
	if code := Main([]string{"--data-dir", e.store.Root, "add", "codex", "Bob Codex", "--person=Bob", "--no-login"}); code != 0 || !strings.Contains(out.String(), "Profil ajouté : Bob Codex") {
		t.Fatalf("ajout : %s", out.String())
	}
	out, _ = captureIO(t, "")
	if code := Main([]string{"--data-dir", e.store.Root, "git-identity", "bob", "--name", "Bob B", "--email", "bob@example.com"}); code != 0 || !strings.Contains(out.String(), "Bob\n  Git : Bob B <bob@example.com>") {
		t.Fatalf("identité : %s", out.String())
	}
	if code, ok := DispatchArgv0([]string{"/usr/local/bin/tmuxatlas", "server"}); ok || code != 0 {
		t.Fatal("seuls claude, codex, agy et ai sont interceptés")
	}
}

func TestStatusCacheReusesAndInvalidates(t *testing.T) {
	e := setup(t)
	p := e.add("claude", "Alice Claude", "Alice")
	calls := 0
	cache := NewStatusCache(e.store.Root, time.Hour)
	cache.Check = func(s *Store, p Profile) string { calls++; return s.Status(p) }
	if st, ok, _ := cache.Lookup("claude", "alice", false); !ok || st.Connected {
		t.Fatalf("état initial : %+v", st)
	}
	e.connect(p)
	cache.Lookup("claude", "Alice", false)
	if calls != 1 {
		t.Fatalf("le cache évite de relancer le CLI : %d", calls)
	}
	cache.Invalidate(p.ID)
	if st, _, _ := cache.Lookup("claude", "Alice", false); !st.Connected || calls != 2 {
		t.Fatalf("après invalidation : %+v %d", st, calls)
	}
}
