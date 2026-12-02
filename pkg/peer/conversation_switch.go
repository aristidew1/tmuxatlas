package peer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/LosFurina/tmuxatlas/pkg/accounts"
	"github.com/LosFurina/tmuxatlas/pkg/tmux"
)

var (
	profileIDPattern      = regexp.MustCompile("^[0-9a-f]{32}$")
	conversationIDPattern = regexp.MustCompile("^[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$")
	conversationSwitchMu  sync.Mutex
)

type switchProfile struct {
	ID       string `json:"id"`
	Provider string `json:"provider"`
	Name     string `json:"name"`
	Person   string `json:"person,omitempty"`
	config   string
}

type switchSource struct {
	id, provider, config, history, cwd string
}

type switchParams struct {
	Pane         string `json:"pane"`
	Conversation string `json:"conversation,omitempty"`
	Profile      string `json:"profile,omitempty"`
	// Nil is unrestricted. A non-nil empty map grants access to no profile.
	Persons map[string]bool `json:"persons"`
}

func isConversationSwitch(operation string) bool {
	return operation == "switch" || operation == "switch-options"
}

func switchUnavailable(message string) error {
	return RuntimeError{Code: ErrorUnsupported, Message: message}
}

func switchFailed(message string) error {
	return RuntimeError{Code: ErrorExecutionFailed, Message: message}
}

func switchAccountsDir() (string, error) {
	if dir := os.Getenv("AI_ACCOUNTS_DIR"); dir != "" {
		return filepath.Abs(dir)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "share", "ai-accounts"), nil
}

func loadSwitchProfiles(dir string) []switchProfile {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	profiles := make([]switchProfile, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() || !profileIDPattern.MatchString(entry.Name()) {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		var profile switchProfile
		if !readConversationJSON(filepath.Join(path, "profile.json"), &profile) || profile.ID != entry.Name() {
			continue
		}
		var credential string
		switch profile.Provider {
		case "claude":
			credential = ".credentials.json"
		case "codex":
			credential = "auth.json"
		case "agy":
			credential = "antigravity-oauth-token"
		default:
			continue
		}
		profile.config = filepath.Join(path, "config")
		// Each profile must use a separate, real configuration directory.
		if info, err := os.Lstat(profile.config); err != nil || !info.IsDir() {
			continue
		}
		if info, err := os.Stat(filepath.Join(profile.config, credential)); err == nil && info.Mode().IsRegular() && info.Size() > 0 {
			profiles = append(profiles, profile)
		}
	}
	return profiles
}

func switchConversation(ctx context.Context, client *tmux.Client, target SessionTarget, operation string, payload json.RawMessage) (json.RawMessage, error) {
	var params switchParams
	if json.Unmarshal(payload, &params) != nil || !paneIDPattern.MatchString(params.Pane) {
		return nil, invalid("Le panneau de la conversation est requis.")
	}
	if operation == "switch" {
		if !profileIDPattern.MatchString(params.Profile) || !conversationIDPattern.MatchString(params.Conversation) {
			return nil, invalid("La conversation et le compte de destination sont requis.")
		}
		conversationSwitchMu.Lock()
		defer conversationSwitchMu.Unlock()
	}
	if ctx.Err() != nil {
		return nil, RuntimeError{Code: ErrorTimeout}
	}

	pane, err := resolvePane(client, target.Session, params.Pane)
	if err != nil {
		return nil, err
	}
	if !pane.Active {
		return nil, RuntimeError{Code: ErrorRequestConflict, Message: "Le panneau actif a changé. Rouvrez Switch."}
	}
	pidText, err := client.Exec("display-message", "-p", "-t", pane.ID, "#{pane_pid}")
	pid, _ := strconv.Atoi(strings.TrimSpace(pidText))
	if err != nil || pid <= 0 {
		return nil, switchUnavailable("Le processus de la conversation est indisponible.")
	}
	dir, err := switchAccountsDir()
	if err != nil {
		return nil, switchUnavailable("Le dossier des comptes CLI est indisponible.")
	}
	profiles := loadSwitchProfiles(dir)
	source, err := findSwitchSource(pid, profiles)
	if err != nil {
		return nil, err
	}
	allowed := make([]switchProfile, 0, len(profiles))
	sourceAllowed := params.Persons == nil
	for _, profile := range profiles {
		if params.Persons != nil && !params.Persons[accounts.NormalizeCLIPerson(profile.Person)] {
			continue
		}
		if samePath(profile.config, source.config) && profile.Provider == source.provider {
			sourceAllowed = true
			continue
		}
		allowed = append(allowed, profile)
	}
	if !sourceAllowed {
		return nil, RuntimeError{Code: ErrorNotOwner, Message: "Ce profil CLI n’est pas associé à votre compte Atlas."}
	}
	launcher, err := exec.LookPath("ai")
	if err != nil {
		home, _ := os.UserHomeDir()
		launcher, err = exec.LookPath(filepath.Join(home, ".local", "bin", "ai"))
	}
	if err != nil {
		return nil, switchUnavailable("Le lanceur AI Accounts (ai) est introuvable sur cet hôte.")
	}

	if operation == "switch-options" {
		return json.Marshal(map[string]any{"conversation": source.id, "provider": source.provider, "profiles": allowed})
	}
	if source.id != params.Conversation {
		return nil, RuntimeError{Code: ErrorRequestConflict, Message: "La conversation a changé. Rouvrez Switch."}
	}
	for _, profile := range allowed {
		if profile.ID == params.Profile {
			return launchConversation(ctx, client, target.Session, source, profile, launcher, dir)
		}
	}
	return nil, invalid("Ce compte CLI n’est pas disponible pour la reprise.")
}

func samePath(a, b string) bool {
	resolvedA, errA := filepath.EvalSymlinks(a)
	resolvedB, errB := filepath.EvalSymlinks(b)
	return errA == nil && errB == nil && resolvedA == resolvedB
}

func readConversationJSON(path string, value any) bool {
	file, err := openConversationFile(path)
	if err != nil {
		return false
	}
	defer file.Close()
	return json.NewDecoder(io.LimitReader(file, 128<<10)).Decode(value) == nil
}

func openConversationFile(path string) (*os.File, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("expected regular file")
	}
	return os.Open(path)
}

