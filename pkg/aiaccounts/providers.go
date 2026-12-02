package aiaccounts

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Provider selects a CLI's environment and commands; it never copies credentials.
type Provider struct {
	Name           string
	ConfigVariable string
	CredentialVars []string
	LoginArgs      []string
	StatusArgs     []string // nil: no local status command
	Prefix         []string
}

// Providers by CLI name.
var Providers = map[string]Provider{
	"codex": {
		Name: "codex", ConfigVariable: "CODEX_HOME",
		CredentialVars: []string{"OPENAI_API_KEY", "CODEX_API_KEY", "CODEX_ACCESS_TOKEN"},
		LoginArgs:      []string{"login", "--device-auth"},
		StatusArgs:     []string{"login", "status"},
		Prefix:         []string{"-c", `cli_auth_credentials_store="file"`},
	},
	"claude": {
		Name: "claude", ConfigVariable: "CLAUDE_CONFIG_DIR",
		CredentialVars: []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN",
			"ANTHROPIC_PROFILE", "ANTHROPIC_FEDERATION_RULE_ID", "ANTHROPIC_ORGANIZATION_ID",
			"CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY"},
		LoginArgs:  []string{"auth", "login", "--claudeai"},
		StatusArgs: []string{"auth", "status", "--json"},
	},
	"agy": {
		Name: "agy",
		CredentialVars: []string{"GEMINI_API_KEY", "GOOGLE_API_KEY", "AGY_ADC_AUTH",
			"GOOGLE_APPLICATION_CREDENTIALS", "AGY_LLM_GATEWAY_API_KEY",
			"AGY_CDE_ENTERPRISE_AUTHS", "AGY_CDE_SEAMLESS_AUTH", "AGY_CLI_CDE_AUTH_ACTION"},
	},
}

// ValidProvider reports whether name is a supported CLI.
func ValidProvider(name string) bool {
	_, ok := Providers[name]
	return ok
}

// Env is an ordered environment that can be edited by key.
type Env struct{ list []string }

func NewEnv(base []string) *Env { return &Env{list: append([]string(nil), base...)} }

func (e *Env) Get(key string) (string, bool) {
	for _, kv := range e.list {
		if k, v, ok := strings.Cut(kv, "="); ok && k == key {
			return v, true
		}
	}
	return "", false
}

func (e *Env) Set(key, value string) {
	for i, kv := range e.list {
		if k, _, ok := strings.Cut(kv, "="); ok && k == key {
			e.list[i] = key + "=" + value
			return
		}
	}
	e.list = append(e.list, key+"="+value)
}

func (e *Env) Unset(key string) {
	out := e.list[:0]
	for _, kv := range e.list {
		if k, _, ok := strings.Cut(kv, "="); ok && k == key {
			continue
		}
		out = append(out, kv)
	}
	e.list = out
}

func (e *Env) List() []string { return append([]string(nil), e.list...) }

// selfPathOverride replaces the launcher path in tests.
var selfPathOverride string

// selfPath is the running launcher, so its shims are never taken for the CLI.
func selfPath() string {
	if selfPathOverride != "" {
		return selfPathOverride
	}
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		return resolved
	}
	return exe
}

// isLauncher is true for this binary, any TmuxAtlas binary and the former
// Python launcher.
func isLauncher(resolved string) bool {
	base := filepath.Base(resolved)
	return resolved == selfPath() || base == "ai_accounts.py" || base == "tmuxatlas"
}

// inShimsDir is true for the launcher's own shims, whatever they point to.
func inShimsDir(candidate string) bool {
	root := DefaultRoot()
	return root != "" && filepath.Clean(filepath.Dir(candidate)) == filepath.Join(root, "shims")
}

// Executable finds the real CLI on PATH, skipping the launcher's shims. The
// symlink path is kept: resolving Codex's standalone symlink changes argv[0].
func (p Provider) Executable() (string, error) {
	path := os.Getenv("PATH")
	if path == "" {
		path = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"
	}
	for _, dir := range filepath.SplitList(path) {
		if dir == "" {
			continue
		}
		candidate := filepath.Join(dir, p.Name)
		info, err := os.Stat(candidate)
		if err != nil || info.IsDir() || info.Mode()&0o111 == 0 {
			continue
		}
		resolved, err := filepath.EvalSymlinks(candidate)
		if err != nil || isLauncher(resolved) || inShimsDir(candidate) {
			continue
		}
		abs, err := filepath.Abs(candidate)
		if err != nil {
			continue
		}
		return abs, nil
	}
	return "", userErr("CLI introuvable : %s. Installez-le d'abord.", p.Name)
}

