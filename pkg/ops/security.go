package ops

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/LosFurina/tmuxatlas/pkg/monitor"
)

// SecurityFile is the report written by contrib/ops/security-audit.sh, which
// runs as root once an hour and only reads the system.
const (
	SecurityFile   = "security.json"
	SecuritySchema = 1
	// SecurityStaleAfter marks the report as too old: the hourly timer
	// missed at least two runs.
	SecurityStaleAfter = 3 * time.Hour
	// SecurityReminder replaces the 6 h reminder for failed checks: they
	// usually last days (an end-of-life release), not minutes.
	SecurityReminder = 24 * time.Hour

	maxSecurityChecks = 100
	maxSecurityText   = 2000
)

// Check statuses, from the worst.
const (
	SecurityFail    = "fail"
	SecurityWarn    = "warn"
	SecurityUnknown = "unknown"
	SecurityOK      = "ok"
)

var securityRank = map[string]int{SecurityFail: 0, SecurityWarn: 1, SecurityUnknown: 2, SecurityOK: 3}

var securityID = regexp.MustCompile(`^[a-z0-9_]{1,64}$`)

// SecurityCheck is one verification of security.json.
type SecurityCheck struct {
	ID       string `json:"id"`
	Category string `json:"category"`
	Title    string `json:"title"`
	Status   string `json:"status"` // ok | warn | fail | unknown
	Detail   string `json:"detail"` // what was found
	Advice   string `json:"advice"` // what to do
	// LastKnownFail is set by the hub when a check that failed is now
	// "unknown": its alert keeps firing until the check is ok again.
	LastKnownFail bool `json:"last_known_fail,omitempty"`
}

// SecurityReport is security.json (schema 1).
type SecurityReport struct {
	Schema      int             `json:"schema"`
	GeneratedAt time.Time       `json:"generated_at"`
	Host        string          `json:"host"`
	Checks      []SecurityCheck `json:"checks"`
}

// SecurityView is the security part of GET /api/ops.
type SecurityView struct {
	Available   bool            `json:"available"`
	Error       string          `json:"error,omitempty"`
	GeneratedAt int64           `json:"generated_at,omitempty"` // unix seconds
	AgeSec      int64           `json:"age_seconds,omitempty"`
	Stale       bool            `json:"stale"`
	Host        string          `json:"host,omitempty"`
	Total       int             `json:"total"`
	OK          int             `json:"ok"`
	Warn        int             `json:"warn"`
	Fail        int             `json:"fail"`
	Unknown     int             `json:"unknown"`
	Tone        string          `json:"tone"`   // ok | warning | critical | neutral
	Checks      []SecurityCheck `json:"checks"` // fail > warn > unknown > ok
}

func clip(s string) string {
	s = strings.ToValidUTF8(strings.TrimSpace(s), "�")
	if utf8.RuneCountInString(s) <= maxSecurityText {
		return s
	}
	return string([]rune(s)[:maxSecurityText]) + "…"
}

// readSecurity reads and checks security.json. Checks with an invalid or
// repeated id are dropped; an unexpected status becomes "unknown".
func readSecurity(src *Source) (*SecurityReport, error) {
	var r SecurityReport
	if _, err := src.ReadJSON(SecurityFile, &r); err != nil {
		return nil, err
	}
	if r.Schema != SecuritySchema {
		return nil, fmt.Errorf("%s : schéma %d non pris en charge (attendu %d)", SecurityFile, r.Schema, SecuritySchema)
	}
	if r.GeneratedAt.IsZero() {
		return nil, fmt.Errorf("%s : generated_at manquant", SecurityFile)
	}
	seen := map[string]bool{}
	checks := make([]SecurityCheck, 0, len(r.Checks))
	for _, c := range r.Checks {
		if !securityID.MatchString(c.ID) || seen[c.ID] || len(checks) >= maxSecurityChecks {
			continue
		}
		seen[c.ID] = true
		if _, ok := securityRank[c.Status]; !ok {
			c.Status = SecurityUnknown
		}
		c.Category, c.Title, c.Detail, c.Advice = clip(c.Category), clip(c.Title), clip(c.Detail), clip(c.Advice)
		if c.Title == "" {
			c.Title = c.ID
		}
		c.LastKnownFail = false
		checks = append(checks, c)
	}
	r.Checks = checks
	r.Host = clip(r.Host)
	return &r, nil
}

// failMemory remembers which checks failed in the last report where their
// state was known, so a check going from "fail" to "unknown" (a command that
// stopped answering) is not announced as fixed.
type failMemory struct {
	seen   time.Time
	failed map[string]bool
}

