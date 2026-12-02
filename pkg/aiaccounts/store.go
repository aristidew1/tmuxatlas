// Package aiaccounts is the account launcher for the Claude Code, Codex and
// Antigravity CLIs: named profiles, one person per tmux session and per CLI,
// isolated credentials and per-person Git identity. It reads and writes the
// same data directory as the former Python launcher (ai-accounts), so both
// can be used on the same machine.
package aiaccounts

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"unicode/utf8"

	"golang.org/x/text/cases"
)

// Providers in display order.
var ProviderNames = []string{"codex", "claude", "agy"}

// Profile is <data-dir>/<id>/profile.json. Unknown fields are kept on write.
type Profile struct {
	ID       string
	Provider string
	Name     string
	Account  string
	Person   string
	extra    map[string]json.RawMessage
}

// UserError is a message meant for the person using the launcher.
type UserError struct{ Msg string }

func (e *UserError) Error() string { return e.Msg }

func userErr(format string, args ...any) error { return &UserError{Msg: fmt.Sprintf(format, args...)} }

var folder = cases.Fold()

// Fold compares names without case, like Python's str.casefold.
func Fold(s string) string { return folder.String(s) }

// ValidName mirrors the launcher rule: 1 to 80 printable characters.
func ValidName(name string) (string, error) {
	if strings.TrimSpace(name) == "" || utf8.RuneCountInString(name) > 80 {
		return "", userErr("Le nom doit contenir 1 à 80 caractères imprimables.")
	}
	for _, r := range name {
		if r < 32 || r == 127 {
			return "", userErr("Le nom doit contenir 1 à 80 caractères imprimables.")
		}
	}
	return strings.TrimSpace(name), nil
}

func (p *Profile) UnmarshalJSON(data []byte) error {
	raw := map[string]json.RawMessage{}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	str := func(key string, required bool) (string, error) {
		v, ok := raw[key]
		if !ok {
			if required {
				return "", fmt.Errorf("champ %s absent", key)
			}
			return "", nil
		}
		delete(raw, key)
		var s string
		if err := json.Unmarshal(v, &s); err != nil {
			return "", fmt.Errorf("champ %s invalide", key)
		}
		return s, nil
	}
	var err error
	if p.ID, err = str("id", true); err != nil {
		return err
	}
	if p.Provider, err = str("provider", true); err != nil {
		return err
	}
	if p.Name, err = str("name", true); err != nil {
		return err
	}
	if p.Account, err = str("account", false); err != nil {
		return err
	}
	if p.Person, err = str("person", false); err != nil {
		return err
	}
	p.extra = raw
	return nil
}

func (p Profile) MarshalJSON() ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteByte('{')
	first := true
	write := func(key string, value json.RawMessage) {
		if !first {
			buf.WriteByte(',')
		}
		first = false
		k, _ := json.Marshal(key)
		buf.Write(k)
		buf.WriteByte(':')
		buf.Write(value)
	}
	enc := func(s string) json.RawMessage { return mustJSON(s) }
	write("id", enc(p.ID))
	write("provider", enc(p.Provider))
	write("name", enc(p.Name))
	if p.Account != "" {
		write("account", enc(p.Account))
	}
	if p.Person != "" {
		write("person", enc(p.Person))
	}
	keys := make([]string, 0, len(p.extra))
	for k := range p.extra {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		write(k, p.extra[k])
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}

func mustJSON(v any) json.RawMessage {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return bytes.TrimRight(buf.Bytes(), "\n")
}

// GitIdentity is the commit author and GitHub account of a person.
type GitIdentity struct {
	Name   string `json:"name"`
	Email  string `json:"email"`
	GitHub string `json:"github,omitempty"`
	SSHKey string `json:"ssh_key,omitempty"`
}

