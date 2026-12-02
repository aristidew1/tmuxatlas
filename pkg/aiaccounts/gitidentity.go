package aiaccounts

import (
	"context"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// ApplyGitIdentity gives the assistant and its tools the person's commit
// author, without touching the global or repository Git configuration. Empty
// names make Git refuse a commit instead of using the shared Linux account.
// It returns the warnings to show on stderr.
func ApplyGitIdentity(env *Env, s *Store, profile Profile) []string {
	var warnings []string
	id, ok, err := s.GitIdentityOf(profile.Person)
	if err != nil {
		warnings = append(warnings, err.Error())
		ok = false
	}
	name, email := "", ""
	if ok {
		name, email = id.Name, id.Email
	}
	for _, role := range []string{"AUTHOR", "COMMITTER"} {
		env.Set("GIT_"+role+"_NAME", name)
		env.Set("GIT_"+role+"_EMAIL", email)
	}
	// Tools reading `git config user.*` see the same identity; existing
	// runtime configuration entries are kept.
	count := 0
	if v, found := env.Get("GIT_CONFIG_COUNT"); found {
		count, _ = strconv.Atoi(v)
	}
	for _, kv := range [][2]string{{"user.name", name}, {"user.email", email}} {
		env.Set(fmt.Sprintf("GIT_CONFIG_KEY_%d", count), kv[0])
		env.Set(fmt.Sprintf("GIT_CONFIG_VALUE_%d", count), kv[1])
		count++
	}
	env.Set("GIT_CONFIG_COUNT", strconv.Itoa(count))
	target := profile.Person
	if target == "" {
		target = profile.Name
	}
	if !ok {
		msg := target + " : identité Git absente, commits bloqués. Configurez ai git-identity PERSONNE --name NOM --email EMAIL."
		if profile.Person == "" {
			msg += " Associez d'abord ce profil avec ai assign."
		}
		warnings = append(warnings, msg)
	}
	return append(warnings, applyGitHub(env, id, ok, target)...)
}

var githubToken = func(login string) string {
	gh, err := exec.LookPath("gh")
	if err != nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, gh, "auth", "token", "--hostname", "github.com", "--user", login).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// applyGitHub pins gh and SSH pushes to the person's GitHub account,
// whatever account gh has active.
func applyGitHub(env *Env, id GitIdentity, ok bool, target string) []string {
	for _, v := range []string{"GH_TOKEN", "GITHUB_TOKEN", "GH_ENTERPRISE_TOKEN", "GITHUB_ENTERPRISE_TOKEN", "GIT_SSH", "GIT_SSH_COMMAND"} {
		env.Unset(v)
	}
	if !ok || id.GitHub == "" {
		return nil
	}
	var warnings []string
	if token := githubToken(id.GitHub); token != "" {
		env.Set("GH_TOKEN", token)
	} else {
		// A wrong account is worse than a refusal.
		env.Set("GH_TOKEN", "absent-"+id.GitHub)
		warnings = append(warnings, fmt.Sprintf("%s : jeton GitHub de %s introuvable, gh bloqué. Connectez-le avec gh auth login (compte %s).", target, id.GitHub, id.GitHub))
	}
	if id.SSHKey != "" {
		env.Set("GIT_SSH_COMMAND", "ssh -i "+shellQuote(id.SSHKey)+" -o IdentitiesOnly=yes")
	} else {
		warnings = append(warnings, fmt.Sprintf("%s : aucune clé SSH associée à %s, les push SSH utilisent la clé par défaut.", target, id.GitHub))
	}
	return warnings
}

var shellSafe = regexp.MustCompile(`^[\w@%+=:,./-]+$`)

// shellQuote matches Python's shlex.quote.
func shellQuote(s string) string {
	if s == "" {
		return "''"
	}
	if shellSafe.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'"'"'`) + "'"
}
