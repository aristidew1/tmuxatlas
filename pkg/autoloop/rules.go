package autoloop

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Rules the coder's diff must follow, checked by Atlas (no token):
//   - protected tests: existing test files and test configuration stay as they were,
//     unless the loop allows test edits. Adding tests is fine: in a new file, or as
//     new lines in an existing test file that change or remove none of its lines;
//   - forbidden paths and a maximum number of changed files;
//   - metrics measured on the base and on the task, within a tolerated regression.

/* ---------- Tests protégés ---------- */

var testDirs = []string{"__tests__/", "__snapshots__/", "test/", "tests/", "spec/support/", "testdata/"}

var testFile = regexp.MustCompile(`(?i)(\.(test|spec)\.[cm]?[jt]sx?$|^test_[^/]*\.py$|_test\.(py|go)$|_spec\.rb$|(Test|Tests)\.(java|kt|cs)$)`)

var testConfig = regexp.MustCompile(`(?i)^((vitest|jest|playwright|cypress|karma)\.(config|conf|workspace|setup)\.[a-z.]+|setupTests\.[a-z]+|\.mocharc.*|\.rspec|pytest\.ini|conftest\.py|tox\.ini|phpunit\.xml(\.dist)?|spec_helper\.rb|rails_helper\.rb)$`)

// isProtectedPath reports a test file or a test configuration.
func isProtectedPath(p string) bool {
	p = filepath.ToSlash(p)
	base := path.Base(p)
	for _, d := range testDirs {
		if strings.HasPrefix(p, d) || strings.Contains(p, "/"+d) {
			return true
		}
	}
	return testFile.MatchString(base) || testConfig.MatchString(base)
}

// Lines that switch tests off or narrow a run to a few of them: skips in every
// spelling (t.Skip, t.SkipNow, @skip, skipIf…), focused tests, expected failures,
// an early exit, and Go build constraints, which can drop a whole test file. An
// added line that holds one is not "adding a test", whatever else it adds.
var disablesTests = regexp.MustCompile(`(?i)(\.(only|skip|todo|fixme|failing)\b|^\s*(xit|xdescribe|xtest|fit|fdescribe|pending)\b|\bskip\w*|\bxfail\b|expectedfailure|@ignore\b|@disabled\b|\[ignore|go:build|\+build|\b(sys\.exit|os\.exit|process\.exit|exit)\s*\()`)

// addsOnly reports a change to an existing test file that only adds lines, none of
// which can switch tests off: a coder adding its test where the others live. Such a
// change weakens no existing test, so it is neither refused nor put back. Test
// configuration, snapshots and fixtures stay fully protected.
//
// What it cannot see: added code that changes how the existing tests run without
// one of the known markers (an early return, a redefined helper). The reviewer of
// another family still reads the diff, and the check still has to pass.
func addsOnly(dir, base, branch string, f changedFile) bool {
	if f.Status != "M" || !isTestSource(f.Path) {
		return false
	}
	stat, err := git(dir, "diff", "--numstat", base+"..."+branch, "--", f.Path)
	if err != nil {
		return false
	}
	// "added<TAB>deleted<TAB>path"; a binary file shows "-".
	counts := strings.Fields(stat)
	if len(counts) < 2 || counts[0] == "0" || counts[0] == "-" || counts[1] != "0" {
		return false
	}
	patch, err := git(dir, "diff", "--no-color", "-U0", base+"..."+branch, "--", f.Path)
	if err != nil {
		return false
	}
	inHunk := false
	for _, line := range strings.Split(patch, "\n") {
		switch {
		case strings.HasPrefix(line, "@@"):
			inHunk = true
		case inHunk && strings.HasPrefix(line, "+") && disablesTests.MatchString(line[1:]):
			return false
		}
	}
	return inHunk
}

var (
	// Folders of test code, as opposed to what tests read (snapshots, fixtures).
	testCodeDirs = []string{"__tests__/", "test/", "tests/"}
	testDataDirs = []string{"__snapshots__/", "testdata/", "fixtures/", "spec/support/"}
	sourceFile   = regexp.MustCompile(`(?i)\.([cm]?[jt]sx?|py|go|rb|java|kt|cs|php|rs|swift|dart|ex|exs)$`)
)

// isTestSource reports a file of test code: named like a test, or source code in a
// folder of tests. Test configuration and what tests read are not test code.
func isTestSource(p string) bool {
	p = filepath.ToSlash(p)
	base := path.Base(p)
	if testConfig.MatchString(base) {
		return false
	}
	for _, d := range testDataDirs {
		if strings.HasPrefix(p, d) || strings.Contains(p, "/"+d) {
			return false
		}
	}
	if testFile.MatchString(base) {
		return true
	}
	for _, d := range testCodeDirs {
		if (strings.HasPrefix(p, d) || strings.Contains(p, "/"+d)) && sourceFile.MatchString(base) {
			return true
		}
	}
	return false
}

