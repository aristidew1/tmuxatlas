package peer

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/LosFurina/tmuxatlas/pkg/tmux"
)

func TestConversationSwitchFromForegroundCodexAndAgy(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("requires Linux process information")
	}
	client := isolatedTmux(t)
	t.Setenv("TMPDIR", t.TempDir())
	dir := os.Getenv("AI_ACCOUNTS_DIR")
	const (
		sourceID    = "11111111111111111111111111111111"
		codexID     = "22222222222222222222222222222222"
		claudeID    = "33333333333333333333333333333333"
		agyID       = "44444444444444444444444444444444"
		agyTargetID = "55555555555555555555555555555555"
		claudeSrcID = "66666666666666666666666666666666"
		thread      = "6789aaaa-bbbb-7ccc-8ddd-0123456789ab"
		childThread = "6789aaaa-bbbb-7ccc-8ddd-0123456789ad"
		agyThread   = "6789aaaa-bbbb-7ccc-8ddd-0123456789ac"
		claudeThread = "6789aaaa-bbbb-7ccc-8ddd-0123456789ae"
	)
	profile := func(id, provider, person, credential string) string {
		t.Helper()
		base := filepath.Join(dir, id)
		config := filepath.Join(base, "config")
		if err := os.MkdirAll(config, 0o700); err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(switchProfile{ID: id, Provider: provider, Name: person, Person: person})
		writeSwitchFixture(t, filepath.Join(base, "profile.json"), string(raw))
		writeSwitchFixture(t, filepath.Join(config, credential), "fixture")
		return config
	}
	sourceConfig := profile(sourceID, "codex", "Alice", "auth.json")
	targetConfig := profile(codexID, "codex", "Alice secondaire", "auth.json")
	claudeTargetConfig := profile(claudeID, "claude", "Bob", ".credentials.json")
	claudeSrcConfig := profile(claudeSrcID, "claude", "Bob source", ".credentials.json")
	agyConfig := profile(agyID, "agy", "Bob", "antigravity-oauth-token")
	agyTargetConfig := profile(agyTargetID, "agy", "Bob bis", "antigravity-oauth-token")

	relative := filepath.Join("sessions", "2026", "10", "20", "rollout-2026-10-20T12-00-00-"+thread+".jsonl")
	rollout := filepath.Join(sourceConfig, relative)
	childRelative := filepath.Join("sessions", "2026", "10", "20", "rollout-2026-10-20T12-01-00-"+childThread+".jsonl")
	childRollout := filepath.Join(sourceConfig, childRelative)
	for _, p := range []string{rollout, childRollout} {
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	history := `{"type":"session_meta","payload":{"id":"` + thread + `","source":"cli","cwd":"/tmp/demo"}}
{"type":"turn_context","payload":{"model":"gpt-5-codex","cwd":"/tmp/demo"}}
{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"<environment_context>\n  <cwd>/tmp/demo</cwd>\n</environment_context>"}]}}
{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"Question A"}]}}
{"type":"response_item","payload":{"type":"reasoning","summary":[{"type":"summary_text","text":"Analyse rapide"}],"encrypted_content":"SECRET_BLOB"}}
{"type":"response_item","payload":{"type":"custom_tool_call","name":"exec","call_id":"c1","input":"{\"path\":\"main.go\"}"}}
{"type":"response_item","payload":{"type":"custom_tool_call_output","call_id":"c1","output":[{"type":"input_text","text":"Sortie outil main.go"}]}}
{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"Réponse B"}]}}
`
	childHistory := `{"type":"session_meta","payload":{"id":"` + childThread + `","source":{"subagent":"review"}}}` + "\n"
	writeSwitchFixture(t, rollout, history)
	writeSwitchFixture(t, childRollout, childHistory)
	snapRel := filepath.Join("shell_snapshots", thread+".sh")
	if err := os.MkdirAll(filepath.Join(sourceConfig, "shell_snapshots"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeSwitchFixture(t, filepath.Join(sourceConfig, snapRel), "export TEST_SNAP=1\n")

	if python, err := exec.LookPath("python3"); err == nil {
		script := `import sqlite3, sys
con = sqlite3.connect(sys.argv[1])
con.execute("CREATE TABLE threads (id TEXT PRIMARY KEY, rollout_path TEXT)")
con.execute("CREATE TABLE thread_spawn_edges (parent_thread_id TEXT, child_thread_id TEXT)")
con.execute("INSERT INTO threads VALUES (?, ?)", (sys.argv[2], sys.argv[3]))
con.execute("INSERT INTO threads VALUES (?, ?)", (sys.argv[4], sys.argv[5]))
con.execute("INSERT INTO thread_spawn_edges VALUES (?, ?)", (sys.argv[2], sys.argv[4]))
con.commit()
con.close()
`
		if out, err := exec.Command(python, "-c", script, filepath.Join(sourceConfig, "state_5.sqlite"), thread, rollout, childThread, childRollout).CombinedOutput(); err != nil {
			t.Fatalf("seed codex state db: %v: %s", err, out)
		}
	}

	bin := t.TempDir()
	launcher := filepath.Join(bin, "ai")
	writeSwitchFixture(t, launcher, "#!/bin/sh\n"+
		"printf 'cwd=%s\\n' \"$PWD\"\n"+
		"printf 'arg=%s\\n' \"$@\"\n"+
		`prompt=$7; if [ "$prompt" = --prompt-interactive ]; then prompt=$8; fi
case "$prompt" in *tmuxatlas-conversation-*) file=${prompt#*Lis intégralement le fichier }; file=${file%% \(en plusieurs*}; cat "$file";; esac`+"\n"+
		"read -r end\n")
	if err := os.Chmod(launcher, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	cwd := filepath.Join(t.TempDir(), "project # and space")
	if err := os.Mkdir(cwd, 0o700); err != nil {
		t.Fatal(err)
	}
	mustExec(t, client, "new-session", "-d", "-s", "switch-test", "-c", tmuxLiteral(cwd),
		"-e", "CODEX_HOME="+sourceConfig, "-e", "ROLLOUT="+rollout, "-e", "SUBAGENT="+childRollout,
		"/bin/bash", "-c", `exec 8<"$ROLLOUT" 9<"$SUBAGENT"; echo source-ready; exec -a codex /bin/sleep 60`)
	pane := strings.TrimSpace(mustExec(t, client, "display-message", "-p", "-t", "=switch-test:", "#{pane_id}"))
	waitForText(t, client, pane, "source-ready")

	var options struct {
		Conversation string          `json:"conversation"`
		Profiles     []switchProfile `json:"profiles"`
	}
	persons := map[string]bool{"alice": true, "alice secondaire": true}
	raw, err := runExec(t, client, "switch-options", "switch-test", switchParams{Pane: pane, Persons: persons})
	if err != nil || json.Unmarshal(raw, &options) != nil {
		t.Fatalf("switch options: %s, %v", raw, err)
	}
	if options.Conversation != thread || len(options.Profiles) != 1 || options.Profiles[0].ID != codexID {
		t.Fatalf("unexpected switch options: %+v", options)
	}
	restricted := switchParams{Pane: pane, Conversation: thread, Profile: claudeID, Persons: persons}
	if _, err := runExec(t, client, "switch", "switch-test", restricted); err == nil {
		t.Fatal("accepted an unassigned destination")
	}
	stale := switchParams{Pane: pane, Conversation: "12345678-abcd-efab-1234-0123456789ab", Profile: codexID}
	_, err = runExec(t, client, "switch", "switch-test", stale)
	var conflict RuntimeError
	if !errors.As(err, &conflict) || conflict.Code != ErrorRequestConflict {
		t.Fatalf("stale conversation: %v", err)
	}
	if _, err := runExec(t, client, "switch", "switch-test", switchParams{Pane: pane, Conversation: thread, Profile: codexID, Persons: persons}); err != nil {
		t.Fatal(err)
	}
	activePane := func() string {
		return strings.TrimSpace(mustExec(t, client, "display-message", "-p", "-t", "=switch-test:", "#{pane_id}"))
	}
	nativePane := activePane()
	if nativePane == pane {
		t.Fatal("the resumed window did not become active")
	}
	waitForText(t, client, nativePane, "arg=fork")
	waitForText(t, client, nativePane, "arg="+thread)
	waitForText(t, client, nativePane, "cwd="+cwd)
	copied, err := os.ReadFile(filepath.Join(targetConfig, relative))
	if err != nil || string(copied) != history {
		t.Fatalf("native history copy differs: %v", err)
	}
	if copiedChild, err := os.ReadFile(filepath.Join(targetConfig, childRelative)); err != nil || string(copiedChild) != childHistory {
		t.Fatalf("child subagent rollout missing: %v", err)
	}
	if copiedSnap, err := os.ReadFile(filepath.Join(targetConfig, snapRel)); err != nil || string(copiedSnap) != "export TEST_SNAP=1\n" {
		t.Fatalf("shell snapshot missing: %v", err)
	}

	mustExec(t, client, "select-window", "-t", "=switch-test:0")
	if _, err := runExec(t, client, "switch", "switch-test", switchParams{Pane: pane, Conversation: thread, Profile: claudeID}); err != nil {
		t.Fatal(err)
	}
	crossPane := activePane()
	waitForText(t, client, crossPane, "Réponse B")
	crossOut := capturePaneFull(t, client, crossPane)
	for _, want := range []string{"Question A", "Sortie outil main.go", "Analyse rapide", "gpt-5-codex", "main.go"} {
		if !strings.Contains(crossOut, want) {
			t.Fatalf("cross-CLI output missing %q:\n%s", want, crossOut)
		}
	}
	if strings.Contains(crossOut, "SECRET_BLOB") || strings.Contains(crossOut, "<environment_context>") {
		t.Fatalf("cross-CLI output leaked internal codex blobs:\n%s", crossOut)
	}
	waitForText(t, client, pane, "source-ready")

	mustExec(t, client, "select-window", "-t", "=switch-test:0")
	if _, err := runExec(t, client, "switch", "switch-test", switchParams{Pane: pane, Conversation: thread, Profile: agyID}); err != nil {
		t.Fatal(err)
	}
	agyPane := activePane()
	waitForText(t, client, agyPane, "Réponse B")
	agyCrossOut := capturePaneFull(t, client, agyPane)
	for _, want := range []string{"arg=" + agyID, "arg=--prompt-interactive", "Réponse B"} {
		if !strings.Contains(agyCrossOut, want) {
			t.Fatalf("AGY cross-CLI pane missing %q:\n%s", want, agyCrossOut)
		}
	}

	// Claude -> Claude native switch should also copy companion directories.
	claudeProject := filepath.Join(claudeSrcConfig, "projects", "-tmp-demo")
	claudeCompanion := filepath.Join(claudeProject, claudeThread, "tool-results")
	claudeFileHistory := filepath.Join(claudeSrcConfig, "file-history", claudeThread)
	claudeSessionEnv := filepath.Join(claudeSrcConfig, "session-env", claudeThread)
	claudeSessionsDir := filepath.Join(claudeSrcConfig, "sessions")
	for _, d := range []string{claudeCompanion, claudeFileHistory, claudeSessionEnv, claudeSessionsDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	writeSwitchFixture(t, filepath.Join(claudeProject, claudeThread+".jsonl"), `{"type":"user","message":{"role":"user","content":"Salut Claude"}}`+"\n")
	writeSwitchFixture(t, filepath.Join(claudeCompanion, "res1.txt"), "tool-result-payload")
	writeSwitchFixture(t, filepath.Join(claudeFileHistory, "hash@v1"), "file-backup-payload")
	writeSwitchFixture(t, filepath.Join(claudeSessionEnv, "env.sh"), "FOO=bar")
	claudeTargetSource := switchSource{
		id:       claudeThread,
		provider: "claude",
		config:   claudeSrcConfig,
		history:  filepath.Join(claudeProject, claudeThread+".jsonl"),
		cwd:      cwd,
	}
	rb := stageClaudeCompanionData(claudeTargetSource, switchProfile{ID: claudeID, Provider: "claude", config: claudeTargetConfig})
	if rb == nil {
		t.Fatal("expected rollback callback for Claude companion data")
	}
	if got, err := os.ReadFile(filepath.Join(claudeTargetConfig, "projects", "-tmp-demo", claudeThread, "tool-results", "res1.txt")); err != nil || string(got) != "tool-result-payload" {
		t.Fatalf("claude tool-results not copied: %v", err)
	}
	if got, err := os.ReadFile(filepath.Join(claudeTargetConfig, "file-history", claudeThread, "hash@v1")); err != nil || string(got) != "file-backup-payload" {
		t.Fatalf("claude file-history not copied: %v", err)
	}

	// AGY -> AGY native switch + cross-CLI from AGY preferring transcript_full.jsonl and artifacts.
	home := t.TempDir()
	if err := os.Mkdir(filepath.Join(home, ".gemini"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(agyConfig, filepath.Join(home, ".gemini", "antigravity-cli")); err != nil {
		t.Fatal(err)
	}
	lock := filepath.Join(agyConfig, "presence", agyThread+".lock")
	agyCompact := filepath.Join(agyConfig, "brain", agyThread, ".system_generated", "logs", "transcript.jsonl")
	agyFull := filepath.Join(agyConfig, "brain", agyThread, ".system_generated", "logs", "transcript_full.jsonl")
	agyArtifact := filepath.Join(agyConfig, "brain", agyThread, "plan.md")
	agyDB := filepath.Join(agyConfig, "conversations", agyThread+".db")
	agyAnnotation := filepath.Join(agyConfig, "annotations", agyThread+".pbtxt")
	for _, dirPath := range []string{filepath.Dir(lock), filepath.Dir(agyFull), filepath.Dir(agyDB), filepath.Dir(agyAnnotation)} {
		if err := os.MkdirAll(dirPath, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	writeSwitchFixture(t, lock, "")
	writeSwitchFixture(t, agyCompact, `{"type":"USER_INPUT","source":"USER_EXPLICIT","status":"DONE","content":"Compact only"}`+"\n")
	writeSwitchFixture(t, agyFull, `{"type":"USER_INPUT","source":"USER_EXPLICIT","status":"DONE","content":"<USER_REQUEST>\nQuestion AGY complète\n</USER_REQUEST>\n<ADDITIONAL_METADATA>\nignore\n</ADDITIONAL_METADATA>"}
{"type":"PLANNER_RESPONSE","source":"MODEL","status":"DONE","thinking":"Pensée AGY","tool_calls":[{"name":"read_file","args":{"Path":"app.go"}}],"content":"Réponse AGY complète"}
{"type":"GENERIC","source":"MODEL","status":"DONE","content":"Contenu complet lu depuis app.go"}
{"type":"SYSTEM_MESSAGE","source":"SYSTEM","status":"DONE","content":"Contexte système secret"}
`)
	writeSwitchFixture(t, agyArtifact, "# Plan AGY\n- Étape 1\n")
	writeSwitchFixture(t, agyAnnotation, `title:"Mon titre AGY"`)

	// Create a real SQLite WAL database where the latest row lives in the WAL file.
	if python, err := exec.LookPath("python3"); err == nil {
		script := `import sqlite3, sys
con = sqlite3.connect(sys.argv[1])
con.execute("PRAGMA journal_mode=WAL")
con.execute("PRAGMA wal_autocheckpoint=0")
con.execute("CREATE TABLE steps (idx INTEGER PRIMARY KEY, content TEXT)")
con.execute("INSERT INTO steps VALUES (1, 'wal-step-present')")
con.commit()
# Keep a second connection or leave uncheckpointed WAL writes
con.execute("INSERT INTO steps VALUES (2, 'wal-step-two')")
con.commit()
con.close()
`
		if out, err := exec.Command(python, "-c", script, agyDB).CombinedOutput(); err != nil {
			t.Fatalf("seed agy WAL db: %v: %s", err, out)
		}
	}

	mustExec(t, client, "new-session", "-d", "-s", "agy-switch-test", "-c", tmuxLiteral(cwd),
		"-e", "HOME="+home, "-e", "PRESENCE="+lock,
		"/bin/bash", "-c", `exec 8<"$PRESENCE"; echo agy-source-ready; exec -a agy /bin/sleep 60`)
	agySourcePane := strings.TrimSpace(mustExec(t, client, "display-message", "-p", "-t", "=agy-switch-test:", "#{pane_id}"))
	waitForText(t, client, agySourcePane, "agy-source-ready")

	// 1) Cross-CLI AGY -> Claude
	if _, err := runExec(t, client, "switch", "agy-switch-test", switchParams{Pane: agySourcePane, Conversation: agyThread, Profile: claudeID,
		Persons: map[string]bool{"bob": true}}); err != nil {
		t.Fatal(err)
	}
	agyDestination := strings.TrimSpace(mustExec(t, client, "display-message", "-p", "-t", "=agy-switch-test:", "#{pane_id}"))
	waitForText(t, client, agyDestination, "Contenu complet lu depuis app.go")
	output := capturePaneFull(t, client, agyDestination)
	for _, want := range []string{"Question AGY complète", "Contenu complet lu depuis app.go", "Plan AGY", "Pensée AGY"} {
		if !strings.Contains(output, want) {
			t.Fatalf("AGY transfer missing %q:\n%s", want, output)
		}
	}
	if strings.Contains(output, "Contexte système secret") || strings.Contains(output, "Compact only") {
		t.Fatalf("AGY transfer leaked system message or failed to prefer transcript_full:\n%s", output)
	}

	// 2) Native AGY -> AGY
	mustExec(t, client, "select-window", "-t", "=agy-switch-test:0")
	if _, err := runExec(t, client, "switch", "agy-switch-test", switchParams{Pane: agySourcePane, Conversation: agyThread, Profile: agyTargetID,
		Persons: map[string]bool{"bob": true, "bob bis": true}}); err != nil {
		t.Fatal(err)
	}
	agyNativeDest := activePane()
	_ = agyNativeDest
	agyNativePane := strings.TrimSpace(mustExec(t, client, "display-message", "-p", "-t", "=agy-switch-test:", "#{pane_id}"))
	waitForText(t, client, agyNativePane, "arg=--resume")
	waitForText(t, client, agyNativePane, "arg="+agyThread)

	// Verify DB backup captured WAL rows, brain & annotation copied, and exiting does NOT delete them.
	targetDB := filepath.Join(agyTargetConfig, "conversations", agyThread+".db")
	if python, err := exec.LookPath("python3"); err == nil {
		out, err := exec.Command(python, "-c", `import sqlite3, sys; c = sqlite3.connect(sys.argv[1]); print(c.execute("SELECT content FROM steps ORDER BY idx").fetchall())`, targetDB).CombinedOutput()
		if err != nil || !strings.Contains(string(out), "wal-step-two") {
			t.Fatalf("target AGY DB missing WAL contents: %v: %s", err, out)
		}
	}
	if got, err := os.ReadFile(filepath.Join(agyTargetConfig, "brain", agyThread, "plan.md")); err != nil || !strings.Contains(string(got), "Plan AGY") {
		t.Fatalf("target AGY brain artifact missing: %v", err)
	}
	if got, err := os.ReadFile(filepath.Join(agyTargetConfig, "annotations", agyThread+".pbtxt")); err != nil || !strings.Contains(string(got), "Mon titre AGY") {
		t.Fatalf("target AGY annotation missing: %v", err)
	}
	// Trigger shell exit of the mock agy launcher and ensure target DB survives.
	mustExec(t, client, "send-keys", "-t", agyNativePane, "Enter")
	if _, err := os.Stat(targetDB); err != nil {
		t.Fatalf("target AGY DB should not be deleted on exit: %v", err)
	}

	// Second native AGY switch to the same target must refuse to overwrite.
	mustExec(t, client, "select-window", "-t", "=agy-switch-test:0")
	if _, err := runExec(t, client, "switch", "agy-switch-test", switchParams{Pane: agySourcePane, Conversation: agyThread, Profile: agyTargetID,
		Persons: map[string]bool{"bob": true, "bob bis": true}}); err == nil {
		t.Fatal("expected duplicate AGY native switch to be refused")
	}
}

func TestSwitchTranscriptKeepsVisibleClaudeMessagesAndTools(t *testing.T) {
	history := `{"type":"summary","summary":"Résumé précédent de la tâche"}
{"type":"user","cwd":"/root/proj","message":{"role":"user","content":"Première ligne\nDeuxième ligne"}}
{"type":"user","isMeta":true,"message":{"role":"user","content":"Hidden context"}}
{"type":"assistant","isSidechain":true,"message":{"role":"assistant","content":"Side conversation"}}
{"type":"assistant","message":{"role":"assistant","model":"claude-sonnet","content":[{"type":"thinking","thinking":"Analyse interne utile","signature":"BASE64_SIG_SECRET"},{"type":"tool_use","id":"t1","name":"Read","input":{"file_path":"pkg/a.go"}},{"type":"text","text":"Réponse exacte"}]}}
{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":"package a\nfunc Foo() {}"}]}}
`
	var got strings.Builder
	err := writeSwitchTranscript("claude", strings.NewReader(history), &got)
	if err != nil {
		t.Fatalf("writeSwitchTranscript: %v", err)
	}
	out := got.String()
	for _, want := range []string{
		"Résumé précédent de la tâche",
		"Première ligne\nDeuxième ligne",
		"Analyse interne utile",
		"Read",
		"pkg/a.go",
		"package a\nfunc Foo() {}",
		"Réponse exacte",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in handoff:\n%s", want, out)
		}
	}
	for _, forbidden := range []string{"Hidden context", "Side conversation", "BASE64_SIG_SECRET"} {
		if strings.Contains(out, forbidden) {
			t.Fatalf("forbidden content %q leaked in handoff:\n%s", forbidden, out)
		}
	}
}

func TestSwitchHandoffEnforcesSizeBudgetKeepingAllMessages(t *testing.T) {
	var events []handoffEvent
	bigTool := strings.Repeat("log line with detail 0123456789\n", 400)
	for i := range 30 {
		events = append(events,
			handoffEvent{Kind: handoffUser, Text: "UserMsg-" + string(rune('A'+i%26)) + "-" + strings.Repeat("u", 40)},
			handoffEvent{Kind: handoffThinking, Text: "Thought-" + strings.Repeat("x", 800)},
			handoffEvent{Kind: handoffToolCall, ToolName: "bash", Text: strings.Repeat("cmd ", 400)},
			handoffEvent{Kind: handoffToolResult, Text: bigTool},
			handoffEvent{Kind: handoffAssistant, Text: "AssistantMsg-" + string(rune('A'+i%26)) + "-" + strings.Repeat("a", 40)},
		)
	}
	rendered, err := renderSwitchHandoff(context.Background(), switchSource{provider: "codex", id: "id-1"}, events, handoffMeta{})
	if err != nil {
		t.Fatalf("renderSwitchHandoff: %v", err)
	}
	if len(rendered) > maxHandoffBytes {
		t.Fatalf("rendered size %d exceeded budget %d", len(rendered), maxHandoffBytes)
	}
	if strings.Count(rendered, "### Utilisateur") != 30 || strings.Count(rendered, "### Assistant") != 30 {
		t.Fatalf("expected all 30 user and 30 assistant turns to be preserved, got user=%d assistant=%d",
			strings.Count(rendered, "### Utilisateur"), strings.Count(rendered, "### Assistant"))
	}
}

func capturePaneFull(t *testing.T, client *tmux.Client, pane string) string {
	t.Helper()
	return mustExec(t, client, "capture-pane", "-p", "-S", "-", "-t", pane)
}

func writeSwitchFixture(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}