func (f *failMemory) observe(r *SecurityReport) {
	if r == nil || !r.GeneratedAt.After(f.seen) {
		return
	}
	f.seen = r.GeneratedAt
	if f.failed == nil {
		f.failed = map[string]bool{}
	}
	present := map[string]bool{}
	for _, c := range r.Checks {
		present[c.ID] = true
		switch c.Status {
		case SecurityFail:
			f.failed[c.ID] = true
		case SecurityOK, SecurityWarn:
			delete(f.failed, c.ID)
		}
	}
	for id := range f.failed {
		if !present[id] {
			delete(f.failed, id) // the collector no longer runs this check
		}
	}
}

// evaluateSecurity builds the panel view.
func evaluateSecurity(r *SecurityReport, readErr error, failed map[string]bool, now time.Time) SecurityView {
	v := SecurityView{Tone: "neutral", Checks: []SecurityCheck{}}
	if readErr != nil && (r == nil || !errors.Is(readErr, ErrMissing)) {
		v.Error = readErr.Error()
	}
	if r == nil {
		return v
	}
	v.Available = true
	v.Host = r.Host
	v.GeneratedAt = r.GeneratedAt.Unix()
	v.AgeSec = int64(now.Sub(r.GeneratedAt).Seconds())
	v.Stale = now.Sub(r.GeneratedAt) > SecurityStaleAfter
	for _, c := range r.Checks {
		if c.Status == SecurityUnknown && failed[c.ID] {
			c.LastKnownFail = true
		}
		v.Checks = append(v.Checks, c)
		switch c.Status {
		case SecurityOK:
			v.OK++
		case SecurityWarn:
			v.Warn++
		case SecurityFail:
			v.Fail++
		default:
			v.Unknown++
		}
	}
	v.Total = len(v.Checks)
	sort.SliceStable(v.Checks, func(i, j int) bool {
		return securityRank[v.Checks[i].Status] < securityRank[v.Checks[j].Status]
	})
	switch {
	case v.Fail > 0:
		v.Tone = "critical"
	case v.Warn > 0 || v.Stale:
		v.Tone = "warning"
	case v.Unknown > 0:
		v.Tone = "neutral"
	default:
		v.Tone = "ok"
	}
	return v
}

const securityUnit = "tf-ops-security-audit"

// SecurityCheckKey is the alert key of one failed check.
func SecurityCheckKey(id string) string { return "ops:security:check:" + id }

func securityAlerts(v SecurityView, dir string) []Alert {
	commands := []monitor.Command{
		{Label: "État de l'audit (service système)", Command: "systemctl status " + securityUnit + ".timer " + securityUnit + ".service"},
		{Label: "Derniers journaux de l'audit", Command: "journalctl -u " + securityUnit + ".service -n 50 --no-pager"},
	}
	if !v.Available {
		return []Alert{{Key: "ops:security:missing", Alert: monitor.Alert{
			Severity: "warning", Title: "Aucun rapport de sécurité",
			Detail:   v.Error,
			Facts:    []monitor.Fact{{Label: "Dossier lu", Value: dir + "/" + SecurityFile}},
			Commands: commands,
			Advice:   "Le script security-audit.sh n'a encore rien écrit, ou le hub ne peut pas lire le fichier. Voir docs/securite-serveur.md.",
		}}}
	}
	var out []Alert
	if v.Stale {
		out = append(out, Alert{Key: "ops:security:stale", Alert: monitor.Alert{
			Severity: "warning", Title: "Le rapport de sécurité n'est plus à jour",
			Detail:   fmt.Sprintf("Dernier rapport il y a %s.", human(v.AgeSec)),
			Facts:    []monitor.Fact{{Label: "Fichier", Value: dir + "/" + SecurityFile}},
			Commands: commands,
			Advice:   "Le timer horaire de l'audit ne tourne plus : les résultats affichés sont peut-être faux.",
		}})
	}
	for _, c := range v.Checks {
		if c.Status != SecurityFail && !c.LastKnownFail {
			continue
		}
		detail := c.Detail
		if c.LastKnownFail {
			detail = "Dernier état connu : en échec. Au dernier rapport : " + c.Detail
		}
		facts := []monitor.Fact{{Label: "Vérification", Value: c.ID}}
		if v.Host != "" {
			facts = append(facts, monitor.Fact{Label: "Serveur", Value: v.Host})
		}
		out = append(out, Alert{Key: SecurityCheckKey(c.ID), Alert: monitor.Alert{
			Severity: "warning", Title: "Sécurité : " + c.Title,
			Detail: detail, Facts: facts, Advice: c.Advice,
		}})
	}
	return out
}