var (
	githubLogin = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,37}[A-Za-z0-9])?$`)
	gitEmail    = regexp.MustCompile(`^[^\s@<>\x00-\x1f\x7f]+@[^\s@<>\x00-\x1f\x7f]+$`)
	profileID   = regexp.MustCompile(`^[0-9a-f]{32}$`)
)

// ValidGitIdentity mirrors the launcher validation; empty GitHub fields are absent.
func ValidGitIdentity(name, email string, github, sshKey *string) (GitIdentity, error) {
	name, err := ValidName(name)
	if err != nil {
		return GitIdentity{}, err
	}
	if strings.ContainsAny(name, "<>") {
		return GitIdentity{}, userErr("Le nom Git ne doit pas contenir < ou >.")
	}
	if !gitEmail.MatchString(email) {
		return GitIdentity{}, userErr("Adresse e-mail Git invalide.")
	}
	id := GitIdentity{Name: name, Email: email}
	if github != nil {
		if !githubLogin.MatchString(*github) {
			return GitIdentity{}, userErr("Identifiant GitHub invalide.")
		}
		id.GitHub = *github
	}
	if sshKey != nil {
		if !strings.HasPrefix(*sshKey, "/") || strings.IndexFunc(*sshKey, func(r rune) bool { return r < 32 }) >= 0 {
			return GitIdentity{}, userErr("La clé SSH doit être un chemin absolu.")
		}
		id.SSHKey = *sshKey
	}
	return id, nil
}

// Store is the launcher data directory.
type Store struct {
	Root string
}

// DefaultRoot is AI_ACCOUNTS_DIR or ~/.local/share/ai-accounts.
func DefaultRoot() string {
	if v := strings.TrimSpace(os.Getenv("AI_ACCOUNTS_DIR")); v != "" {
		return v
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".local", "share", "ai-accounts")
}

// OpenStore creates the private data directory if needed.
func OpenStore(root string) (*Store, error) {
	abs, err := filepath.Abs(expandHome(root))
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(abs, 0o700); err != nil {
		return nil, err
	}
	if err := os.Chmod(abs, 0o700); err != nil {
		return nil, err
	}
	return &Store{Root: abs}, nil
}

// ReadStore opens an existing directory without creating or chmod-ing it.
func ReadStore(root string) *Store {
	abs, err := filepath.Abs(expandHome(root))
	if err != nil {
		abs = root
	}
	return &Store{Root: abs}
}

func expandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, strings.TrimPrefix(p, "~"))
		}
	}
	return p
}

// Lock serializes metadata changes between launcher processes.
func (s *Store) Lock() (func(), error) {
	path := filepath.Join(s.Root, ".lock")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	_ = os.Chmod(path, 0o600)
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		f.Close()
		return nil, err
	}
	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		f.Close()
	}, nil
}

// Dir is the profile directory; the identifier is checked first.
func (s *Store) Dir(p Profile) (string, error) {
	if !profileID.MatchString(p.ID) {
		return "", userErr("Identifiant de profil invalide.")
	}
	return filepath.Join(s.Root, p.ID), nil
}

// Profiles lists every profile; one invalid file is an error, as before.
func (s *Store) Profiles() ([]Profile, error) {
	matches, _ := filepath.Glob(filepath.Join(s.Root, "*", "profile.json"))
	out := make([]Profile, 0, len(matches))
	for _, path := range matches {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, userErr("Métadonnées invalides : %s", path)
		}
		var p Profile
		if err := json.Unmarshal(data, &p); err != nil {
			return nil, userErr("Métadonnées invalides : %s", path)
		}
		dir, err := s.Dir(p)
		if err != nil || dir != filepath.Dir(path) {
			return nil, userErr("Métadonnées invalides : %s", path)
		}
		if _, err := ValidName(p.Name); err != nil {
			return nil, userErr("Métadonnées invalides : %s", path)
		}
		if p.Person != "" {
			if _, err := ValidName(p.Person); err != nil {
				return nil, userErr("Métadonnées invalides : %s", path)
			}
		}
		out = append(out, p)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Provider != out[j].Provider {
			return out[i].Provider < out[j].Provider
		}
		return Fold(out[i].Name) < Fold(out[j].Name)
	})
	return out, nil
}

// Resolve finds a profile by exact id, name or id prefix.
func (s *Store) Resolve(identifier string) (Profile, error) {
	profiles, err := s.Profiles()
	if err != nil {
		return Profile{}, err
	}
	var matches []Profile
	for _, p := range profiles {
		if p.ID == identifier {
			matches = append(matches, p)
		}
	}
	if len(matches) == 0 {
		for _, p := range profiles {
			if p.Name == identifier || strings.HasPrefix(p.ID, identifier) {
				matches = append(matches, p)
			}
		}
	}
	if len(matches) != 1 {
		return Profile{}, userErr("Profil absent ou ambigu. Utilisez son identifiant affiché par list.")
	}
	return matches[0], nil
}

// ForPerson is the single profile a person uses for a provider.
func (s *Store) ForPerson(provider, person string, profiles []Profile) (Profile, bool) {
	if profiles == nil {
		profiles, _ = s.Profiles()
	}
	for _, p := range profiles {
		if p.Provider == provider && p.Person != "" && Fold(p.Person) == Fold(person) {
			return p, true
		}
	}
	return Profile{}, false
}

// People with at least one profile, or only those with a profile for provider.
func (s *Store) People(provider string) []string {
	profiles, _ := s.Profiles()
	names := map[string]string{}
	for _, p := range profiles {
		if p.Person != "" && (provider == "" || p.Provider == provider) {
			names[Fold(p.Person)] = p.Person
		}
	}
	return sortedValues(names)
}

func sortedValues(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for _, v := range m {
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return Fold(out[i]) < Fold(out[j]) })
	return out
}

func (s *Store) write(p Profile) error {
	dir, err := s.Dir(p)
	if err != nil {
		return err
	}
	return writeJSON(filepath.Join(dir, "profile.json"), p)
}

// writeJSON writes atomically with private permissions, indented like Python.
func writeJSON(path string, value any) error {
	// Like Python's json.dump(ensure_ascii=False, indent=2): no HTML escaping.
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(value); err != nil {
		return err
	}
	data := bytes.TrimRight(buf.Bytes(), "\n")
	data = append(data, '\n')
	tmp, err := os.CreateTemp(filepath.Dir(path), "tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(name)
		return err
	}
	return os.Rename(name, path)
}

// GitIdentities maps casefolded people to their identity.
func (s *Store) GitIdentities() (map[string]GitIdentity, error) {
	path := filepath.Join(s.Root, "git-identities.json")
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]GitIdentity{}, nil
	}
	if err != nil {
		return nil, userErr("Identités Git invalides : %s", path)
	}
	raw := map[string]map[string]any{}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, userErr("Identités Git invalides : %s", path)
	}
	out := map[string]GitIdentity{}
	for person, v := range raw {
		name, _ := v["name"].(string)
		email, _ := v["email"].(string)
		var gh, key *string
		if g, ok := v["github"]; ok && g != nil {
			gs, ok := g.(string)
			if !ok {
				return nil, userErr("Identités Git invalides : %s", path)
			}
			gh = &gs
		}
		if k, ok := v["ssh_key"]; ok && k != nil {
			ks, ok := k.(string)
			if !ok {
				return nil, userErr("Identités Git invalides : %s", path)
			}
			key = &ks
		}
		id, err := ValidGitIdentity(name, email, gh, key)
		if err != nil {
			return nil, userErr("Identités Git invalides : %s", path)
		}
		out[Fold(person)] = id
	}
	return out, nil
}

// GitIdentityOf returns the identity of a person, if any.
func (s *Store) GitIdentityOf(person string) (GitIdentity, bool, error) {
	if person == "" {
		return GitIdentity{}, false, nil
	}
	all, err := s.GitIdentities()
	if err != nil {
		return GitIdentity{}, false, err
	}
	id, ok := all[Fold(person)]
	return id, ok, nil
}

// SetGitIdentity creates or updates; nil keeps a field, "" removes GitHub fields.
func (s *Store) SetGitIdentity(person string, name, email, github, sshKey *string) (GitIdentity, error) {
	person, err := ValidName(person)
	if err != nil {
		return GitIdentity{}, err
	}
	unlock, err := s.Lock()
	if err != nil {
		return GitIdentity{}, err
	}
	defer unlock()
	all, err := s.GitIdentities()
	if err != nil {
		return GitIdentity{}, err
	}
	current := all[Fold(person)]
	n, e := current.Name, current.Email
	if name != nil && *name != "" {
		n = *name
	}
	if email != nil && *email != "" {
		e = *email
	}
	if n == "" || e == "" {
		return GitIdentity{}, userErr("Indiquez d'abord --name et --email pour cette personne.")
	}
	var gh, key *string
	switch {
	case github == nil && current.GitHub != "":
		gh = &current.GitHub
	case github != nil && *github != "":
		gh = github
	}
	switch {
	case sshKey == nil && current.SSHKey != "":
		key = &current.SSHKey
	case sshKey != nil && *sshKey != "":
		abs, err := filepath.Abs(expandHome(*sshKey))
		if err != nil {
			return GitIdentity{}, err
		}
		key = &abs
	}
	id, err := ValidGitIdentity(n, e, gh, key)
	if err != nil {
		return GitIdentity{}, err
	}
	all[Fold(person)] = id
	return id, writeJSON(filepath.Join(s.Root, "git-identities.json"), all)
}

func newID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// Add creates a profile and its private config directory.
func (s *Store) Add(provider, name, account, person string) (Profile, error) {
	name, err := ValidName(name)
	if err != nil {
		return Profile{}, err
	}
	if person != "" {
		if person, err = ValidName(person); err != nil {
			return Profile{}, err
		}
	}
	unlock, err := s.Lock()
	if err != nil {
		return Profile{}, err
	}
	defer unlock()
	profiles, err := s.Profiles()
	if err != nil {
		return Profile{}, err
	}
	for _, p := range profiles {
		if p.Provider == provider && Fold(p.Name) == Fold(name) {
			return Profile{}, userErr("Ce nom existe déjà pour cet outil.")
		}
	}
	if person != "" {
		if _, ok := s.ForPerson(provider, person, profiles); ok {
			return Profile{}, userErr("%s a déjà un compte %s.", person, provider)
		}
	}
	p := Profile{ID: newID(), Provider: provider, Name: name, Account: account, Person: person}
	dir, _ := s.Dir(p)
	if err := os.Mkdir(dir, 0o700); err != nil {
		return Profile{}, err
	}
	if err := os.Mkdir(filepath.Join(dir, "config"), 0o700); err != nil {
		return Profile{}, err
	}
	return p, s.write(p)
}

// Rename changes the display name only; the config directory stays.
func (s *Store) Rename(identifier, name string) error {
	name, err := ValidName(name)
	if err != nil {
		return err
	}
	unlock, err := s.Lock()
	if err != nil {
		return err
	}
	defer unlock()
	p, err := s.Resolve(identifier)
	if err != nil {
		return err
	}
	profiles, _ := s.Profiles()
	for _, o := range profiles {
		if o.ID != p.ID && o.Provider == p.Provider && Fold(o.Name) == Fold(name) {
			return userErr("Ce nom existe déjà pour cet outil.")
		}
	}
	p.Name = name
	return s.write(p)
}

// Assign gives a profile to a person (one profile per person and per CLI).
func (s *Store) Assign(identifier, person string) (Profile, error) {
	person, err := ValidName(person)
	if err != nil {
		return Profile{}, err
	}
	unlock, err := s.Lock()
	if err != nil {
		return Profile{}, err
	}
	defer unlock()
	profiles, err := s.Profiles()
	if err != nil {
		return Profile{}, err
	}
	p, err := s.Resolve(identifier)
	if err != nil {
		return Profile{}, err
	}
	if other, ok := s.ForPerson(p.Provider, person, profiles); ok && other.ID != p.ID {
		return Profile{}, userErr("%s a déjà un compte %s : %s.", person, p.Provider, other.Name)
	}
	p.Person = person
	return p, s.write(p)
}

// SetAccount records the identity returned by a login (Antigravity).
func (s *Store) SetAccount(id, account string) (Profile, error) {
	unlock, err := s.Lock()
	if err != nil {
		return Profile{}, err
	}
	defer unlock()
	p, err := s.Resolve(id)
	if err != nil {
		return Profile{}, err
	}
	p.Account = account
	return p, s.write(p)
}

// Remove deletes a profile and its credentials.
func (s *Store) Remove(identifier string) (Profile, error) {
	unlock, err := s.Lock()
	if err != nil {
		return Profile{}, err
	}
	defer unlock()
	p, err := s.Resolve(identifier)
	if err != nil {
		return Profile{}, err
	}
	dir, err := s.Dir(p)
	if err != nil {
		return Profile{}, err
	}
	return p, os.RemoveAll(dir)
}

// Settings are machine-specific launcher choices kept out of the code:
// <data-dir>/launcher.json.
type Settings struct {
	// RootBypassPeople run Claude with --permission-mode bypassPermissions
	// (and IS_SANDBOX=1) when launched as root.
	RootBypassPeople []string `json:"root_bypass_people,omitempty"`
}

func (s *Store) Settings() Settings {
	var out Settings
	data, err := os.ReadFile(filepath.Join(s.Root, "launcher.json"))
	if err == nil {
		_ = json.Unmarshal(data, &out)
	}
	return out
}
