package aiaccounts

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
)

// Antigravity has no working config-directory flag: each profile's config is
// bind-mounted over the fixed data path in a private mount namespace. The
// global token file is never replaced, even temporarily.

const agyToken = "antigravity-oauth-token"

// AgyIdentity reads the Google address of a profile; token validity and
// refresh stay with the CLI.
func AgyIdentity(dir string) string {
	data, err := os.ReadFile(filepath.Join(dir, "config", agyToken))
	if err != nil {
		return ""
	}
	var value struct {
		Token struct {
			RefreshToken string `json:"refresh_token"`
		} `json:"token"`
		IDTokenEmail string `json:"id_token_email"`
		IDToken      string `json:"id_token"`
	}
	if json.Unmarshal(data, &value) != nil || value.Token.RefreshToken == "" {
		return ""
	}
	email := value.IDTokenEmail
	if email == "" && value.IDToken != "" {
		// Older credentials keep the original JWT.
		parts := strings.Split(value.IDToken, ".")
		if len(parts) > 1 {
			payload, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
			if err == nil {
				var claims struct {
					Email string `json:"email"`
				}
				if json.Unmarshal(payload, &claims) == nil {
					email = claims.Email
				}
			}
		}
	}
	if !strings.Contains(email, "@") || strings.IndexFunc(email, func(r rune) bool { return r <= 32 }) >= 0 {
		return ""
	}
	return email
}

// AgyStatus compares the local identity with the recorded address.
func AgyStatus(dir string, profile Profile) string {
	email := AgyIdentity(dir)
	if email == "" {
		return StatusNotLoggedIn
	}
	if Fold(email) != Fold(profile.Account) {
		return fmt.Sprintf("compte différent : %s (lancement refusé)", email)
	}
	return fmt.Sprintf("%s : %s", StatusConnected, email)
}

// AgyRequireConnected refuses to launch with a missing or different identity.
func AgyRequireConnected(dir string, profile Profile) error {
	email := AgyIdentity(dir)
	if email == "" || Fold(email) != Fold(profile.Account) {
		short := profile.ID
		if len(short) > 8 {
			short = short[:8]
		}
		return userErr("%s : %s. Reconnectez ce profil : ai login %s --foreground.", profile.Name, AgyStatus(dir, profile), short)
	}
	return nil
}

// AgyRun is the command line and environment that run the real AGY CLI on a
// connected profile, isolated in its own mount namespace. Arguments for AGY
// go after it. Atlas uses it for read-only helpers (models, quota screen).
func (s *Store) AgyRun(dir string, p Profile) ([]string, []string, error) {
	if err := AgyRequireConnected(dir, p); err != nil {
		return nil, nil, err
	}
	provider := Providers["agy"]
	exe, err := provider.Executable()
	if err != nil {
		return nil, nil, err
	}
	cmdline, err := agyCommand(dir, "run", exe)
	if err != nil {
		return nil, nil, err
	}
	env, _ := provider.Environment(s, dir, p, "status", os.Environ())
	return cmdline, env.List(), nil
}

func agyCommand(dir, action, binary string) ([]string, error) {
	unshare, err1 := exec.LookPath("unshare")
	_, err2 := exec.LookPath("mount")
	if err1 != nil || err2 != nil {
		return nil, userErr("AGY nécessite unshare et mount (util-linux) pour isoler ses comptes.")
	}
	self := selfPath()
	if self == "" {
		return nil, userErr("Lanceur introuvable.")
	}
	// CLI arguments follow "--", so they never reach the launcher's parser.
	return []string{unshare, "--mount", "--propagation", "private", self, "ai", "_agy", dir, action, binary, "--"}, nil
}

