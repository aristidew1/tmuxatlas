package secrets

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/urfave/cli/v3"
	"golang.org/x/term"

	"github.com/LosFurina/tmuxatlas/pkg/paths"
)

// The GitHub access lives in the vault application "github": GH_TOKEN (the
// gh token) and SSH_PRIVATE_KEY (the account key). `github-open` asks the
// passphrase in the terminal, decrypts both in this process, loads the key in
// a dedicated ssh-agent with a lifetime and logs gh in; a systemd timer runs
// `github-close` at the end, which empties the agent and logs gh out. Outside
// that window neither the key nor the token is on disk.
const (
	githubApp      = "github"
	githubCloseJob = "tmuxatlas-github-close"
)

// githubAgentSocket is the ssh-agent socket that ~/.ssh/config names in
// IdentityAgent for github.com.
func githubAgentSocket() string {
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if dir == "" {
		dir = filepath.Join("/run/user", strconv.Itoa(os.Getuid()))
	}
	return filepath.Join(dir, "tmuxatlas-github-agent.sock")
}

// githubStateFile keeps the gh account name, not a secret, for the logout.
func githubStateFile() (string, error) {
	dir, err := paths.DataDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "github-access.json"), nil
}

func agentCommand(sock string, args ...string) *exec.Cmd {
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Env = append(os.Environ(), "SSH_AUTH_SOCK="+sock)
	return cmd
}

