package secrets

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// fakeGH plays gh with an accounts file, one login per line, as hosts.yml
// keeps them: `api user` answers the token's account (GH_TOKEN) or else the
// active one, `auth login` adds octocat, and `auth logout` without --user
// fails, as the real gh does once two accounts are known.
const fakeGH = `A="$FAKE_GH_ACCOUNTS"
case "$1 $2" in
  "api user")
    if [ -n "$GH_TOKEN" ]; then [ "$GH_TOKEN" = "bad-token" ] && exit 1; echo octocat; else /usr/bin/head -n 1 "$A"; fi ;;
  "auth login") echo octocat >> "$A" ;;
  "auth logout")
    case "$*" in
      *--user*) u=${*##*--user }; /usr/bin/grep -vx -- "$u" "$A" > "$A.new"; /usr/bin/mv "$A.new" "$A" ;;
      *) echo "multiple accounts: specify --user" >&2; exit 1 ;;
    esac ;;
esac
exit 0`

type ghEnv struct {
	calls, accounts string
}

// fakeTools puts stand-ins for ssh-agent, ssh-add, gh, systemctl and
// systemd-run first in PATH. Each one appends its arguments to calls.log;
// systemd-run exits with timerCode. gh already knows the account "other".
func fakeTools(t *testing.T, timerCode int) ghEnv {
	t.Helper()
	bin := t.TempDir()
	env := ghEnv{calls: filepath.Join(t.TempDir(), "calls.log"), accounts: filepath.Join(t.TempDir(), "accounts")}
	script := func(name, body string) {
		content := "#!/bin/sh\necho \"" + name + " $*\" >> " + env.calls + "\n/usr/bin/cat > /dev/null\n" + body + "\n"
		if err := os.WriteFile(filepath.Join(bin, name), []byte(content), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// ssh-add -l answers 1: an agent is there, with no key.
	script("ssh-add", `[ "$1" = "-l" ] && exit 1; exit 0`)
	script("ssh-agent", "exit 0")
	script("gh", fakeGH)
	script("systemctl", "exit 0")
	script("systemd-run", "echo 'Failed to connect to bus' >&2; exit "+strconv.Itoa(timerCode))
	if err := os.WriteFile(env.accounts, []byte("other\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	t.Setenv("FAKE_GH_ACCOUNTS", env.accounts)
	t.Setenv("GH_TOKEN", "")
	runtime := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", runtime)
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	// The dedicated agent's socket exists, as ssh-agent would leave it.
	if err := os.WriteFile(filepath.Join(runtime, "tmuxatlas-github-agent.sock"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	return env
}

func read(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(raw)
}

func TestGitHubOpenUndoesItselfWhenTheClosingCannotBeProgrammed(t *testing.T) {
	env := fakeTools(t, 1)
	const token = "test-token-not-a-real-one"
	err := openGitHubAccess("-----BEGIN OPENSSH PRIVATE KEY-----\ntest\n-----END OPENSSH PRIVATE KEY-----", token, time.Hour)
	if err == nil {
		t.Fatal("success reported although no closing was programmed")
	}
	if !strings.Contains(err.Error(), "systemd-run") || !strings.Contains(err.Error(), "l’accès reste fermé") || strings.Contains(err.Error(), token) {
		t.Errorf("error: %v", err)
	}
	calls := read(t, env.calls)
	for _, want := range []string{"gh api user", "gh auth login --hostname github.com", "systemd-run --user", "ssh-add -D", "gh auth logout --hostname github.com --user octocat"} {
		if !strings.Contains(calls, want) {
			t.Errorf("missing call %q in:\n%s", want, calls)
		}
	}
	if strings.Index(calls, "gh api user") > strings.Index(calls, "gh auth login") {
		t.Errorf("the account was asked after the token was stored:\n%s", calls)
	}
	// The token of this opening is gone; the other account is intact.
	if got := read(t, env.accounts); got != "other\n" {
		t.Errorf("gh accounts after the undo: %q", got)
	}
}

// The account is asked before gh stores the token: when it cannot be known,
// gh is never logged in nor out, and only the key leaves the agent.
func TestGitHubOpenStoresNothingWhenTheAccountIsUnknown(t *testing.T) {
	env := fakeTools(t, 0)
	err := openGitHubAccess("key", "bad-token", time.Hour)
	if err == nil || !strings.Contains(err.Error(), "compte GitHub du token introuvable") {
		t.Fatalf("error: %v", err)
	}
	calls := read(t, env.calls)
	if strings.Contains(calls, "gh auth") || strings.Contains(calls, "systemd-run") || !strings.Contains(calls, "ssh-add -D") {
		t.Errorf("calls:\n%s", calls)
	}
	if got := read(t, env.accounts); got != "other\n" {
		t.Errorf("gh accounts: %q", got)
	}
}

func TestGitHubOpenKeepsTheAccessWhenTheClosingIsProgrammed(t *testing.T) {
	env := fakeTools(t, 0)
	if err := openGitHubAccess("key", "token", time.Hour); err != nil {
		t.Fatal(err)
	}
	calls := read(t, env.calls)
	if strings.Contains(calls, "ssh-add -D") || strings.Contains(calls, "gh auth logout") || !strings.Contains(calls, "--on-active=3600s") {
		t.Errorf("calls:\n%s", calls)
	}
	if got := read(t, env.accounts); got != "other\noctocat\n" {
		t.Errorf("gh accounts: %q", got)
	}
	// The closing then logs out this account only.
	if err := githubClose(nil, nil); err != nil {
		t.Fatal(err)
	}
	if got := read(t, env.accounts); got != "other\n" {
		t.Errorf("gh accounts after the closing: %q", got)
	}
}

// With no opening recorded, the closing never logs out whichever account gh
// has active.
func TestGitHubCloseWithoutAnOpeningLeavesGHAlone(t *testing.T) {
	env := fakeTools(t, 0)
	if err := githubClose(nil, nil); err != nil {
		t.Fatal(err)
	}
	if calls := read(t, env.calls); strings.Contains(calls, "gh auth logout") {
		t.Errorf("calls:\n%s", calls)
	}
	if got := read(t, env.accounts); got != "other\n" {
		t.Errorf("gh accounts: %q", got)
	}
}