// packageTestKeys are the package.json fields a test command depends on.
var packageTestKeys = []string{"jest", "mocha", "ava", "vitest", "c8", "nyc"}

// testScriptsOf extracts what can change a test run in a package.json.
func testScriptsOf(raw string) map[string]any {
	var pkg map[string]any
	if json.Unmarshal([]byte(raw), &pkg) != nil {
		return nil
	}
	out := map[string]any{}
	if scripts, ok := pkg["scripts"].(map[string]any); ok {
		for k, v := range scripts {
			if k == "test" || k == "pretest" || k == "posttest" || strings.HasPrefix(k, "test:") || strings.HasPrefix(k, "pretest:") || strings.HasPrefix(k, "posttest:") {
				out["scripts."+k] = v
			}
		}
	}
	for _, k := range packageTestKeys {
		if v, ok := pkg[k]; ok {
			out[k] = v
		}
	}
	return out
}

type changedFile struct {
	Status string // A, M, D, R…
	Path   string
	Old    string // for renames
}

// changedFiles lists the files the branch changed since base.
func changedFiles(dir, base, branch string) []changedFile {
	out, err := git(dir, "diff", "--name-status", "-M", base+"..."+branch)
	if err != nil || out == "" {
		return nil
	}
	var files []changedFile
	for _, line := range strings.Split(out, "\n") {
		f := strings.Split(line, "\t")
		if len(f) < 2 {
			continue
		}
		c := changedFile{Status: f[0][:1], Path: f[len(f)-1]}
		if c.Status == "R" || c.Status == "C" {
			c.Old = f[1]
		}
		files = append(files, c)
	}
	return files
}

// protectedViolations lists the existing tests and test settings the branch changed.
func protectedViolations(dir, base, branch, checkCommand string, files []changedFile) []string {
	var out []string
	for _, f := range files {
		switch {
		case f.Status == "A":
			// A new test is fine.
		case (f.Status == "R" || f.Status == "C") && isProtectedPath(f.Old):
			out = append(out, "test déplacé : "+f.Old)
		case addsOnly(dir, base, branch, f):
			// New lines in an existing test file, none removed or changed.
		case isProtectedPath(f.Path):
			verb := map[string]string{"D": "test supprimé", "M": "test modifié", "T": "test modifié"}[f.Status]
			if verb == "" {
				verb = "test modifié"
			}
			out = append(out, verb+" : "+f.Path)
		case path.Base(f.Path) == "package.json" && f.Status == "M":
			before, _ := git(dir, "show", base+":"+f.Path)
			after, _ := git(dir, "show", branch+":"+f.Path)
			if !reflect.DeepEqual(testScriptsOf(before), testScriptsOf(after)) {
				out = append(out, "scripts de test modifiés : "+f.Path)
			}
		case f.Path == "Makefile" && strings.Contains(checkCommand, "make"):
			out = append(out, "Makefile modifié (utilisé par le contrôle)")
		}
	}
	return out
}

// restoreProtected puts the existing tests the branch changed back as they are on
// base, and commits: Atlas undoes a weakened test for free instead of sending the
// coder back. A test file that only gained lines is left alone (addsOnly). Returns
// the restored paths.
func restoreProtected(ws, base string, files []changedFile) ([]string, error) {
	var paths []string
	for _, f := range files {
		switch {
		case addsOnly(ws, base, "HEAD", f):
		case (f.Status == "M" || f.Status == "D" || f.Status == "T") && isProtectedPath(f.Path):
			paths = append(paths, f.Path)
		case (f.Status == "R" || f.Status == "C") && isProtectedPath(f.Old):
			paths = append(paths, f.Old)
		}
	}
	if len(paths) == 0 {
		return nil, nil
	}
	args := append([]string{"checkout", base, "--"}, paths...)
	if _, err := git(ws, args...); err != nil {
		return nil, err
	}
	if _, err := commitAll(ws, "atlas: tests remis comme sur la base"); err != nil {
		return nil, err
	}
	return paths, nil
}

/* ---------- Politique du diff ---------- */

// matchGlob matches a path against a pattern: "dir/**" covers a whole folder, other
// patterns follow path.Match on the full path or on the file name.
func matchGlob(pattern, p string) bool {
	pattern = strings.TrimPrefix(filepath.ToSlash(strings.TrimSpace(pattern)), "./")
	p = filepath.ToSlash(p)
	if pattern == "" {
		return false
	}
	if strings.HasSuffix(pattern, "/**") {
		prefix := strings.TrimSuffix(pattern, "**")
		return strings.HasPrefix(p, prefix)
	}
	if ok, _ := path.Match(pattern, p); ok {
		return true
	}
	if !strings.Contains(pattern, "/") {
		ok, _ := path.Match(pattern, path.Base(p))
		return ok
	}
	return false
}

