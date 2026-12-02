package loops

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func setupAcceptedProposalForDelivery(t *testing.T, env *proposalEnv, title, leads string) *Loop {
	t.Helper()
	env.ctlFile("leads", leads+"\n")
	loop := env.create(ProposalConfig{
		Missions:        []string{"hunt"},
		AutoAcceptLeads: 3,
		MaxWaiting:      3,
		CrossReview:     false,
	}, CLIClaude)
	env.waitFor(loop.ID, "proposition à décider", func(l *Loop) bool {
		return len(l.Proposals) > 0 && l.Proposals[0].Stage == StageDecide
	})
	if _, err := env.act(loop.ID, &Proposal{ID: "p1"}, "accept", ""); err != nil {
		t.Fatal(err)
	}
	return env.get(loop.ID)
}

func TestDeliverAllowsUnrelatedDirtyFilesInCheckedOutTarget(t *testing.T) {
	env := newProposalEnv(t)
	leads := `ATLAS_LEADS [{"kind":"bug","title":"Correctif ciblé","problem":"P","proof":"F","change":"C","importance":3,"importance_why":"moyen"}]`
	loop := setupAcceptedProposalForDelivery(t, env, "Correctif ciblé", leads)

	// Unstaged modification on an unrelated tracked file + untracked file.
	readmePath := filepath.Join(env.project, "README.md")
	untrackedPath := filepath.Join(env.project, "notes-locales.txt")
	if err := os.WriteFile(readmePath, []byte("projet\nmodif locale en cours\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(untrackedPath, []byte("brouillon\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	got, err := env.mgr.Deliver(loop.ID, "", true)
	if err != nil {
		t.Fatalf("Deliver() unexpected error: %v", err)
	}
	if got.Delivery == nil || got.Delivery.Merged == "" {
		t.Fatalf("expected merged commit recorded, got %+v", got.Delivery)
	}
	// The merge commit must NOT include the local README modification.
	readmeAtHead := runGit(t, env.project, "show", "HEAD:README.md")
	if strings.Contains(readmeAtHead, "modif locale en cours") {
		t.Fatalf("merge commit unexpectedly captured local README edit: %q", readmeAtHead)
	}
	// The local edits must remain intact in the working tree.
	rawReadme, _ := os.ReadFile(readmePath)
	if string(rawReadme) != "projet\nmodif locale en cours\n" {
		t.Fatalf("local README edit lost or altered: %q", string(rawReadme))
	}
	rawUntracked, _ := os.ReadFile(untrackedPath)
	if string(rawUntracked) != "brouillon\n" {
		t.Fatalf("untracked file lost or altered: %q", string(rawUntracked))
	}
	// The accepted fix file must now be present in main.
	if _, err := os.Stat(filepath.Join(env.project, "fix_1.txt")); err != nil {
		t.Fatalf("expected fix_1.txt merged into main: %v", err)
	}
}

func TestDeliverRejectsOverlappingDirtyFile(t *testing.T) {
	env := newProposalEnv(t)
	env.ctlFile("shared", "1\n")
	leads := `ATLAS_LEADS [{"kind":"bug","title":"Modifie shared","problem":"P","proof":"F","change":"C","importance":3,"importance_why":"moyen"}]`
	loop := setupAcceptedProposalForDelivery(t, env, "Modifie shared", leads)

	sharedPath := filepath.Join(env.project, "shared.txt")
	if err := os.WriteFile(sharedPath, []byte("base\nmodif locale concurrente\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	_, err := env.mgr.Deliver(loop.ID, "", true)
	if !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), "shared.txt") {
		t.Fatalf("expected ErrConflict mentioning shared.txt, got %v", err)
	}
	raw, _ := os.ReadFile(sharedPath)
	if string(raw) != "base\nmodif locale concurrente\n" {
		t.Fatalf("local edit on shared.txt must stay intact, got %q", string(raw))
	}
}

func TestDeliverRejectsStagedChangesInCheckedOutTarget(t *testing.T) {
	env := newProposalEnv(t)
	leads := `ATLAS_LEADS [{"kind":"bug","title":"Correctif ciblé","problem":"P","proof":"F","change":"C","importance":3,"importance_why":"moyen"}]`
	loop := setupAcceptedProposalForDelivery(t, env, "Correctif ciblé", leads)

	readmePath := filepath.Join(env.project, "README.md")
	if err := os.WriteFile(readmePath, []byte("projet\nindexé\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, env.project, "add", "README.md")

	headBefore := runGit(t, env.project, "rev-parse", "HEAD")
	_, err := env.mgr.Deliver(loop.ID, "", true)
	if !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), "indexées") {
		t.Fatalf("expected ErrConflict for staged changes, got %v", err)
	}
	if headAfter := runGit(t, env.project, "rev-parse", "HEAD"); headAfter != headBefore {
		t.Fatalf("HEAD must not move when staged changes exist: %s != %s", headAfter, headBefore)
	}
}

func TestDeliverRejectsOverlappingUntrackedFile(t *testing.T) {
	env := newProposalEnv(t)
	leads := `ATLAS_LEADS [{"kind":"bug","title":"Crée fix_1","problem":"P","proof":"F","change":"C","importance":3,"importance_why":"moyen"}]`
	loop := setupAcceptedProposalForDelivery(t, env, "Crée fix_1", leads)

	fixPath := filepath.Join(env.project, "fix_1.txt")
	if err := os.WriteFile(fixPath, []byte("mon fichier non suivi\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	_, err := env.mgr.Deliver(loop.ID, "", true)
	if !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), "fix_1.txt") {
		t.Fatalf("expected ErrConflict mentioning fix_1.txt, got %v", err)
	}
	raw, _ := os.ReadFile(fixPath)
	if string(raw) != "mon fichier non suivi\n" {
		t.Fatalf("untracked fix_1.txt must stay intact, got %q", string(raw))
	}
}
