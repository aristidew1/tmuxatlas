package peer

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

var errAgyConversationExists = errors.New("cette conversation existe déjà dans ce compte AGY")

func agySwitchSource(proc, home, cwd string, profiles []switchProfile) switchSource {
	if !filepath.IsAbs(home) {
		return switchSource{}
	}
	// AI Accounts bind-mounts a profile over this directory in the AGY
	// process's private mount namespace. Match its inode to the host profile.
	config := filepath.Join(proc, "root", home, ".gemini", "antigravity-cli")
	info, err := os.Stat(config)
	if err != nil || !info.IsDir() {
		return switchSource{}
	}
	for _, profile := range profiles {
		if profile.Provider != "agy" {
			continue
		}
		if stat, err := os.Stat(profile.config); err == nil && os.SameFile(info, stat) {
			config = profile.config
			break
		}
	}

	// A workspace can have several simultaneous AGY conversations. Read the
	// foreground process's open presence file, never the workspace's last ID.
	presence := agyOpenConversations(proc, config, "presence", ".lock")
	if len(presence) == 0 {
		// Some CLI versions hold the active database open without a presence lock.
		presence = agyOpenConversations(proc, config, "conversations", ".db")
	}
	if len(presence) != 1 {
		return switchSource{}
	}
	id := presence[0]
	var history string
	for _, name := range []string{"transcript_full.jsonl", "transcript.jsonl"} {
		candidate := filepath.Join(config, "brain", id, ".system_generated", "logs", name)
		if info, err := os.Lstat(candidate); err == nil && info.Mode().IsRegular() && info.Size() > 0 {
			history = candidate
			break
		}
	}
	if history == "" {
		return switchSource{}
	}
	return switchSource{id: id, provider: "agy", config: config, history: history, cwd: cwd}
}

