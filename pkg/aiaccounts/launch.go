package aiaccounts

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/term"
)

// Terminal I/O, replaceable in tests.
var (
	stdin  io.Reader = os.Stdin
	stdout io.Writer = os.Stdout
	stderr io.Writer = os.Stderr
	reader *bufio.Reader
	// isInteractive reports whether stdin and stderr are terminals.
	isInteractive = func() bool {
		return term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stderr.Fd()))
	}
	stdinIsTerminal = func() bool { return term.IsTerminal(int(os.Stdin.Fd())) }
	// execProcess replaces the launcher with the CLI.
	execProcess = func(path string, argv, env []string) error { return syscall.Exec(path, argv, env) }
)

func readLine() (string, error) {
	if reader == nil {
		reader = bufio.NewReader(stdin)
	}
	line, err := reader.ReadString('\n')
	if err != nil && (err != io.EOF || line == "") {
		return "", io.EOF
	}
	return strings.TrimRight(line, "\r\n"), nil
}

func providerOf(p Profile) (Provider, error) {
	provider, ok := Providers[p.Provider]
	if !ok {
		return Provider{}, userErr("Module absent : %s", p.Provider)
	}
	return provider, nil
}

func warn(lines []string) {
	for _, l := range lines {
		fmt.Fprintln(stderr, l)
	}
}

// Execute runs an action of a profile on this terminal and returns its code.
func Execute(s *Store, p Profile, action string, extra []string) (int, error) {
	provider, err := providerOf(p)
	if err != nil {
		return 1, err
	}
	dir, err := s.Dir(p)
	if err != nil {
		return 1, err
	}
	fmt.Fprintf(stdout, "\n%s · %s\n\n", p.Provider, p.Name)
	if provider.Name == "agy" && action == "login" {
		fmt.Fprintln(stdout, "Connectez le compte Google à utiliser pour ce profil.")
		fmt.Fprintln(stdout, "L'adresse sera enregistrée après la connexion, en quittant AGY.")
	} else if provider.Name == "agy" {
		if err := AgyRequireConnected(dir, p); err != nil {
			return 1, err
		}
	}
	env, warnings := provider.Environment(s, dir, p, action, os.Environ())
	warn(warnings)
	cmdline, err := provider.Command(s, action, dir, &p)
	if err != nil {
		return 1, err
	}
	// Child credentials and logs inherit private file permissions.
	previous := syscall.Umask(0o077)
	code, runErr := runForeground(cmdline[0], append(cmdline[1:], extra...), env.List())
	syscall.Umask(previous)
	if runErr != nil {
		return 1, runErr
	}
	if action == "login" {
		if fresh, err := s.Resolve(p.ID); err == nil {
			fmt.Fprintln(stdout, "\nÉtat : "+s.Status(fresh))
		}
	}
	return code, nil
}

var titleUnsafe = regexp.MustCompile(`[^a-zA-Z0-9_-]`)

// Launch opens the action in a new tmux window of the current session, at
// the current directory, or runs it here with foreground.
func Launch(s *Store, p Profile, action string, foreground bool, extra []string) (int, error) {
	provider, err := providerOf(p)
	if err != nil {
		return 1, err
	}
	if _, err := provider.Executable(); err != nil {
		return 1, err // Fail before opening a new tmux window.
	}
	if foreground {
		return Execute(s, p, action, extra)
	}
	tmux, err := exec.LookPath("tmux")
	if err != nil {
		return 1, userErr("tmux introuvable. Installez-le ou utilisez --foreground.")
	}
	command := []string{selfPath(), "ai", "--data-dir", s.Root, "_exec", p.ID, action}
	if len(extra) > 0 {
		command = append(append(command, "--"), extra...)
	}
	label := titleUnsafe.ReplaceAllString(p.Name, "-")
	if len(label) > 24 {
		label = label[:24]
	}
	title := fmt.Sprintf("%s-%s-%s", p.Provider, label, p.ID[:6])
	// Carry only PATH and SSH detection variables, never credentials.
	environment := []string{"-e", "PATH=" + os.Getenv("PATH")}
	for _, v := range []string{"SSH_CONNECTION", "SSH_CLIENT", "SSH_TTY"} {
		if value, ok := os.LookupEnv(v); ok {
			environment = append(environment, "-e", v+"="+value)
		}
	}
	cwd, _ := os.Getwd()
	if os.Getenv("TMUX") != "" && os.Getenv("TMUX_PANE") != "" {
		out, err := exec.Command(tmux, "display-message", "-p", "-t", os.Getenv("TMUX_PANE"), "#{session_id}").Output()
		if err != nil {
			return 1, userErr("Impossible d'ouvrir la fenêtre tmux : %v", err)
		}
		session := strings.TrimSpace(string(out))
		// Several command arguments make tmux exec directly, without a shell.
		args := append([]string{"new-window", "-P", "-F", "#{window_id}", "-t", session, "-n", title, "-c", cwd}, environment...)
		res := exec.Command(tmux, append(args, command...)...)
		var errBuf strings.Builder
		res.Stderr = &errBuf
		window, err := res.Output()
		if err != nil {
			return 1, userErr("Impossible d'ouvrir la fenêtre tmux : %s", strings.TrimSpace(errBuf.String()))
		}
		fmt.Fprintf(stdout, "Fenêtre tmux ouverte : %s (%s).\n", title, strings.TrimSpace(string(window)))
		return 0, nil
	}
	if !stdinIsTerminal() {
		return 1, userErr("Ouvrez un terminal/tmux interactif ou utilisez --foreground.")
	}
	args := append([]string{"new-session", "-s", "ai-" + newID()[:8], "-n", title, "-c", cwd}, environment...)
	return runForeground(tmux, append(args, command...), nil)
}

