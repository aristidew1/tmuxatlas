package ops

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func secCheck(id, status string) SecurityCheck {
	return SecurityCheck{ID: id, Category: "ssh", Title: "Titre " + id, Status: status, Detail: "constat " + id, Advice: "conseil " + id}
}

func TestReadSecurity(t *testing.T) {
	gen := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name    string
		content string
		wantErr string
		check   func(t *testing.T, r *SecurityReport)
	}{
		{name: "absent", wantErr: ErrMissing.Error()},
		{name: "mauvais schéma", content: `{"schema":2,"generated_at":"2026-11-16T12:00:00Z","checks":[]}`, wantErr: "schéma 2"},
		{name: "sans date", content: `{"schema":1,"checks":[]}`, wantErr: "generated_at"},
		{name: "JSON invalide", content: `{"schema":1,`, wantErr: "JSON invalide"},
		{
			name: "nettoyage",
			content: `{"schema":1,"generated_at":"2026-11-16T12:00:00Z","host":"srv","checks":[
				{"id":"ok_one","status":"ok","title":"Un"},
				{"id":"ok_one","status":"fail","title":"doublon"},
				{"id":"../x","status":"fail"},
				{"id":"weird","status":"critical","title":""},
				{"id":"long","status":"warn","detail":"` + strings.Repeat("é", 3000) + `","last_known_fail":true}
			]}`,
			check: func(t *testing.T, r *SecurityReport) {
				if !r.GeneratedAt.Equal(gen) || r.Host != "srv" || len(r.Checks) != 3 {
					t.Fatalf("rapport : %+v", r)
				}
				if r.Checks[0].Title != "Un" || r.Checks[0].Status != "ok" {
					t.Fatalf("doublon gardé : %+v", r.Checks[0])
				}
				if r.Checks[1].Status != SecurityUnknown || r.Checks[1].Title != "weird" {
					t.Fatalf("statut inconnu : %+v", r.Checks[1])
				}
				if n := len([]rune(r.Checks[2].Detail)); n != maxSecurityText+1 || r.Checks[2].LastKnownFail {
					t.Fatalf("texte non borné (%d) ou champ du hub accepté du fichier", n)
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			if tt.content != "" {
				if err := os.WriteFile(filepath.Join(dir, SecurityFile), []byte(tt.content), 0o640); err != nil {
					t.Fatal(err)
				}
			}
			r, err := readSecurity(NewSource(dir))
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("erreur %v, attendu %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			tt.check(t, r)
		})
	}
}

func TestEvaluateSecurity(t *testing.T) {
	now := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	report := func(age time.Duration, checks ...SecurityCheck) *SecurityReport {
		return &SecurityReport{Schema: 1, GeneratedAt: now.Add(-age), Host: "srv", Checks: checks}
	}
	tests := []struct {
		name      string
		report    *SecurityReport
		readErr   error
		failed    map[string]bool
		wantTone  string
		wantOrder string
		wantKeys  string
		wantStale bool
	}{
		{name: "absent", readErr: ErrMissing, wantTone: "neutral", wantKeys: "ops:security:missing"},
		{name: "tout va bien", report: report(time.Hour, secCheck("a", "ok"), secCheck("b", "ok")), wantTone: "ok", wantOrder: "a,b"},
		{
			name:      "tri et alertes des échecs seulement",
			report:    report(time.Hour, secCheck("ok1", "ok"), secCheck("unk", "unknown"), secCheck("w", "warn"), secCheck("f1", "fail"), secCheck("f2", "fail")),
			wantTone:  "critical",
			wantOrder: "f1,f2,w,unk,ok1",
			wantKeys:  "ops:security:check:f1,ops:security:check:f2",
		},
		{
			name:      "périmé",
			report:    report(3*time.Hour+time.Minute, secCheck("a", "ok")),
			wantTone:  "warning",
			wantOrder: "a",
			wantKeys:  "ops:security:stale",
			wantStale: true,
		},
		{
			name:      "un échec devenu inconnu reste en alerte",
			report:    report(time.Hour, secCheck("ssh", "unknown"), secCheck("other", "unknown")),
			failed:    map[string]bool{"ssh": true},
			wantTone:  "neutral",
			wantOrder: "ssh,other",
			wantKeys:  "ops:security:check:ssh",
		},
		{
			name:      "erreur de lecture : le dernier rapport reste affiché",
			report:    report(time.Hour, secCheck("w", "warn")),
			readErr:   os.ErrPermission,
			wantTone:  "warning",
			wantOrder: "w",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := evaluateSecurity(tt.report, tt.readErr, tt.failed, now)
			var order []string
			for _, c := range v.Checks {
				order = append(order, c.ID)
			}
			var keys []string
			for _, a := range securityAlerts(v, "/srv/tf-ops") {
				keys = append(keys, a.Key)
			}
			if v.Tone != tt.wantTone || strings.Join(order, ",") != tt.wantOrder || strings.Join(keys, ",") != tt.wantKeys || v.Stale != tt.wantStale {
				t.Fatalf("ton %s ordre %v alertes %v périmé %v", v.Tone, order, keys, v.Stale)
			}
			if tt.readErr != nil && tt.readErr != ErrMissing && v.Error == "" {
				t.Fatal("erreur de lecture non montrée")
			}
			if v.Total != v.OK+v.Warn+v.Fail+v.Unknown || v.Total != len(v.Checks) {
				t.Fatalf("compteurs : %+v", v)
			}
		})
	}
}

