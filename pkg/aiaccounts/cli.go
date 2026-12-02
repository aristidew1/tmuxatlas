package aiaccounts

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
)

const usage = `Usage : ai [--data-dir DOSSIER] COMMANDE

Comptes CLI nommés (Claude Code, Codex, Antigravity) et lancement dans tmux.
Sans commande, dans un terminal : menu interactif.

  list [--check] [--json]            Lister les profils (--check : vérifier les connexions)
  add OUTIL NOM [--person P] [--account E] [--no-login] [--foreground]
  run PROFIL [--foreground] [-- ARGS]  Lancer un profil
  login PROFIL [--foreground]        Reconnecter un profil
  rename PROFIL NOM                  Renommer un profil
  remove PROFIL                      Supprimer un profil
  assign PROFIL PERSONNE             Associer un compte à une personne
  git-identity PERSONNE [--name N --email E] [--github G] [--ssh-key CHEMIN]
  use [PERSONNE] [--off] [--cli OUTIL]  Choisir la personne de la session tmux
  models PROFIL [--json]             Modèles disponibles pour un profil
  shims                              Installer les relais claude/codex/agy

OUTIL : codex, claude ou agy. PROFIL : nom ou préfixe de l'identifiant.
`

// DispatchArgv0 handles invocations through a shim (claude, codex, agy) or
// the `ai` link. It returns false for any other program name.
func DispatchArgv0(args []string) (int, bool) {
	if len(args) == 0 {
		return 0, false
	}
	name := filepath.Base(args[0])
	switch {
	case name == "claude" || name == "codex" || name == "agy":
		store, err := OpenStore(DefaultRoot())
		if err == nil {
			err = Shim(store, name, args[1:])
		}
		return report(1, err), true
	case name == "ai":
		return Main(args[1:]), true
	}
	return 0, false
}

// report prints an error and returns the exit code: 2 for usage errors,
// 1 for the others, 130 when the input ended (Ctrl-D).
func report(code int, err error) int {
	if err == nil {
		return code
	}
	if code == 0 {
		code = 1
	}
	if errors.Is(err, io.EOF) {
		fmt.Fprintln(stderr, "\nAnnulé.")
		return 130
	}
	fmt.Fprintf(stderr, "Erreur : %s\n", err)
	return code
}

type parsed struct {
	dataDir    string
	command    string
	positional []string
	flags      map[string]string
	extra      []string
	hasExtra   bool
}

var boolFlags = map[string]bool{"--check": true, "--json": true, "--no-login": true, "--foreground": true, "--off": true}
var valueFlags = map[string]bool{"--person": true, "--account": true, "--name": true, "--email": true, "--github": true, "--ssh-key": true, "--cli": true, "--data-dir": true}

func parseArgs(args []string) (parsed, error) {
	p := parsed{flags: map[string]string{}, dataDir: DefaultRoot()}
	for i, a := range args {
		if a == "--" {
			p.extra = append([]string(nil), args[i+1:]...)
			p.hasExtra = true
			args = args[:i]
			break
		}
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		name, value, hasValue := strings.Cut(a, "=")
		switch {
		case a == "-h" || a == "--help":
			p.command = "help"
			return p, nil
		case boolFlags[a]:
			p.flags[a] = "1"
		case valueFlags[name] && strings.HasPrefix(a, "--"):
			if !hasValue {
				if i+1 >= len(args) {
					return p, userErr("L'option %s attend une valeur.", name)
				}
				i++
				value = args[i]
			}
			if name == "--data-dir" {
				p.dataDir = value
			} else {
				p.flags[name] = value
			}
		case strings.HasPrefix(a, "--"):
			return p, userErr("Option inconnue : %s", a)
		case p.command == "":
			p.command = a
		default:
			p.positional = append(p.positional, a)
		}
	}
	return p, nil
}