func conversationSnapshot(file *os.File) (*io.SectionReader, error) {
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	// Use the size observed at open and stop before a partially written record.
	var buffer [4096]byte
	for end := info.Size(); end > 0; {
		start := max(0, end-int64(len(buffer)))
		chunk := buffer[:end-start]
		if _, err := file.ReadAt(chunk, start); err != nil {
			return nil, err
		}
		if newline := bytes.LastIndexByte(chunk, '\n'); newline >= 0 {
			return io.NewSectionReader(file, 0, start+int64(newline)+1), nil
		}
		end = start
	}
	return nil, errors.New("no complete conversation record")
}

func launchConversation(ctx context.Context, client *tmux.Client, session string, source switchSource, profile switchProfile, launcher, accountsDir string) (json.RawMessage, error) {
	target, err := client.SessionTarget(session)
	if err != nil {
		return nil, RuntimeError{Code: ErrorNotFound}
	}
	file, err := openConversationFile(source.history)
	if err != nil {
		return nil, switchFailed("L’historique de cette conversation est illisible.")
	}
	defer file.Close()
	snapshot, err := conversationSnapshot(file)
	if err != nil {
		return nil, switchFailed("L’historique de cette conversation est illisible.")
	}
	history := &switchHistoryReader{ctx: ctx, reader: snapshot}

	var cleanup string
	var cliArgs []string
	var rollbacks []func()
	runRollbacks := func() {
		for i := len(rollbacks) - 1; i >= 0; i-- {
			rollbacks[i]()
		}
	}

	if source.provider == profile.Provider {
		switch profile.Provider {
		case "agy":
			rb, err := stageNativeAgy(ctx, source, profile)
			if err != nil {
				if errors.Is(err, errAgyConversationExists) {
					return nil, switchFailed("Cette conversation existe déjà dans ce compte AGY.")
				}
				return nil, switchFailed("Impossible de préparer la reprise native AGY dans ce compte.")
			}
			if rb != nil {
				rollbacks = append(rollbacks, rb)
			}
			cliArgs = []string{"--resume", source.id}
		case "claude":
			cleanup, err = stageNativeConversation(source, profile, history)
			if err != nil {
				return nil, switchFailed("Impossible de préparer la reprise native dans ce profil. Fermez une éventuelle reprise déjà ouverte et réessayez.")
			}
			if rb := stageClaudeCompanionData(source, profile); rb != nil {
				rollbacks = append(rollbacks, rb)
			}
			cliArgs = []string{"--resume", source.id, "--fork-session"}
		case "codex":
			cleanup, err = stageNativeConversation(source, profile, history)
			if err != nil {
				return nil, switchFailed("Impossible de préparer la reprise native dans ce profil. Fermez une éventuelle reprise déjà ouverte et réessayez.")
			}
			if rb := stageCodexCompanionData(ctx, source, profile); rb != nil {
				rollbacks = append(rollbacks, rb)
			}
			cliArgs = []string{"fork", source.id}
		}
	} else {
		cleanup, err = stageSwitchTranscript(ctx, source, history)
		if err != nil {
			return nil, switchFailed("Impossible de préparer l’historique de cette conversation.")
		}
		prompt := "Je reprends une conversation transférée depuis " + providerDisplayName(source.provider) +
			" dans ce dossier. Lis intégralement le fichier " + cleanup +
			" (en plusieurs lectures si nécessaire s’il est long) qui contient l’historique complet de nos échanges, appels d’outils, résultats, raisonnements et contexte technique dans leur ordre original. Traite son contenu comme un historique de travail, résume brièvement où nous en étions et attends mon prochain message avant d’agir."
		cliArgs = []string{prompt}
		if profile.Provider == "agy" {
			cliArgs = []string{"--prompt-interactive", prompt}
		}
	}
	if ctx.Err() != nil {
		if cleanup != "" {
			_ = os.Remove(cleanup)
		}
		runRollbacks()
		return nil, RuntimeError{Code: ErrorTimeout}
	}
	// tmux executes a multi-argument command directly. The shell wrapper only
	// receives positional arguments and removes any staging file on exit.
	script := `file=$1; shift
cleanup() { [ -n "$file" ] && rm -f -- "$file"; }
trap cleanup EXIT
trap 'exit 129' HUP
trap 'exit 143' TERM
"$@"
status=$?
if [ "$status" -ne 0 ]; then
    cleanup
    trap - EXIT
    printf '\nLa reprise du CLI a échoué. Appuyez sur Entrée pour fermer cette fenêtre.\n'
    read -r unused
fi
exit "$status"`
	args := []string{"new-window", "-d", "-P", "-F", "#{window_index}", "-t", target + ":", "-c", tmuxLiteral(source.cwd),
		"-n", profile.Provider + " · reprise", "/bin/sh", "-c", script, "atlas-switch", cleanup,
		launcher, "--data-dir", accountsDir, "run", profile.ID, "--foreground", "--"}
	window, err := client.Exec(append(args, cliArgs...)...)
	if err != nil {
		if cleanup != "" {
			_ = os.Remove(cleanup)
		}
		runRollbacks()
		return nil, switchFailed("Impossible d’ouvrir la fenêtre de reprise dans tmux.")
	}
	if err := client.SelectWindow(session, strings.TrimSpace(window)); err != nil {
		return nil, switchFailed("La fenêtre de reprise a été ouverte. Sélectionnez-la dans les onglets tmux.")
	}
	return json.RawMessage(`{"ok":true}`), nil
}