func TestSecurityFailMemory(t *testing.T) {
	t0 := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	var f failMemory
	steps := []struct {
		at     time.Duration
		checks []SecurityCheck
		want   bool // "ssh" remembered as failed
	}{
		{0, []SecurityCheck{secCheck("ssh", "fail")}, true},
		{time.Hour, []SecurityCheck{secCheck("ssh", "unknown")}, true},
		{time.Hour, []SecurityCheck{secCheck("ssh", "ok")}, true}, // same report seen again: ignored
		{2 * time.Hour, []SecurityCheck{secCheck("ssh", "warn")}, false},
		{3 * time.Hour, []SecurityCheck{secCheck("ssh", "fail")}, true},
		{4 * time.Hour, []SecurityCheck{secCheck("other", "ok")}, false}, // check removed
	}
	for i, s := range steps {
		f.observe(&SecurityReport{GeneratedAt: t0.Add(s.at), Checks: s.checks})
		if f.failed["ssh"] != s.want {
			t.Fatalf("étape %d : %v", i, f.failed)
		}
	}
}

func TestSecuritySignals(t *testing.T) {
	v := evaluateSecurity(&SecurityReport{GeneratedAt: time.Now().Add(-4 * time.Hour), Checks: []SecurityCheck{secCheck("fw", "fail"), secCheck("w", "warn")}}, nil, nil, time.Now())
	resp := Response{Alerts: securityAlerts(v, "/d")}
	resp.Alerts = append(resp.Alerts, securityAlerts(evaluateSecurity(nil, ErrMissing, nil, time.Now()), "/d")...)
	got := map[string]Signal{}
	for _, s := range OpsSignals(resp) {
		got[s.Key] = s
	}
	if len(got) != 2 {
		t.Fatalf("signaux : %v", got)
	}
	fw, stale := got["ops:security:check:fw"], got["ops:security:stale"]
	if fw.Pending != 0 || fw.Reminder != SecurityReminder || fw.Severity != "warning" || !strings.Contains(fw.Title, "Titre fw") || fw.Detail != "constat fw" {
		t.Fatalf("échec : %+v", fw)
	}
	if stale.Key == "" || stale.Reminder != 0 {
		t.Fatalf("périmé : %+v", stale)
	}
}

// A failed check notifies once, reminds after 24 h instead of 6 h, and its
// return to normal is notified.
func TestEngineSecurityReminder(t *testing.T) {
	e, rec, c := newTestEngine("")
	ctx := context.Background()
	fail := Signal{Key: SecurityCheckKey("os_support"), Severity: "warning", Title: "Sécurité : version", Reminder: SecurityReminder}
	e.Evaluate(ctx, []Signal{fail})
	if got := kinds(rec.take()); got != "firing:ops:security:check:os_support" {
		t.Fatalf("immédiat : %q", got)
	}
	for i := 0; i < 23*120; i++ {
		c.advance(30 * time.Second)
		e.Evaluate(ctx, []Signal{fail})
	}
	if got := kinds(rec.take()); got != "" {
		t.Fatalf("rappel avant 24 h : %q", got)
	}
	for i := 0; i < 2*120; i++ {
		c.advance(30 * time.Second)
		e.Evaluate(ctx, []Signal{fail})
	}
	if got := kinds(rec.take()); got != "reminder:ops:security:check:os_support" {
		t.Fatalf("rappel à 24 h : %q", got)
	}
	for i := 0; i < 2; i++ {
		c.advance(30 * time.Second)
		e.Evaluate(ctx, nil)
	}
	if got := kinds(rec.take()); got != "resolved:ops:security:check:os_support" {
		t.Fatalf("retour à la normale : %q", got)
	}
}

func TestMonitorServesSecurity(t *testing.T) {
	dir := t.TempDir()
	m := New(dir)
	clock := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	m.now = func() time.Time { return clock }
	m.Refresh()
	if v := m.Snapshot().Security; v.Available || v.Error == "" {
		t.Fatalf("sans fichier : %+v", v)
	}
	writeJSON(t, dir, SecurityFile, SecurityReport{Schema: 1, GeneratedAt: clock.Add(-time.Hour), Host: "srv",
		Checks: []SecurityCheck{secCheck("ssh", "fail"), secCheck("fw", "ok")}})
	m.Refresh()
	v := m.Snapshot().Security
	if !v.Available || v.Fail != 1 || v.OK != 1 || v.Host != "srv" || v.AgeSec != 3600 || v.Error != "" {
		t.Fatalf("rapport : %+v", v)
	}
	// A broken file keeps the last good report, with the error.
	if err := os.WriteFile(filepath.Join(dir, SecurityFile), []byte("{"), 0o640); err != nil {
		t.Fatal(err)
	}
	m.Refresh()
	if v := m.Snapshot().Security; !v.Available || v.Fail != 1 || v.Error == "" {
		t.Fatalf("fichier cassé : %+v", v)
	}
	clock = clock.Add(3 * time.Hour)
	resp := m.Snapshot()
	var keys []string
	for _, a := range resp.Alerts {
		if strings.HasPrefix(a.Key, "ops:security:") {
			keys = append(keys, a.Key)
		}
	}
	if !resp.Security.Stale || strings.Join(keys, ",") != "ops:security:stale,ops:security:check:ssh" {
		t.Fatalf("périmé : %v %+v", keys, resp.Security)
	}
}