// policyViolations applies the loop's forbidden paths and size limit.
func policyViolations(l *Loop, files []changedFile) []string {
	var out []string
	for _, f := range files {
		for _, pat := range l.Forbidden {
			if matchGlob(pat, f.Path) || (f.Old != "" && matchGlob(pat, f.Old)) {
				out = append(out, fmt.Sprintf("chemin interdit (%s) : %s", pat, f.Path))
				break
			}
		}
	}
	if l.MaxFiles > 0 && len(files) > l.MaxFiles {
		out = append(out, fmt.Sprintf("%d fichiers changés, %d au plus", len(files), l.MaxFiles))
	}
	return out
}

/* ---------- Métriques ---------- */

// Metric turns "faster" or "smaller" into a number Atlas measures itself, on the base
// and on the task, with the same command.
type Metric struct {
	MinGain   *float64 `json:"min_gain,omitempty"`
	Name      string   `json:"name"`
	Command   string   `json:"command"`
	Unit      string   `json:"unit,omitempty"`
	Samples   int      `json:"samples,omitempty"`
	MaxSpread float64  `json:"max_spread,omitempty"`
	// Lower is true when a smaller value is better (time, size).
	Lower bool `json:"lower,omitempty"`
	// MaxRegression is the tolerated degradation in percent (default 5).
	MaxRegression float64 `json:"max_regression,omitempty"`
}

// MetricResult is a measure of a task against its base.
type MetricResult struct {
	Protocol   string  `json:"protocol,omitempty"`
	GoalMet    *bool   `json:"goal_met,omitempty"`
	Name       string  `json:"name"`
	Unit       string  `json:"unit,omitempty"`
	Absolute   bool    `json:"absolute,omitempty"`
	BaseCommit string  `json:"base_commit,omitempty"`
	Candidate  string  `json:"candidate,omitempty"`
	Base       float64 `json:"base"`
	Value      float64 `json:"value"`
	Change     float64 `json:"change"` // percent, positive = better
	OK         bool    `json:"ok"`
	Error      string  `json:"error,omitempty"`
}

var lastNumber = regexp.MustCompile(`-?\d+(?:[.,]\d+)?(?:[eE][-+]?\d+)?`)

// parseMetric accepts one finite number, optionally surrounded by a label and unit.
func parseMetric(output string) (float64, bool) {
	all := lastNumber.FindAllString(output, -1)
	if len(all) != 1 {
		return 0, false
	}
	v, err := strconv.ParseFloat(strings.ReplaceAll(all[len(all)-1], ",", "."), 64)
	return v, err == nil && !math.IsNaN(v) && !math.IsInf(v, 0)
}

func validateMetrics(ms []Metric) ([]Metric, error) {
	if len(ms) > 6 {
		return nil, fmt.Errorf("%w : 6 métriques au plus", ErrInvalid)
	}
	var out []Metric
	for _, m := range ms {
		m.Name = strings.TrimSpace(m.Name)
		m.Command = strings.TrimSpace(m.Command)
		if m.Name == "" || m.Command == "" || len(m.Command) > 2000 || strings.ContainsAny(m.Command, "\n\r") {
			return nil, fmt.Errorf("%w : métrique incomplète", ErrInvalid)
		}
		if m.Samples < 0 || m.Samples > 9 || m.MaxSpread < 0 || m.MaxSpread > 1000 {
			return nil, fmt.Errorf("%w : répétitions ou dispersion de métrique invalides", ErrInvalid)
		}
		m.Unit = shortText(m.Unit, 40)
		if m.MinGain != nil && (*m.MinGain <= 0 || math.IsInf(*m.MinGain, 0) || math.IsNaN(*m.MinGain)) {
			return nil, fmt.Errorf("%w : seuil de gain invalide", ErrInvalid)
		}
		if m.MaxRegression < 0 || m.MaxRegression > 1000 {
			return nil, fmt.Errorf("%w : régression tolérée invalide", ErrInvalid)
		}
		if m.MaxRegression == 0 {
			m.MaxRegression = 5
		}
		out = append(out, m)
	}
	return out, nil
}

// metricBaselines caches base measures per base commit, so retries do not measure
// the base again.
type metricBaselines struct {
	path string
}

var metricCacheMu sync.Mutex