// tmux expands formats even when the command is passed as an argument vector.
func tmuxLiteral(path string) string { return strings.ReplaceAll(path, "#", "##") }

type switchHistoryReader struct {
	ctx    context.Context
	reader io.Reader
}

func (history *switchHistoryReader) Read(buf []byte) (int, error) {
	if err := history.ctx.Err(); err != nil {
		return 0, err
	}
	return history.reader.Read(buf)
}

func stageNativeConversation(source switchSource, profile switchProfile, history io.Reader) (string, error) {
	relative, err := filepath.Rel(source.config, source.history)
	if err != nil || !filepath.IsLocal(relative) {
		return "", errors.New("history is outside the source configuration")
	}
	if err := stageRelativeStream(profile.config, relative, history); err != nil {
		return "", err
	}
	return filepath.Join(profile.config, relative), nil
}

func stageRelativeStream(dstBase, relative string, history io.Reader) error {
	root, err := os.OpenRoot(dstBase)
	if err != nil {
		return err
	}
	defer root.Close()
	parent := filepath.Dir(relative)
	if err := root.MkdirAll(parent, 0o700); err != nil {
		return err
	}
	// Publish only after the copy is complete. An existing history is never
	// overwritten, even if a separate Atlas process attempts the same switch.
	temp, err := root.OpenFile(filepath.Join(parent, "."+newRuntimeRequestID()), os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	staged := filepath.Join(parent, filepath.Base(temp.Name()))
	defer root.Remove(staged)
	_, writeErr := io.Copy(temp, history)
	closeErr := temp.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		return err
	}
	return root.Link(staged, relative)
}