// rootBypass: on this machine some people run Claude as root with
// bypassPermissions; the list lives in <data-dir>/launcher.json.
func (p Provider) rootBypass(s *Store, action string, profile *Profile) bool {
	if p.Name != "claude" || action != "run" || os.Geteuid() != 0 || profile == nil || profile.Person == "" {
		return false
	}
	for _, person := range s.Settings().RootBypassPeople {
		if Fold(person) == Fold(profile.Person) {
			return true
		}
	}
	return false
}

// Environment for one action ("run", "login" or "status") of a profile.
func (p Provider) Environment(s *Store, dir string, profile Profile, action string, base []string) (*Env, []string) {
	env := NewEnv(base)
	var warnings []string
	if action == "run" {
		warnings = ApplyGitIdentity(env, s, profile)
	}
	for _, v := range p.CredentialVars {
		env.Unset(v)
	}
	if p.ConfigVariable != "" {
		env.Set(p.ConfigVariable, filepath.Join(dir, "config"))
	}
	if p.rootBypass(s, action, &profile) {
		// Only skips Claude's root guard; it does not create an OS sandbox.
		env.Set("IS_SANDBOX", "1")
	}
	if p.Name == "agy" {
		env.Unset("AGY_ACCOUNT")
		// No silent reuse of the OS keyring: AGY falls back to its OAuth file.
		env.Set("DBUS_SESSION_BUS_ADDRESS", "unix:path="+filepath.Join(dir, "no-keyring"))
		env.Set("AGY_CLI_DISABLE_AUTO_UPDATE", "1")
		env.Unset("AGY_CLI_HIDE_ACCOUNT_INFO")
	}
	return env, warnings
}

// Command for an action; extra user arguments are appended by the caller.
func (p Provider) Command(s *Store, action, dir string, profile *Profile) ([]string, error) {
	var args []string
	switch action {
	case "login":
		args = p.LoginArgs
	case "status":
		args = p.StatusArgs
	}
	if p.rootBypass(s, action, profile) {
		// User arguments come after, so --permission-mode can still be chosen.
		args = []string{"--permission-mode", "bypassPermissions"}
	}
	exe, err := p.Executable()
	if err != nil {
		return nil, err
	}
	if p.Name == "agy" {
		if dir == "" {
			return nil, userErr("AGY exige un profil isolé.")
		}
		return agyCommand(dir, action, exe)
	}
	out := []string{exe}
	out = append(out, p.Prefix...)
	return append(out, args...), nil
}

// Status texts, identical to the former launcher.
const (
	StatusConnected   = "connecté (état local)"
	StatusNotLoggedIn = "non connecté"
	StatusUnknown     = "état indisponible"
	StatusPlugins     = "à vérifier dans /plugins"
)

// Status asks the CLI for its local login state; no paid request is sent.
func (p Provider) Status(s *Store, dir string, profile Profile) string {
	if p.Name == "agy" {
		return AgyStatus(dir, profile)
	}
	if p.StatusArgs == nil {
		return StatusPlugins
	}
	cmdline, err := p.Command(s, "status", dir, &profile)
	if err != nil {
		return StatusUnknown
	}
	env, _ := p.Environment(s, dir, profile, "status", os.Environ())
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, cmdline[0], cmdline[1:]...)
	cmd.Env = env.List()
	var stdout, stderr strings.Builder
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	runErr := cmd.Run()
	if ctx.Err() != nil {
		return StatusUnknown
	}
	code := 0
	if runErr != nil {
		var exitErr *exec.ExitError
		if ok := asExitError(runErr, &exitErr); !ok {
			return StatusUnknown
		}
		code = exitErr.ExitCode()
	}
	if p.Name == "claude" {
		var state struct {
			LoggedIn *bool `json:"loggedIn"`
		}
		if json.Unmarshal([]byte(stdout.String()), &state) != nil || state.LoggedIn == nil {
			return StatusUnknown
		}
		if *state.LoggedIn && code == 0 {
			return StatusConnected
		}
		if !*state.LoggedIn {
			return StatusNotLoggedIn
		}
		return StatusUnknown
	}
	message := strings.ToLower(stdout.String() + stderr.String())
	if code == 0 && strings.Contains(message, "logged in") {
		return StatusConnected
	}
	if strings.Contains(message, "not logged in") {
		return StatusNotLoggedIn
	}
	return StatusUnknown
}

// IsConnected is true unless the CLI says "non connecté" (or a different
// Antigravity account), exactly like the launch menu.
func IsConnected(status string) bool {
	return !strings.HasPrefix(status, StatusNotLoggedIn) && !strings.HasPrefix(status, "compte différent")
}

func asExitError(err error, target **exec.ExitError) bool {
	e, ok := err.(*exec.ExitError)
	if ok {
		*target = e
	}
	return ok
}