func (p parsed) need(n int, names string) error {
	if len(p.positional) != n {
		return userErr("Arguments attendus : %s", names)
	}
	return nil
}

func (p parsed) opt(name string) *string {
	if v, ok := p.flags[name]; ok {
		return &v
	}
	return nil
}

// Main is `ai ...`; it returns the exit code.
func Main(args []string) int {
	p, err := parseArgs(args)
	if err != nil {
		fmt.Fprint(stderr, usage)
		return report(2, err)
	}
	if p.command == "help" {
		fmt.Fprint(stdout, usage)
		return 0
	}
	if p.hasExtra && p.command != "run" && p.command != "_exec" && p.command != "_agy" {
		fmt.Fprint(stderr, usage)
		return report(2, userErr("Les arguments CLI supplémentaires sont réservés à run."))
	}
	if p.command == "_agy" {
		// Runs inside the private mount namespace; extra arguments follow the binary.
		if len(p.positional) < 3 {
			return report(2, userErr("Arguments attendus : dossier action binaire"))
		}
		code, err := agyWorker(p.positional[0], p.positional[1], p.positional[2], append(p.positional[3:], p.extra...))
		return report(code, err)
	}
	store, err := OpenStore(p.dataDir)
	if err != nil {
		return report(1, err)
	}
	code, err := run(store, p)
	return report(code, err)
}