// ensureAgent starts the dedicated agent unless one answers on sock.
func ensureAgent(sock string) error {
	err := agentCommand(sock, "ssh-add", "-l").Run()
	var exit *exec.ExitError
	// 0: keys listed, 1: no key; both mean an agent answers.
	if err == nil || (errors.As(err, &exit) && exit.ExitCode() == 1) {
		return nil
	}
	_ = os.Remove(sock)
	if out, err := exec.Command("ssh-agent", "-a", sock).CombinedOutput(); err != nil {
		return fmt.Errorf("ssh-agent : %v : %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func readPassphrase() (string, error) {
	tty, err := os.Open("/dev/tty")
	if err != nil {
		return "", errors.New("lancez cette commande dans un terminal : la phrase de passe se tape au clavier")
	}
	defer tty.Close()
	fmt.Fprint(os.Stderr, "Phrase de passe du coffre : ")
	raw, err := term.ReadPassword(int(tty.Fd()))
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func githubOpen(_ context.Context, c *cli.Command) error {
	duration := c.Duration("duree")
	if duration < time.Minute || duration > 12*time.Hour {
		return errors.New("durée entre 1 min et 12 h")
	}
	vault, err := openVault()
	if err != nil {
		return err
	}
	passphrase, err := readPassphrase()
	if err != nil {
		return err
	}
	who := actor()
	session := "cli-github-" + strconv.Itoa(os.Getpid())
	if _, err := vault.Unlock(who, session, passphrase, nil); err != nil {
		return err
	}
	key, keyErr := vault.Reveal(who, session, githubApp, "SSH_PRIVATE_KEY")
	token, tokenErr := vault.Reveal(who, session, githubApp, "GH_TOKEN")
	vault.Lock(who)
	if keyErr != nil {
		return fmt.Errorf("SSH_PRIVATE_KEY : %w", keyErr)
	}
	if tokenErr != nil {
		return fmt.Errorf("GH_TOKEN : %w", tokenErr)
	}
	return openGitHubAccess(key, token, duration)
}

// openGitHubAccess loads the key in the dedicated agent, logs gh in and
// programs the closing. If any step after the key is loaded fails, what this
// opening loaded is removed again and the error says so: the access is never
// left open without its closing, nor announced as open.
func openGitHubAccess(key, token string, duration time.Duration) error {
	if !strings.HasSuffix(key, "\n") {
		key += "\n"
	}
	sock := githubAgentSocket()
	if err := ensureAgent(sock); err != nil {
		return err
	}
	seconds := strconv.Itoa(int(duration / time.Second))
	add := agentCommand(sock, "ssh-add", "-q", "-t", seconds, "-")
	add.Stdin = strings.NewReader(key)
	if out, err := add.CombinedOutput(); err != nil {
		return fmt.Errorf("ssh-add : %v : %s", err, strings.TrimSpace(string(out)))
	}
	// Before gh stores the token only the key is to remove: the gh account
	// of an earlier opening, still named in the state file, stays logged in.
	undoKey := func(cause error) error {
		if problem := emptyGitHubAgent(); problem != "" {
			return fmt.Errorf("%v ; clé NON retirée de l’agent, lancez « tmuxatlas secrets github-close » : %s", cause, problem)
		}
		return fmt.Errorf("%v ; la clé chargée a été retirée, l’accès reste fermé", cause)
	}
	undo := func(cause error) error {
		if problems := closeGitHubAccess(); len(problems) > 0 {
			return fmt.Errorf("%v ; accès NON refermé, lancez « tmuxatlas secrets github-close » : %s", cause, strings.Join(problems, " ; "))
		}
		return fmt.Errorf("%v ; la clé et le token chargés ont été retirés, l’accès reste fermé", cause)
	}

	// The account of the token is known before gh stores anything: asked with
	// the token in the environment of that one call, never written. The
	// closing, and the undoing of a failed opening, log out exactly this
	// account, so another account gh knows is never touched.
	who := exec.Command("gh", "api", "user", "-q", ".login")
	who.Env = append(os.Environ(), "GH_TOKEN="+strings.TrimSpace(token))
	out, err := who.Output()
	account := strings.TrimSpace(string(out))
	if err != nil || account == "" || strings.ContainsAny(account, " \t\r\n") {
		return undoKey(fmt.Errorf("compte GitHub du token introuvable (gh api user : %v), le token n’a pas été enregistré", err))
	}
	state, err := githubStateFile()
	if err == nil {
		err = os.WriteFile(state, []byte(account+"\n"), 0o600)
	}
	if err != nil {
		return undoKey(fmt.Errorf("état de l’accès impossible à écrire, le token n’a pas été enregistré : %v", err))
	}

	login := exec.Command("gh", "auth", "login", "--hostname", "github.com", "--git-protocol", "ssh", "--insecure-storage", "--with-token")
	login.Stdin = strings.NewReader(strings.TrimSpace(token) + "\n")
	if out, err := login.CombinedOutput(); err != nil {
		return undo(fmt.Errorf("gh auth login : %v : %s", err, strings.TrimSpace(string(out))))
	}

	// The closing timer replaces any earlier one.
	_ = exec.Command("systemctl", "--user", "stop", githubCloseJob+".timer").Run()
	_ = exec.Command("systemctl", "--user", "reset-failed", githubCloseJob+".timer", githubCloseJob+".service").Run()
	self, err := os.Executable()
	if err != nil {
		return undo(fmt.Errorf("fermeture automatique impossible à programmer : %v", err))
	}
	timer := exec.Command("systemd-run", "--user", "--quiet", "--collect", "--unit", githubCloseJob,
		"--on-active="+seconds+"s", self, "secrets", "github-close")
	if out, err := timer.CombinedOutput(); err != nil {
		return undo(fmt.Errorf("fermeture automatique impossible à programmer (systemd-run : %v : %s)", err, strings.TrimSpace(string(out))))
	}
	fmt.Printf("Accès GitHub ouvert jusqu’à %s (clé SSH dans l’agent, gh connecté).\n", time.Now().Add(duration).Format("15:04"))
	return nil
}

// emptyGitHubAgent removes every key of the dedicated agent; it returns what
// went wrong, or "".
func emptyGitHubAgent() string {
	sock := githubAgentSocket()
	if _, err := os.Stat(sock); err != nil {
		return ""
	}
	if out, err := agentCommand(sock, "ssh-add", "-D").CombinedOutput(); err != nil && !bytes.Contains(out, []byte("Could not open")) {
		return "ssh-add -D : " + strings.TrimSpace(string(out))
	}
	return ""
}

// closeGitHubAccess empties the dedicated agent, logs out the gh account the
// opening recorded, and only that one, and stops the closing timer. It
// returns what could not be undone.
func closeGitHubAccess() []string {
	var problems []string
	if problem := emptyGitHubAgent(); problem != "" {
		problems = append(problems, problem)
	}
	account := ""
	state, stateErr := githubStateFile()
	if stateErr == nil {
		if raw, err := os.ReadFile(state); err == nil {
			account = strings.TrimSpace(string(raw))
		}
	}
	// Without a recorded account, no token of an opening is known: logging
	// out whichever account gh has active could close someone else's.
	if account != "" {
		out, err := exec.Command("gh", "auth", "logout", "--hostname", "github.com", "--user", account).CombinedOutput()
		if err != nil && !bytes.Contains(bytes.ToLower(out), []byte("not logged")) {
			problems = append(problems, "gh auth logout : "+strings.TrimSpace(string(out)))
		} else {
			_ = os.Remove(state)
		}
	}
	_ = exec.Command("systemctl", "--user", "stop", githubCloseJob+".timer").Run()
	return problems
}

func githubClose(context.Context, *cli.Command) error {
	if problems := closeGitHubAccess(); len(problems) > 0 {
		return errors.New(strings.Join(problems, " ; "))
	}
	fmt.Println("Accès GitHub fermé.")
	return nil
}

func githubCommands() []*cli.Command {
	return []*cli.Command{
		{
			Name:   "github-open",
			Usage:  "Ouvrir l’accès GitHub pour un temps : demande la phrase de passe, charge la clé SSH et le token gh du coffre (application github)",
			Flags:  []cli.Flag{&cli.DurationFlag{Name: "duree", Value: time.Hour, Usage: "durée de l’accès (1 min à 12 h)"}},
			Action: githubOpen,
		},
		{Name: "github-close", Usage: "Fermer l’accès GitHub tout de suite", Action: githubClose},
	}
}
