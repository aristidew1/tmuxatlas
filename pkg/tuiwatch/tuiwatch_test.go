package tuiwatch

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVersionsChangesAndListeners(t *testing.T) {
	w := New(t.TempDir())
	versions := map[string]string{"claude": "2.1.332", "codex": "0.172.0"}
	w.version = func(_ context.Context, cli string) (string, error) {
		if v, ok := versions[cli]; ok {
			return v, nil
		}
		return "", os.ErrNotExist
	}
	var changes []string
	w.OnChange(func(cli, previous, current string) { changes = append(changes, cli+" "+previous+"→"+current) })
	w.Check(context.Background())
	versions["claude"] = "2.1.333"
	w.Check(context.Background())
	w.Check(context.Background())
	if strings.Join(changes, ",") != "claude →2.1.332,codex →0.172.0,claude 2.1.332→2.1.333" {
		t.Fatalf("changements = %v", changes)
	}
	r := w.Snapshot()
	if r.CLIs[0].Version != "2.1.333" || r.CLIs[0].Previous != "2.1.332" || r.CLIs[2].Version != "" {
		t.Fatalf("rapport = %+v", r.CLIs)
	}
	reloaded := New(w.dir)
	if reloaded.Version("claude") != "2.1.333" {
		t.Fatal("les versions survivent au redémarrage")
	}
}

func TestUnreadableScreensAreKeptOnceWithATestCase(t *testing.T) {
	dir := t.TempDir()
	w := New(dir)
	w.version = func(_ context.Context, cli string) (string, error) { return "2.1.333", nil }
	w.Check(context.Background())
	screen := "\x1b[1mClaude Code\x1b[0m 12:01\n" + strings.Repeat("─", 20) + "\n▶ nouvelle saisie\n"
	w.Record("claude", "agent", screen)
	w.Record("claude", "agent", strings.Replace(screen, "12:01", "12:07", 1)) // same screen, other time
	r := w.Snapshot()
	if len(r.Samples) != 1 || r.Samples[0].Count != 2 || r.Samples[0].Version != "2.1.333" || r.CLIs[0].Unread != 1 {
		t.Fatalf("écrans = %+v", r.Samples)
	}
	s, text, fixture, err := w.SampleText(r.Samples[0].ID)
	if err != nil || strings.Contains(text, "\x1b") || !strings.Contains(text, "▶ nouvelle saisie") {
		t.Fatalf("texte = %q %v", text, err)
	}
	if s.Preview != "▶ nouvelle saisie" || !strings.Contains(fixture, "ClassifyClaude") || !strings.Contains(fixture, `"▶ nouvelle saisie",`) {
		t.Fatalf("cas de test :\n%s", fixture)
	}
	info, err := os.Stat(filepath.Join(dir, "samples", s.ID+".txt"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatal("les écrans restent privés")
	}
	for i := 0; i < maxPerVersion+5; i++ {
		w.Record("codex", "agent", "écran "+strings.Repeat("x", i+1))
	}
	if n := len(w.Snapshot().Samples); n != 1+maxPerVersion {
		t.Fatalf("au plus %d écrans par version : %d", maxPerVersion, n)
	}
	w.Delete(s.ID)
	if _, err := os.Stat(filepath.Join(dir, "samples", s.ID+".txt")); !os.IsNotExist(err) {
		t.Fatal("supprimer efface le fichier")
	}
	w.Delete("")
	if len(w.Snapshot().Samples) != 0 {
		t.Fatal("tout effacer")
	}
	w.Record("agy", "dictation", "   \n")
	if len(w.Snapshot().Samples) != 0 {
		t.Fatal("un écran vide n'est pas gardé")
	}
}

func TestQuotaAndLimitSamplesGiveTheirOwnTestCases(t *testing.T) {
	w := New(t.TempDir())
	w.version = func(_ context.Context, cli string) (string, error) { return "1.6.0", nil }
	w.Check(context.Background())
	w.Record("agy", "quota", "MODELES GEMINI\nreste 40 %")
	w.Record("claude", "limit", "Plan exhausted, back at 6pm")
	cases := map[string]string{}
	for _, s := range w.Snapshot().Samples {
		_, _, fixture, err := w.SampleText(s.ID)
		if err != nil {
			t.Fatal(err)
		}
		cases[s.Kind] = fixture
	}
	if !strings.Contains(cases["quota"], "parseAgyUsageScreen(") || !strings.Contains(cases["quota"], `reste 40 %`) {
		t.Fatalf("quota :\n%s", cases["quota"])
	}
	if !strings.Contains(cases["limit"], "TestDetectRateLimitVariants") || !strings.Contains(cases["limit"], `"Plan exhausted, back at 6pm"`) {
		t.Fatalf("limit :\n%s", cases["limit"])
	}
}