func run(s *Store, p parsed) (int, error) {
	switch p.command {
	case "":
		if !stdinIsTerminal() {
			fmt.Fprint(stdout, usage)
			return 0, nil
		}
		return menu(s)
	case "list":
		_, err := ListProfiles(s, p.flags["--check"] != "", p.flags["--json"] != "")
		return 0, err
	case "add":
		if err := p.need(2, "OUTIL NOM"); err != nil {
			return 2, err
		}
		provider := p.positional[0]
		if !ValidProvider(provider) {
			return 2, userErr("Outil inconnu : %s (codex, claude ou agy).", provider)
		}
		profile, err := AddProfile(s, provider, p.positional[1], p.flags["--account"], p.flags["--person"])
		if err != nil || p.flags["--no-login"] != "" {
			return 0, err
		}
		return Launch(s, profile, "login", p.flags["--foreground"] != "", nil)
	case "run", "login":
		if err := p.need(1, "PROFIL"); err != nil {
			return 2, err
		}
		profile, err := s.Resolve(p.positional[0])
		if err != nil {
			return 1, err
		}
		return Launch(s, profile, p.command, p.flags["--foreground"] != "", p.extra)
	case "rename":
		if err := p.need(2, "PROFIL NOM"); err != nil {
			return 2, err
		}
		return 0, s.Rename(p.positional[0], p.positional[1])
	case "remove":
		if err := p.need(1, "PROFIL"); err != nil {
			return 2, err
		}
		removed, err := s.Remove(p.positional[0])
		if err == nil {
			fmt.Fprintf(stdout, "Profil supprimé : %s (%s).\n", removed.Name, removed.Provider)
		}
		return 0, err
	case "assign":
		if err := p.need(2, "PROFIL PERSONNE"); err != nil {
			return 2, err
		}
		profile, err := s.Assign(p.positional[0], p.positional[1])
		if err == nil {
			fmt.Fprintf(stdout, "%s (%s) → %s.\n", profile.Name, profile.Provider, profile.Person)
		}
		return 0, err
	case "use":
		if len(p.positional) > 1 {
			return 2, userErr("Arguments attendus : [PERSONNE]")
		}
		var person *string
		if len(p.positional) == 1 {
			person = &p.positional[0]
		}
		cli := p.flags["--cli"]
		if cli != "" && !ValidProvider(cli) {
			return 2, userErr("Outil inconnu : %s (codex, claude ou agy).", cli)
		}
		return 0, usePerson(s, person, p.flags["--off"] != "", cli)
	case "git-identity":
		if err := p.need(1, "PERSONNE"); err != nil {
			return 2, err
		}
		person, err := s.KnownPerson(p.positional[0], "")
		if err != nil {
			return 1, err
		}
		name, email := p.opt("--name"), p.opt("--email")
		if (name == nil) != (email == nil) {
			return 1, userErr("Indiquez --name et --email ensemble.")
		}
		if name != nil || p.opt("--github") != nil || p.opt("--ssh-key") != nil {
			if _, err := s.SetGitIdentity(person, name, email, p.opt("--github"), p.opt("--ssh-key")); err != nil {
				return 1, err
			}
		}
		fmt.Fprintln(stdout, person)
		showGitIdentity(s, person)
		return 0, nil
	case "models":
		if err := p.need(1, "PROFIL"); err != nil {
			return 2, err
		}
		profile, err := s.Resolve(p.positional[0])
		if err != nil {
			return 1, err
		}
		catalog := s.Models(profile)
		if p.flags["--json"] != "" {
			enc := json.NewEncoder(stdout)
			enc.SetIndent("", "  ")
			enc.SetEscapeHTML(false)
			return 0, enc.Encode(catalog)
		}
		for _, m := range catalog.Options {
			mark := "  "
			if m.ID == catalog.Default {
				mark = "* "
			}
			fmt.Fprintf(stdout, "%s%s\t%s\n", mark, m.ID, m.Label)
		}
		if catalog.DefaultLabel != "" {
			fmt.Fprintf(stdout, "Modèle par défaut du compte : %s\n", catalog.DefaultLabel)
		}
		if catalog.Error != "" {
			return 1, userErr("%s", catalog.Error)
		}
		return 0, nil
	case "shims":
		return 0, InstallShims(s)
	case "_sync":
		if err := p.need(2, "socket session"); err != nil {
			return 2, err
		}
		return 0, syncSession(p.positional[0], p.positional[1])
	case "_exec":
		if err := p.need(2, "profil action"); err != nil {
			return 2, err
		}
		action := p.positional[1]
		if action != "run" && action != "login" {
			return 2, userErr("Action inconnue : %s", action)
		}
		profile, err := s.Resolve(p.positional[0])
		if err != nil {
			return 1, err
		}
		code, err := Execute(s, profile, action, p.extra)
		if err != nil {
			fmt.Fprintf(stderr, "Erreur : %s\n", err)
			code = 1
		}
		if (action == "login" || code != 0) && stdinIsTerminal() {
			fmt.Fprint(stdout, "\nEntrée pour fermer cette fenêtre… ")
			_, _ = readLine()
		}
		return code, nil
	}
	fmt.Fprint(stderr, usage)
	return 2, userErr("Commande inconnue : %s", p.command)
}

// ListedProfile is one line of `ai list --json`.
type ListedProfile struct {
	ID        string `json:"id"`
	Provider  string `json:"provider"`
	Name      string `json:"name"`
	Person    string `json:"person,omitempty"`
	Account   string `json:"account,omitempty"`
	Status    string `json:"status"`
	Connected *bool  `json:"connected,omitempty"`
}

// ListProfiles prints the profiles, with their local login state if check.
func ListProfiles(s *Store, check, asJSON bool) ([]Profile, error) {
	profiles, err := s.Profiles()
	if err != nil {
		return nil, err
	}
	states := make([]string, len(profiles))
	if check {
		states = s.Statuses(profiles)
	} else {
		for i := range states {
			states[i] = "non vérifié"
		}
	}
	if asJSON {
		out := make([]ListedProfile, len(profiles))
		for i, p := range profiles {
			out[i] = ListedProfile{ID: p.ID, Provider: p.Provider, Name: p.Name, Person: p.Person, Account: p.Account, Status: states[i]}
			if check {
				c := IsConnected(states[i])
				out[i].Connected = &c
			}
		}
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		enc.SetEscapeHTML(false)
		return profiles, enc.Encode(out)
	}
	if len(profiles) == 0 {
		fmt.Fprintln(stdout, "Aucun compte enregistré. Choisissez Ajouter dans le menu.")
		return profiles, nil
	}
	fmt.Fprintf(stdout, "%-4s %-10s %-8s %-28s %-16s État\n", "N°", "ID", "Outil", "Nom", "Personne")
	for i, p := range profiles {
		person := p.Person
		if person == "" {
			person = "-"
		}
		fmt.Fprintf(stdout, "%-4d %-10s %-8s %-28s %-16s %s\n", i+1, p.ID[:8], p.Provider, p.Name, person, states[i])
	}
	if check {
		fmt.Fprintln(stdout, "L'état local ne garantit pas les quotas ni la validité côté fournisseur.")
	}
	return profiles, nil
}