func metricProtocol(m Metric) string {
	data, _ := json.Marshal(m)
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func (b *metricBaselines) get(commit, name string) (float64, bool) {
	metricCacheMu.Lock()
	defer metricCacheMu.Unlock()
	all := map[string]float64{}
	if data, err := os.ReadFile(b.path); err == nil {
		_ = json.Unmarshal(data, &all)
	}
	v, ok := all[commit+"|"+name]
	return v, ok
}

func (b *metricBaselines) put(commit, name string, v float64) {
	metricCacheMu.Lock()
	defer metricCacheMu.Unlock()
	all := map[string]float64{}
	if data, err := os.ReadFile(b.path); err == nil {
		_ = json.Unmarshal(data, &all)
	}
	all[commit+"|"+name] = v
	if len(all) > 200 {
		all = map[string]float64{commit + "|" + name: v}
	}
	if data, err := json.Marshal(all); err == nil {
		_ = os.WriteFile(b.path, data, 0o600)
	}
}

// sampleMetric treats inconsistent measurements as an invalid result.
func sampleMetric(ctx context.Context, ws string, m Metric, timeout time.Duration) (float64, string) {
	samples := make([]float64, 0, max(1, m.Samples))
	for range max(1, m.Samples) {
		check := runCheck(ctx, ws, m.Command, timeout)
		if !check.Passed {
			return 0, "la commande de mesure a échoué"
		}
		v, ok := parseMetric(check.Output)
		if !ok {
			return 0, "la sortie doit contenir une seule valeur numérique"
		}
		samples = append(samples, v)
	}
	slices.Sort(samples)
	median := samples[len(samples)/2]
	if len(samples)%2 == 0 {
		median = median/2 + samples[len(samples)/2-1]/2
	}
	spread := samples[len(samples)-1] - samples[0]
	tolerance := m.MaxSpread
	if tolerance == 0 {
		tolerance = 5
	}
	if spread > math.Abs(median)*tolerance/100 {
		return 0, "mesures instables"
	}
	return median, ""
}

// measureMetrics compares the current workspace with a pinned reference.
func measureMetrics(ctx context.Context, ws, base, branch string, metrics []Metric, cache *metricBaselines, timeout time.Duration) []MetricResult {
	baseCommit, _ := revParse(ws, base)
	candidate, _ := revParse(ws, "HEAD")
	results := make([]MetricResult, len(metrics))
	needBase := false
	for i, m := range metrics {
		r := MetricResult{Name: m.Name, Unit: m.Unit, BaseCommit: baseCommit, Candidate: candidate, Protocol: metricProtocol(m)}
		r.Value, r.Error = sampleMetric(ctx, ws, m, timeout)
		_, cached := cache.get(baseCommit, metricProtocol(m))
		needBase = needBase || !cached && r.Error == ""
		results[i] = r
	}
	if needBase && baseCommit != "" && cleanTo(ws, baseCommit) == nil {
		for i, m := range metrics {
			key := metricProtocol(m)
			if _, ok := cache.get(baseCommit, key); ok || results[i].Error != "" {
				continue
			}
			if value, reason := sampleMetric(ctx, ws, m, timeout); reason == "" {
				cache.put(baseCommit, key, value)
			} else {
				results[i].Error = "référence : " + reason
			}
		}
		_ = cleanTo(ws, branch)
	}
	for i, m := range metrics {
		r := &results[i]
		if r.Error != "" {
			continue
		}
		bv, ok := cache.get(baseCommit, metricProtocol(m))
		if !ok {
			r.Error = "mesure de la base impossible"
			continue
		}
		r.Base = bv
		change := r.Value - bv
		if m.Lower {
			change = -change
		}
		r.Absolute = bv == 0
		if r.Absolute {
			// Percentage tolerance is undefined at zero. Any deterioration fails.
			r.Change, r.OK = change, change >= 0
		} else {
			change = change / math.Abs(bv) * 100
			if math.IsInf(change, 0) || math.IsNaN(change) {
				r.Error = "variation hors limites"
				continue
			}
			r.Change = math.Round(change*10) / 10
			r.OK = change >= -m.MaxRegression
		}
		if m.MinGain != nil && !math.IsInf(change, 0) && !math.IsNaN(change) {
			met := change >= *m.MinGain
			r.GoalMet = &met
		}
		if math.IsInf(r.Change, 0) {
			r.Change, r.OK, r.Error = 0, false, "variation hors limites"
		}
	}
	return results
}

func metricViolations(metrics []Metric, results []MetricResult) []string {
	var out []string
	for i, r := range results {
		switch {
		case r.Error != "":
			out = append(out, fmt.Sprintf("métrique « %s » : %s", r.Name, r.Error))
		case r.GoalMet != nil && !*r.GoalMet:
			out = append(out, fmt.Sprintf("métrique « %s » : seuil de gain non atteint", r.Name))
		case !r.OK && r.Absolute:
			out = append(out, fmt.Sprintf("métrique « %s » dégradée, de 0 à %g", r.Name, r.Value))
		case !r.OK:
			out = append(out, fmt.Sprintf("métrique « %s » dégradée de %.1f %% (base %g, tâche %g, %.0f %% toléré)", r.Name, -r.Change, r.Base, r.Value, metrics[i].MaxRegression))
		}
	}
	return out
}