// agyWorker runs inside the private mount namespace created by unshare.
func agyWorker(dir, action, binary string, extra []string) (int, error) {
	syscall.Umask(0o077)
	self, err1 := os.Readlink("/proc/self/ns/mnt")
	parent, err2 := os.Readlink(fmt.Sprintf("/proc/%d/ns/mnt", os.Getppid()))
	if err1 != nil || err2 != nil || self == parent {
		// A direct invocation must never bind-mount over the host's data directory.
		return 1, userErr("AGY doit être lancé dans un espace de montage privé (unshare).")
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return 1, err
	}
	store := ReadStore(filepath.Dir(dir))
	profile, err := store.Resolve(filepath.Base(dir))
	if err != nil {
		return 1, err
	}
	if profile.Provider != "agy" {
		return 1, userErr("Ce profil n'est pas un compte AGY.")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return 1, err
	}
	target := filepath.Join(home, ".gemini", "antigravity-cli")
	if err := os.MkdirAll(target, 0o700); err != nil {
		return 1, err
	}
	unlock, err := agySessionLock(dir, action == "login")
	if err != nil {
		return 1, err
	}
	defer unlock()
	if action != "login" {
		if err := AgyRequireConnected(dir, profile); err != nil {
			return 1, err
		}
	}
	mount, err := exec.LookPath("mount")
	if err != nil {
		return 1, err
	}
	if out, err := exec.Command(mount, "--bind", filepath.Join(dir, "config"), target).CombinedOutput(); err != nil {
		return 1, fmt.Errorf("mount : %s", strings.TrimSpace(string(out)))
	}
	if action == "login" {
		return agyLogin(store, dir, binary, extra)
	}
	return runForeground(binary, extra, nil)
}

// agySessionLock: shared while running, exclusive while logging in.
func agySessionLock(dir string, login bool) (func(), error) {
	path := filepath.Join(dir, ".agy-session.lock")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	_ = os.Chmod(path, 0o600)
	how := syscall.LOCK_SH
	if login {
		how = syscall.LOCK_EX
	}
	if err := syscall.Flock(int(f.Fd()), how|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, userErr("Ce profil AGY est déjà ouvert ou en cours de connexion. Fermez-le avant de le reconnecter.")
		}
		return nil, err
	}
	return func() { f.Close() }, nil
}

// agyLogin keeps the previous connection until the new identity is saved.
func agyLogin(store *Store, dir, binary string, extra []string) (int, error) {
	token := filepath.Join(dir, "config", agyToken)
	previous := ""
	if _, err := os.Stat(token); err == nil {
		previous = token + ".before-login-" + newID()
		if err := os.Rename(token, previous); err != nil {
			return 1, err
		}
	}
	accepted := false
	defer func() {
		if accepted || previous == "" {
			return
		}
		// Keep an incomplete new credential for inspection, without using it.
		if _, err := os.Stat(token); err == nil {
			_ = os.Rename(token, token+".incomplete-"+newID())
		}
		_ = os.Rename(previous, token)
	}()
	code, _ := runForeground(binary, extra, nil)
	if email := AgyIdentity(dir); email != "" {
		profile, err := store.SetAccount(filepath.Base(dir), email)
		if err != nil {
			return 1, err
		}
		accepted = true
		who := profile.Person
		if who == "" {
			who = profile.Name
		}
		fmt.Printf("\nCompte AGY enregistré pour %s : %s\n", who, email)
		return 0, nil
	}
	fmt.Fprintln(os.Stderr, "\nConnexion AGY non terminée ; le compte précédent est conservé.")
	if code == 0 {
		code = 1
	}
	return code, nil
}

// runForeground runs a child on the current terminal. Ctrl-C reaches the
// child through the terminal; the launcher only waits for it.
func runForeground(binary string, args []string, env []string) (int, error) {
	cmd := exec.Command(binary, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if env != nil {
		cmd.Env = env
	}
	signal.Ignore(os.Interrupt, syscall.SIGQUIT)
	defer signal.Reset(os.Interrupt, syscall.SIGQUIT)
	if err := cmd.Start(); err != nil {
		return 1, err
	}
	err := cmd.Wait()
	if err == nil {
		return 0, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		if status, ok := exitErr.Sys().(syscall.WaitStatus); ok && status.Signaled() {
			return 128 + int(status.Signal()), nil
		}
		return exitErr.ExitCode(), nil
	}
	return 1, err
}