func showGitIdentity(s *Store, person string) {
	id, ok, _ := s.GitIdentityOf(person)
	if !ok {
		fmt.Fprintln(stdout, "  Git : absente (commits bloqués)")
		return
	}
	fmt.Fprintf(stdout, "  Git : %s <%s>\n", id.Name, id.Email)
	account := id.GitHub
	if account == "" {
		account = "non fixé (compte gh actif)"
	}
	line := "  GitHub : " + account
	if id.SSHKey != "" {
		line += " · clé " + id.SSHKey
	}
	fmt.Fprintln(stdout, line)
}

func showSession(s *Store, session *Session) {
	def := session.Person(nil, "")
	if def == "" {
		fmt.Fprintln(stdout, "Session : aucune personne par défaut")
	} else {
		fmt.Fprintln(stdout, "Session : "+def)
		showGitIdentity(s, def)
	}
	for _, name := range ProviderNames {
		person := session.Person(s, name)
		label := "question au prochain lancement"
		if person != "" {
			if p, ok := s.ForPerson(name, person, nil); ok {
				label = person + " · " + p.Name
			}
		}
		fmt.Fprintf(stdout, "  %-8s %s\n", name, label)
	}
}

func usePerson(s *Store, person *string, off bool, provider string) error {
	session := CurrentSession("", "")
	if session == nil {
		return userErr("À utiliser dans une session tmux.")
	}
	switch {
	case provider != "" && off:
		if err := session.Bind("", provider); err != nil {
			return err
		}
	case provider != "" && person != nil:
		known, err := s.KnownPerson(*person, provider)
		if err != nil {
			return err
		}
		if err := session.Bind(known, provider); err != nil {
			return err
		}
	case off:
		for _, name := range append([]string{""}, ProviderNames...) {
			if err := session.Bind("", name); err != nil {
				return err
			}
		}
	case person != nil:
		known, err := s.KnownPerson(*person, "")
		if err != nil {
			return err
		}
		if err := session.Bind(known, ""); err != nil {
			return err
		}
		// A new session default replaces the per-CLI choices.
		for _, name := range ProviderNames {
			if err := session.Bind("", name); err != nil {
				return err
			}
		}
	}
	showSession(s, session)
	return nil
}