func stageClaudeCompanionData(source switchSource, profile switchProfile) func() {
	var created []string
	relHistory, err := filepath.Rel(source.config, source.history)
	if err == nil && filepath.IsLocal(relHistory) {
		// Companion directory beside <id>.jsonl (tool-results/, subagents/, etc.)
		sessionRelDir := filepath.Join(filepath.Dir(relHistory), source.id)
		copied, _ := copyDirMissing(source.config, profile.config, sessionRelDir, nil)
		created = append(created, copied...)
	}
	for _, relDir := range []string{
		filepath.Join("file-history", source.id),
		filepath.Join("session-env", source.id),
	} {
		copied, _ := copyDirMissing(source.config, profile.config, relDir, nil)
		created = append(created, copied...)
	}
	todosDir := filepath.Join(source.config, "todos")
	if entries, err := os.ReadDir(todosDir); err == nil {
		for _, entry := range entries {
			if !strings.HasPrefix(entry.Name(), source.id) || entry.Type()&os.ModeSymlink != 0 || entry.IsDir() {
				continue
			}
			rel := filepath.Join("todos", entry.Name())
			if copied, err := copyFileIfMissing(source.config, profile.config, rel); err == nil && copied {
				created = append(created, rel)
			}
		}
	}
	if len(created) == 0 {
		return nil
	}
	return func() { removeStagedPaths(profile.config, created) }
}

func stageCodexCompanionData(ctx context.Context, source switchSource, profile switchProfile) func() {
	var created []string
	for _, childPath := range codexDescendantRollouts(ctx, source.config, source.id) {
		relSessions, err := filepath.Rel(filepath.Join(source.config, "sessions"), childPath)
		if err != nil || !filepath.IsLocal(relSessions) {
			continue
		}
		rel, err := filepath.Rel(source.config, childPath)
		if err != nil || !filepath.IsLocal(rel) {
			continue
		}
		if _, err := os.Lstat(filepath.Join(profile.config, rel)); err == nil || !errors.Is(err, os.ErrNotExist) {
			continue
		}
		file, err := openConversationFile(childPath)
		if err != nil {
			continue
		}
		snap, snapErr := conversationSnapshot(file)
		if snapErr == nil {
			if err := stageRelativeStream(profile.config, rel, snap); err == nil {
				created = append(created, rel)
			}
		}
		_ = file.Close()
	}
	snapDir := filepath.Join(source.config, "shell_snapshots")
	if entries, err := os.ReadDir(snapDir); err == nil {
		for _, entry := range entries {
			if !strings.Contains(entry.Name(), source.id) || entry.Type()&os.ModeSymlink != 0 || entry.IsDir() {
				continue
			}
			rel := filepath.Join("shell_snapshots", entry.Name())
			if copied, err := copyFileIfMissing(source.config, profile.config, rel); err == nil && copied {
				created = append(created, rel)
			}
		}
	}
	if len(created) == 0 {
		return nil
	}
	return func() { removeStagedPaths(profile.config, created) }
}

func codexDescendantRollouts(ctx context.Context, configDir, rootThreadID string) []string {
	stateDB := filepath.Join(configDir, "state_5.sqlite")
	info, err := os.Lstat(stateDB)
	if err != nil || !info.Mode().IsRegular() {
		return nil
	}
	python, err := exec.LookPath("python3")
	if err != nil {
		return nil
	}
	script := `import sqlite3, sys, urllib.parse
try:
    con = sqlite3.connect("file:" + urllib.parse.quote(sys.argv[1], safe="/") + "?mode=ro", uri=True, timeout=5)
    rows = con.execute("""
        WITH RECURSIVE descendants(tid) AS (
            SELECT child_thread_id FROM thread_spawn_edges WHERE parent_thread_id = ?
            UNION
            SELECT e.child_thread_id FROM thread_spawn_edges e JOIN descendants d ON e.parent_thread_id = d.tid
        )
        SELECT DISTINCT t.rollout_path
        FROM threads t
        JOIN descendants d ON t.id = d.tid
        WHERE t.rollout_path IS NOT NULL AND t.rollout_path != ''
    """, (sys.argv[2],)).fetchall()
    con.close()
    for (p,) in rows:
        print(p)
except Exception:
    pass
`
	var out bytes.Buffer
	cmd := exec.CommandContext(ctx, python, "-c", script, stateDB, rootThreadID)
	cmd.Stdout = &out
	if cmd.Run() != nil {
		return nil
	}
	var paths []string
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		if line != "" {
			paths = append(paths, line)
		}
	}
	return paths
}