// menuStyle is the title and color of each CLI's launch menu.
var menuStyle = map[string][2]string{
	"claude": {"Claude Code", "33"},
	"codex":  {"Codex", "36"},
	"agy":    {"Antigravity (agy)", "35"},
}

// prompt asks for a numbered choice on stderr, so the CLI output stays clean.
func prompt(provider, question string, options []string, def int) (int, error) {
	title, accent := menuStyle[provider][0], menuStyle[provider][1]
	termName := os.Getenv("TERM")
	terminal := term.IsTerminal(int(os.Stderr.Fd())) && termName != "" && termName != "dumb"
	_, noColor := os.LookupEnv("NO_COLOR")
	color := terminal && !noColor
	style := func(v, codes string) string {
		if color {
			return "\033[" + codes + "m" + v + "\033[0m"
		}
		return v
	}
	top, edge, bottom := "+-", "|", "+-"
	if terminal {
		top, edge, bottom = "╭─", "│", "╰─"
	}
	rail := "  " + style(edge, accent)
	lines := []string{"", "  " + style(top, accent) + " " + style(title, "1;"+accent), rail + "  " + question, rail}
	width := len(strconv.Itoa(len(options)))
	for i, option := range options {
		number := style(fmt.Sprintf("%*d.", width, i+1), accent)
		label := option
		if i == def {
			label = style(option, "1") + "  (Entrée)"
		}
		lines = append(lines, rail+"  "+number+"  "+label)
	}
	lines = append(lines, "  "+style(bottom, accent)+" "+style("Choix", "1")+" : ")
	fmt.Fprint(stderr, strings.Join(lines, "\n"))
	raw, err := readLine()
	if err != nil {
		return 0, err
	}
	raw = strings.TrimSpace(raw)
	if raw == "" && def >= 0 {
		return def, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 || n > len(options) {
		return 0, userErr("Choix invalide.")
	}
	return n - 1, nil
}

func ask(question string) (string, error) {
	fmt.Fprint(stderr, "  "+question)
	line, err := readLine()
	return strings.TrimSpace(line), err
}

// connect creates the person's profile for this CLI if needed, then runs its
// login. An aborted first connection never leaves an unconnected profile.
func connect(s *Store, provider, person string) (Profile, error) {
	p, ok := s.ForPerson(provider, person, nil)
	created := false
	if !ok {
		var err error
		p, err = AddProfile(s, provider, person+" "+strings.ToUpper(provider[:1])+provider[1:], "", person)
		if err != nil {
			return Profile{}, err
		}
		created = true
	}
	code, err := Execute(s, p, "login", nil)
	if err == nil && code != 0 {
		err = userErr("Connexion non terminée.")
	}
	if err != nil {
		if created {
			_, _ = s.Remove(p.ID)
		}
		return Profile{}, err
	}
	resolved, err := s.Resolve(p.ID)
	if err != nil {
		return Profile{}, err
	}
	if created && !s.Connected(resolved) {
		_, _ = s.Remove(p.ID)
		return Profile{}, userErr("Connexion non terminée.")
	}
	return resolved, nil
}

// chooseLaunch offers only people with a connected account for this CLI, or
// a new login. Unconnected profiles or other CLIs' accounts never show.
func chooseLaunch(s *Store, provider string, session *Session, current string) (string, Profile, error) {
	people := s.ConnectedPeople(provider)
	idx := -1
	for i, p := range people {
		if p == current {
			idx = i
		}
	}
	if idx < 0 {
		current = ""
	}
	question := "Qui lance ce CLI ?"
	if current != "" {
		question = "Session : " + current
	} else if session != nil {
		question = "Qui utilise cette session ?"
	}
	def := idx
	if current == "" && len(people) == 1 {
		def = 0
	}
	choice, err := prompt(provider, question, append(append([]string(nil), people...), "Nouvelle connexion…"), def)
	if err != nil {
		return "", Profile{}, err
	}
	if choice < len(people) {
		p, _ := s.ForPerson(provider, people[choice], nil)
		return people[choice], p, nil
	}
	everyone := s.People("")
	who, err := prompt(provider, "Pour qui connecter un compte ?", append(append([]string(nil), everyone...), "Nouvelle personne"), -1)
	if err != nil {
		return "", Profile{}, err
	}
	var person string
	if who < len(everyone) {
		person = everyone[who]
	} else {
		name, err := ask("Nom de la personne : ")
		if err != nil {
			return "", Profile{}, err
		}
		if person, err = ValidName(name); err != nil {
			return "", Profile{}, err
		}
		for _, e := range everyone {
			if Fold(e) == Fold(person) {
				person = e
			}
		}
	}
	p, err := connect(s, provider, person)
	return person, p, err
}

// Shim runs as `claude`, `codex` or `agy`: the chosen person's account,
// never a default one. On success it does not return.
func Shim(s *Store, name string, args []string) error {
	provider := Providers[name]
	session := CurrentSession("", "")
	current := session.Person(s, name)
	requested := strings.TrimSpace(os.Getenv("AI_PERSON"))
	os.Unsetenv("AI_PERSON")
	var person string
	var profile Profile
	switch {
	case requested != "":
		// Explicit choice from a script or an app (TmuxAtlas loops and chats).
		var err error
		if person, err = s.KnownPerson(requested, name); err != nil {
			return err
		}
		profile, _ = s.ForPerson(name, person, nil)
	case isInteractive():
		var err error
		if person, profile, err = chooseLaunch(s, name, session, current); err != nil {
			return err
		}
	case current == "":
		people := strings.Join(s.People(name), " | ")
		if people == "" {
			people = "NOM"
		}
		return userErr("Aucune personne pour ce lancement de %s. Dans tmux : ai use %s.", name, people)
	default:
		person = current
		var ok bool
		if profile, ok = s.ForPerson(name, current, nil); !ok {
			return userErr("%s n'a pas de compte %s. Lancez %s dans un terminal pour le connecter.", person, name, name)
		}
	}
	if session != nil && person != current {
		if err := session.Bind(person, name); err != nil {
			return err
		}
	}
	dir, err := s.Dir(profile)
	if err != nil {
		return err
	}
	if name == "agy" {
		if err := AgyRequireConnected(dir, profile); err != nil {
			return err
		}
	}
	env, warnings := provider.Environment(s, dir, profile, "run", os.Environ())
	warn(warnings)
	cmdline, err := provider.Command(s, "run", dir, &profile)
	if err != nil {
		return err
	}
	syscall.Umask(0o077)
	return execProcess(cmdline[0], append(cmdline, args...), env.List())
}

// AddProfile adds a profile after checking the CLI is installed.
func AddProfile(s *Store, provider, name, account, person string) (Profile, error) {
	if provider == "agy" && account != "" && !regexp.MustCompile(`^[^\s@\x00-\x1f]+@[^\s@\x00-\x1f]+$`).MatchString(account) {
		return Profile{}, userErr("Antigravity nécessite --account avec l'adresse e-mail du compte.")
	}
	if _, err := Providers[provider].Executable(); err != nil {
		return Profile{}, err
	}
	p, err := s.Add(provider, name, account, person)
	if err != nil {
		return Profile{}, err
	}
	fmt.Fprintf(stdout, "Profil ajouté : %s (%s).\n", p.Name, p.ID[:8])
	return p, nil
}

// InstallShims links <data-dir>/shims/{claude,codex,agy} to this launcher.
// Links to the former Python launcher are replaced.
func InstallShims(s *Store) error {
	dir := filepath.Join(s.Root, "shims")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	target := selfPath()
	for _, name := range []string{"codex", "claude", "agy"} {
		link := filepath.Join(dir, name)
		if info, err := os.Lstat(link); err == nil {
			resolved, _ := filepath.EvalSymlinks(link)
			switch {
			case info.Mode()&os.ModeSymlink != 0 && resolved == target:
				continue
			case info.Mode()&os.ModeSymlink != 0 && filepath.Base(resolved) == "ai_accounts.py":
				tmp := link + ".new"
				_ = os.Remove(tmp)
				if err := os.Symlink(target, tmp); err != nil {
					return err
				}
				if err := os.Rename(tmp, link); err != nil {
					return err
				}
				continue
			default:
				return userErr("Fichier inattendu : %s", link)
			}
		}
		if err := os.Symlink(target, link); err != nil {
			return err
		}
	}
	fmt.Fprintf(stdout, "Relais installés dans %s.\n", dir)
	fmt.Fprintln(stdout, "Ajoutez à la fin de ~/.zshrc (ou ~/.bashrc), puis rouvrez les shells :")
	fmt.Fprintf(stdout, "  export PATH=\"%s:$PATH\"\n", dir)
	fmt.Fprintln(stdout, "Ajoutez à ~/.tmux.conf (sessions groupées et nom dans la barre) :")
	for _, line := range TmuxSettings() {
		fmt.Fprintln(stdout, "  "+line)
	}
	return nil
}