func chooseProfile(profiles []Profile) (*Profile, error) {
	fmt.Fprint(stdout, "Numéro du compte (Entrée pour annuler) : ")
	raw, err := readLine()
	if err != nil {
		return nil, err
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	var n int
	if _, err := fmt.Sscanf(raw, "%d", &n); err != nil || n < 1 || n > len(profiles) || fmt.Sprint(n) != raw {
		return nil, userErr("Numéro invalide.")
	}
	return &profiles[n-1], nil
}

func input(question string) (string, error) {
	fmt.Fprint(stdout, question)
	return readLine()
}

func menu(s *Store) (int, error) {
	fmt.Fprintln(stdout, "AI Accounts — comptes nommés pour tmux")
	fmt.Fprintln(stdout, "Utilisateur Linux partagé : les profils sont accessibles à tous ses utilisateurs.")
	for {
		if session := CurrentSession("", ""); session != nil {
			fmt.Fprintln(stdout)
			showSession(s, session)
		}
		fmt.Fprint(stdout, "\n1. Lancer un compte\n2. Ajouter un compte\n3. Lister et vérifier\n"+
			"4. Reconnecter un compte\n5. Renommer un compte\n6. Associer un compte à une personne\n"+
			"7. Choisir la personne de cette session\n8. Supprimer un compte\n0. Quitter\n")
		choice, err := input("Choix : ")
		if err != nil {
			return 130, err
		}
		if err := menuChoice(s, strings.TrimSpace(choice)); err != nil {
			if errors.Is(err, errQuit) {
				return 0, nil
			}
			if errors.Is(err, io.EOF) {
				return 130, err
			}
			fmt.Fprintf(stderr, "Erreur : %s\n", err)
		}
	}
}

var errQuit = errors.New("quit")

func menuChoice(s *Store, choice string) error {
	switch choice {
	case "0":
		return errQuit
	case "2":
		provider, err := input("Outil (codex / claude / agy) : ")
		if err != nil {
			return err
		}
		provider = strings.ToLower(strings.TrimSpace(provider))
		if !ValidProvider(provider) {
			return userErr("Outil inconnu.")
		}
		name, err := input("Nom du compte : ")
		if err != nil {
			return err
		}
		person, err := input("Personne (Entrée pour aucune) : ")
		if err != nil {
			return err
		}
		// AGY records the identity returned by Google after OAuth.
		profile, err := AddProfile(s, provider, name, "", strings.TrimSpace(person))
		if err != nil {
			return err
		}
		_, err = Launch(s, profile, "login", false, nil)
		return err
	case "7":
		people := s.People("")
		if len(people) == 0 {
			return userErr("Aucune personne. Associez d'abord des comptes (choix 6).")
		}
		fmt.Fprintln(stdout, "Personnes : "+strings.Join(people, ", "))
		person, err := input("Personne (Entrée pour annuler, - pour aucune) : ")
		if err != nil {
			return err
		}
		person = strings.TrimSpace(person)
		if person == "" {
			return nil
		}
		tool, err := input("CLI (claude / codex / agy, Entrée pour tous) : ")
		if err != nil {
			return err
		}
		tool = strings.ToLower(strings.TrimSpace(tool))
		if tool != "" && !ValidProvider(tool) {
			return userErr("Outil inconnu.")
		}
		if person == "-" {
			return usePerson(s, nil, true, tool)
		}
		return usePerson(s, &person, false, tool)
	case "1", "3", "4", "5", "6", "8":
		profiles, err := ListProfiles(s, true, false)
		if err != nil || choice == "3" || len(profiles) == 0 {
			return err
		}
		profile, err := chooseProfile(profiles)
		if err != nil || profile == nil {
			return err
		}
		switch choice {
		case "5":
			name, err := input("Nouveau nom : ")
			if err != nil {
				return err
			}
			return s.Rename(profile.ID, name)
		case "6":
			person, err := input("Personne : ")
			if err != nil {
				return err
			}
			_, err = s.Assign(profile.ID, person)
			return err
		case "8":
			confirm, err := input(fmt.Sprintf("Supprimer %s (%s) ? [o/N] : ", profile.Name, profile.Provider))
			if err != nil {
				return err
			}
			switch strings.ToLower(strings.TrimSpace(confirm)) {
			case "o", "oui", "y", "yes":
				if _, err := s.Remove(profile.ID); err != nil {
					return err
				}
				fmt.Fprintf(stdout, "Profil supprimé : %s.\n", profile.Name)
			}
			return nil
		default:
			action := "run"
			if choice == "4" {
				action = "login"
			}
			_, err := Launch(s, *profile, action, false, nil)
			return err
		}
	}
	fmt.Fprintln(stdout, "Choix invalide.")
	return nil
}
