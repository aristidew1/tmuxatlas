package aiaccounts

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// PersonOption is the tmux session option naming the session's default
// person (`ai use`). Each CLI also has its own option, set when a person is
// chosen for that CLI only: choosing Aris2 for Claude never switches Codex.
const PersonOption = "@ai-person"

// CLIOption is the per-CLI session option.
func CLIOption(provider string) string { return PersonOption + "-" + provider }

func allOptions() []string {
	out := []string{PersonOption}
	for _, name := range ProviderNames {
		out = append(out, CLIOption(name))
	}
	return out
}

// Session is the tmux session of the calling pane.
type Session struct {
	Tmux  []string // tmux command, with -S when a socket is given
	ID    string
	Group string
}

func (s *Session) run(args ...string) ([]byte, error) {
	cmd := exec.Command(s.Tmux[0], append(append([]string(nil), s.Tmux[1:]...), args...)...)
	return cmd.Output()
}

// CurrentSession is the calling pane's session, or nil outside tmux. With a
// socket, target names the session (tmux hooks).
func CurrentSession(socket, target string) *Session {
	tmux, err := exec.LookPath("tmux")
	if err != nil {
		return nil
	}
	command := []string{tmux}
	if socket != "" {
		command = append(command, "-S", socket)
	} else {
		if os.Getenv("TMUX") == "" {
			return nil
		}
		target = os.Getenv("TMUX_PANE")
	}
	if target == "" {
		return nil
	}
	s := &Session{Tmux: command}
	out, err := s.run("display-message", "-p", "-t", target, "#{session_id}\t#{session_group}")
	if err != nil {
		return nil
	}
	id, group, ok := strings.Cut(strings.TrimRight(string(out), "\n"), "\t")
	if !ok {
		return nil
	}
	s.ID, s.Group = id, group
	return s
}

type member struct{ id, value string }

// groupMembers lists the option value of this session and of the sessions
// sharing its windows, in tmux order.
func (s *Session) groupMembers(option string) []member {
	out, err := s.run("list-sessions", "-F", "#{session_id}\t#{session_group}\t#{"+option+"}")
	if err != nil {
		return nil
	}
	var members []member
	for _, line := range strings.Split(strings.TrimRight(string(out), "\n"), "\n") {
		parts := strings.SplitN(line, "\t", 3)
		if len(parts) != 3 {
			continue
		}
		if parts[0] == s.ID || (s.Group != "" && parts[1] == s.Group) {
			members = append(members, member{parts[0], parts[2]})
		}
	}
	return members
}

// value of option for this session; grouped client sessions, one per
// connection, do not inherit user options, so the group's value counts.
func (s *Session) value(option string) string {
	members := s.groupMembers(option)
	for _, m := range members {
		if m.id == s.ID && m.value != "" {
			return m.value
		}
	}
	for _, m := range members {
		if m.value != "" {
			return m.value
		}
	}
	return ""
}

// Bind sets (or clears, with "") the person of one CLI or the session default.
func (s *Session) Bind(person, provider string) error {
	option := PersonOption
	if provider != "" {
		option = CLIOption(provider)
	}
	for _, m := range s.groupMembers(option) {
		args := []string{"set-option", "-t", m.id, option, person}
		if person == "" {
			args = []string{"set-option", "-t", m.id, "-u", option}
		}
		if _, err := s.run(args...); err != nil {
			return fmt.Errorf("tmux set-option : %w", err)
		}
	}
	return nil
}

// Person of the session for a CLI: its own choice, else the session default
// when that person has a connected account for this CLI.
func (s *Session) Person(store *Store, provider string) string {
	if s == nil {
		return ""
	}
	if provider == "" {
		return s.value(PersonOption)
	}
	if person := s.value(CLIOption(provider)); person != "" {
		return person
	}
	person := s.value(PersonOption)
	if person == "" {
		return ""
	}
	if store == nil {
		return person
	}
	if p, ok := store.ForPerson(provider, person, nil); ok && store.Connected(p) {
		return person
	}
	return ""
}

// syncSession is the tmux session-created hook: a new client session joins
// its group's people.
func syncSession(socket, id string) error {
	s := CurrentSession(socket, id)
	if s == nil {
		return nil
	}
	for _, option := range allOptions() {
		person := s.value(option)
		if person == "" {
			continue
		}
		for _, m := range s.groupMembers(option) {
			if _, err := s.run("set-option", "-t", m.id, option, person); err != nil {
				return err
			}
		}
	}
	return nil
}

// TmuxSettings are the lines to add to ~/.tmux.conf.
func TmuxSettings() []string {
	hook := shellQuote(selfPath()) + " ai _sync '#{socket_path}' '#{session_id}'"
	var people strings.Builder
	for _, name := range ProviderNames {
		people.WriteString("#{?" + CLIOption(name) + "," + name + ":#{" + CLIOption(name) + "} ,}")
	}
	return []string{
		"set-hook -g 'session-created[42]' \"run-shell -b \\\"" + hook + "\\\"\"",
		"set -g status-left-length 80",
		"set -g status-left '[#{session_name}] #{?" + PersonOption + ",#[bold]#{" + PersonOption + "}#[default] ,}" + people.String() + "'",
	}
}