func agyOpenConversations(proc, config, folder, suffix string) []string {
	fdDir := filepath.Join(proc, "fd")
	entries, _ := os.ReadDir(fdDir)
	var ids []string
	seen := map[string]bool{}
	for _, entry := range entries {
		fd := filepath.Join(fdDir, entry.Name())
		path, err := os.Readlink(fd)
		if err != nil || filepath.Base(filepath.Dir(path)) != folder || !strings.HasSuffix(path, suffix) {
			continue
		}
		name := filepath.Base(path)
		id := strings.TrimSuffix(name, suffix)
		if seen[id] || !conversationIDPattern.MatchString(id) {
			continue
		}
		// Namespace symlinks can show either the mount target or the profile
		// path. The descriptor must refer to this profile's actual file.
		file, fileErr := os.Stat(fd)
		expected, expectedErr := os.Stat(filepath.Join(config, folder, name))
		if fileErr == nil && expectedErr == nil && os.SameFile(file, expected) {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	return ids
}

func stageNativeAgy(ctx context.Context, source switchSource, profile switchProfile) (func(), error) {
	srcDB := filepath.Join(source.config, "conversations", source.id+".db")
	srcInfo, err := os.Lstat(srcDB)
	if err != nil || !srcInfo.Mode().IsRegular() {
		return nil, errors.New("base AGY source introuvable")
	}
	dstDBRel := filepath.Join("conversations", source.id+".db")
	dstDB := filepath.Join(profile.config, dstDBRel)
	if _, err := os.Lstat(dstDB); err == nil || !errors.Is(err, os.ErrNotExist) {
		return nil, errAgyConversationExists
	}
	dstRoot, err := os.OpenRoot(profile.config)
	if err != nil {
		return nil, err
	}
	defer dstRoot.Close()
	for _, dir := range []string{"conversations", "brain", "annotations"} {
		if err := dstRoot.MkdirAll(dir, 0o700); err != nil {
			return nil, err
		}
	}

	tempRel := filepath.Join("conversations", "."+newRuntimeRequestID()+".db")
	tempAbs := filepath.Join(profile.config, tempRel)
	if err := snapshotAgyDatabase(ctx, srcDB, tempAbs); err != nil {
		_ = dstRoot.Remove(tempRel)
		return nil, err
	}
	defer dstRoot.Remove(tempRel)
	_ = os.Chmod(tempAbs, 0o600)
	if err := dstRoot.Link(tempRel, dstDBRel); err != nil {
		return nil, err
	}

	created := []string{dstDBRel}
	rollback := func() {
		removeStagedPaths(profile.config, created)
	}

	brainRel := filepath.Join("brain", source.id)
	if _, err := os.Lstat(filepath.Join(source.config, brainRel)); err == nil {
		copied, err := copyDirMissing(source.config, profile.config, brainRel, func(name string) bool {
			return strings.HasSuffix(name, ".lock")
		})
		created = append(created, copied...)
		if err != nil {
			rollback()
			return nil, err
		}
	}

	annRel := filepath.Join("annotations", source.id+".pbtxt")
	if copiedAnn, err := copyFileIfMissing(source.config, profile.config, annRel); err != nil {
		rollback()
		return nil, err
	} else if copiedAnn {
		created = append(created, annRel)
	}

	// Best-effort copy of conversation summary metadata if both DBs already exist.
	copyAgySummaryRow(ctx, source.config, profile.config, source.id)
	return rollback, nil
}

func snapshotAgyDatabase(ctx context.Context, srcDB, dstTemp string) error {
	var header [16]byte
	file, err := openConversationFile(srcDB)
	if err != nil {
		return err
	}
	n, readErr := file.Read(header[:])
	_ = file.Close()
	if readErr != nil && n == 0 {
		return readErr
	}
	if string(header[:n]) == "SQLite format 3\x00" {
		python, err := exec.LookPath("python3")
		if err != nil {
			return errors.New("python3 requis pour sauvegarder la base AGY")
		}
		script := `import sqlite3, sys, urllib.parse
src_uri = "file:" + urllib.parse.quote(sys.argv[1], safe="/") + "?mode=ro"
src = sqlite3.connect(src_uri, uri=True, timeout=10)
try:
    dst = sqlite3.connect(sys.argv[2])
    try:
        src.backup(dst)
    finally:
        dst.close()
finally:
    src.close()
`
		return exec.CommandContext(ctx, python, "-c", script, srcDB, dstTemp).Run()
	}
	// Non-SQLite fallback (e.g., synthetic file fixture in unit tests).
	raw, err := os.ReadFile(srcDB)
	if err != nil {
		return err
	}
	return os.WriteFile(dstTemp, raw, 0o600)
}

func copyAgySummaryRow(ctx context.Context, srcConfig, dstConfig, id string) {
	srcSum := filepath.Join(srcConfig, "conversation_summaries.db")
	dstSum := filepath.Join(dstConfig, "conversation_summaries.db")
	if sInfo, err := os.Lstat(srcSum); err != nil || !sInfo.Mode().IsRegular() {
		return
	}
	if dInfo, err := os.Lstat(dstSum); err != nil || !dInfo.Mode().IsRegular() {
		return
	}
	python, err := exec.LookPath("python3")
	if err != nil {
		return
	}
	script := `import sqlite3, sys, urllib.parse
try:
    src = sqlite3.connect("file:" + urllib.parse.quote(sys.argv[1], safe="/") + "?mode=ro", uri=True, timeout=5)
    dst = sqlite3.connect(sys.argv[2], timeout=5)
    src_cols = [r[1] for r in src.execute("PRAGMA table_info(conversation_summaries)")]
    dst_cols = set(r[1] for r in dst.execute("PRAGMA table_info(conversation_summaries)"))
    cols = [c for c in src_cols if c in dst_cols]
    if cols:
        col_list = ",".join(f'"{c}"' for c in cols)
        row = src.execute(f"SELECT {col_list} FROM conversation_summaries WHERE conversation_id = ?", (sys.argv[3],)).fetchone()
        if row is not None:
            placeholders = ",".join("?" for _ in cols)
            dst.execute(f"INSERT OR IGNORE INTO conversation_summaries ({col_list}) VALUES ({placeholders})", row)
            dst.commit()
    src.close()
    dst.close()
except Exception:
    pass
`
	_ = exec.CommandContext(ctx, python, "-c", script, srcSum, dstSum, id).Run()
}

func agyHandoffEvents(line []byte, seenFiles map[string]bool, touched *[]string, model *string) []handoffEvent {
	var record struct {
		Type      string `json:"type"`
		Source    string `json:"source"`
		Status    string `json:"status"`
		Model     string `json:"model"`
		Content   string `json:"content"`
		Thinking  string `json:"thinking"`
		ToolCalls []struct {
			Name string          `json:"name"`
			Args json.RawMessage `json:"args"`
		} `json:"tool_calls"`
	}
	if json.Unmarshal(line, &record) != nil || record.Status != "DONE" {
		return nil
	}
	if record.Model != "" {
		*model = record.Model
	}
	switch {
	case record.Type == "USER_INPUT" && record.Source == "USER_EXPLICIT":
		text := cleanAgyUserInput(record.Content)
		if text == "" {
			return nil
		}
		return []handoffEvent{{Kind: handoffUser, Text: text}}
	case record.Type == "PLANNER_RESPONSE" && record.Source == "MODEL":
		var events []handoffEvent
		if th := strings.TrimSpace(record.Thinking); th != "" {
			events = append(events, handoffEvent{Kind: handoffThinking, Text: th})
		}
		for _, tc := range record.ToolCalls {
			addTouchedFilesFromJSON(tc.Args, seenFiles, touched)
			events = append(events, handoffEvent{
				Kind:     handoffToolCall,
				ToolName: tc.Name,
				Text:     compactJSON(tc.Args),
			})
		}
		if c := strings.TrimSpace(record.Content); c != "" {
			events = append(events, handoffEvent{Kind: handoffAssistant, Text: c})
		}
		return events
	case record.Type == "GENERIC" && record.Source == "MODEL":
		c := strings.TrimSpace(record.Content)
		if c == "" {
			return nil
		}
		return []handoffEvent{{
			Kind:    handoffToolResult,
			IsError: hasNonZeroExitCode(c),
			Text:    c,
		}}
	default:
		return nil
	}
}

func cleanAgyUserInput(raw string) string {
	s := strings.TrimSpace(raw)
	if start := strings.Index(s, "<USER_REQUEST>"); start >= 0 {
		rest := s[start+len("<USER_REQUEST>"):]
		if end := strings.Index(rest, "</USER_REQUEST>"); end >= 0 {
			return strings.TrimSpace(rest[:end])
		}
	}
	for _, tag := range []string{"ADDITIONAL_METADATA", "USER_SETTINGS_CHANGE"} {
		openTag, closeTag := "<"+tag+">", "</"+tag+">"
		for {
			start := strings.Index(s, openTag)
			if start < 0 {
				break
			}
			end := strings.Index(s[start:], closeTag)
			if end < 0 {
				break
			}
			s = strings.TrimSpace(s[:start] + s[start+end+len(closeTag):])
		}
	}
	return s
}