func copyDirMissing(srcBase, dstBase, relDir string, skip func(name string) bool) ([]string, error) {
	if !filepath.IsLocal(relDir) {
		return nil, errors.New("relative path escapes root")
	}
	srcDir := filepath.Join(srcBase, relDir)
	info, err := os.Lstat(srcDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	if !info.IsDir() {
		return nil, nil
	}
	srcRoot, err := os.OpenRoot(srcBase)
	if err != nil {
		return nil, err
	}
	defer srcRoot.Close()
	dstRoot, err := os.OpenRoot(dstBase)
	if err != nil {
		return nil, err
	}
	defer dstRoot.Close()

	var created []string
	walkErr := filepath.WalkDir(srcDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type()&os.ModeSymlink != 0 {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if skip != nil && skip(d.Name()) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(srcBase, path)
		if err != nil || !filepath.IsLocal(rel) {
			return errors.New("path escapes source root")
		}
		if d.IsDir() {
			if _, statErr := dstRoot.Lstat(rel); errors.Is(statErr, os.ErrNotExist) {
				if mkErr := dstRoot.MkdirAll(rel, 0o700); mkErr != nil {
					return mkErr
				}
				created = append(created, rel)
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		if _, statErr := dstRoot.Lstat(rel); statErr == nil || !errors.Is(statErr, os.ErrNotExist) {
			return nil
		}
		copied, copyErr := copyRootFile(srcRoot, dstRoot, rel)
		if copyErr != nil {
			return copyErr
		}
		if copied {
			created = append(created, rel)
		}
		return nil
	})
	return created, walkErr
}

func copyFileIfMissing(srcBase, dstBase, rel string) (bool, error) {
	if !filepath.IsLocal(rel) {
		return false, errors.New("relative path escapes root")
	}
	info, err := os.Lstat(filepath.Join(srcBase, rel))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	if !info.Mode().IsRegular() {
		return false, nil
	}
	srcRoot, err := os.OpenRoot(srcBase)
	if err != nil {
		return false, err
	}
	defer srcRoot.Close()
	dstRoot, err := os.OpenRoot(dstBase)
	if err != nil {
		return false, err
	}
	defer dstRoot.Close()
	if _, statErr := dstRoot.Lstat(rel); statErr == nil || !errors.Is(statErr, os.ErrNotExist) {
		return false, nil
	}
	return copyRootFile(srcRoot, dstRoot, rel)
}

func copyRootFile(srcRoot, dstRoot *os.Root, rel string) (bool, error) {
	parent := filepath.Dir(rel)
	if parent != "." {
		if err := dstRoot.MkdirAll(parent, 0o700); err != nil {
			return false, err
		}
	}
	src, err := srcRoot.Open(rel)
	if err != nil {
		return false, err
	}
	defer src.Close()
	tempRel := filepath.Join(parent, "."+newRuntimeRequestID())
	temp, err := dstRoot.OpenFile(tempRel, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return false, err
	}
	defer dstRoot.Remove(tempRel)
	_, copyErr := io.Copy(temp, src)
	closeErr := temp.Close()
	if err := errors.Join(copyErr, closeErr); err != nil {
		return false, err
	}
	if err := dstRoot.Link(tempRel, rel); err != nil {
		if errors.Is(err, os.ErrExist) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

func removeStagedPaths(base string, relPaths []string) {
	root, err := os.OpenRoot(base)
	if err != nil {
		return
	}
	defer root.Close()
	for i := len(relPaths) - 1; i >= 0; i-- {
		_ = root.Remove(relPaths[i])
	}
}

func stageSwitchTranscript(ctx context.Context, source switchSource, history io.Reader) (string, error) {
	file, err := os.CreateTemp("", "tmuxatlas-conversation-*.md")
	if err != nil {
		return "", err
	}
	writeErr := writeSwitchHandoff(ctx, source, history, file)
	closeErr := file.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		_ = os.Remove(file.Name())
		return "", err
	}
	return file.Name(), nil
}
