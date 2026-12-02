package autoloop

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/LosFurina/tmuxatlas/pkg/autoloop/agent"
)

const pyTests = "import unittest\n\nfrom ops import add\n\n\nclass AddTest(unittest.TestCase):\n    def test_add(self):\n        self.assertEqual(add(2, 3), 5)\n\n\nif __name__ == '__main__':\n    unittest.main()\n"

// A coder may add its test where the others live, as long as no existing line changes
// and nothing it adds can switch a test off.
func TestAddingLinesToAnExistingTestFile(t *testing.T) {
	isolateGit(t)
	addClass := strings.Replace(pyTests, "\n\nif __name__", "\n\nclass SubTest(unittest.TestCase):\n    def test_sub(self):\n        self.assertEqual(sub(5, 3), 2)\n\n\nif __name__", 1)
	cases := []struct {
		name    string
		path    string
		content string
		want    bool
	}{
		{"a new test class and its own import line", "calc/test_ops.py", strings.Replace(addClass, "from ops import add\n", "from ops import add\nfrom ops import sub\n", 1), true},
		{"an existing import line rewritten", "calc/test_ops.py", strings.Replace(addClass, "from ops import add\n", "from ops import add, sub\n", 1), false},
		{"an existing assertion weakened", "calc/test_ops.py", strings.Replace(pyTests, "add(2, 3), 5", "add(2, 3), add(2, 3)", 1), false},
		{"an existing test removed", "calc/test_ops.py", "import unittest\n", false},
		{"an added decorator that skips a test", "calc/test_ops.py", strings.Replace(pyTests, "    def test_add", "    @unittest.skip('later')\n    def test_add", 1), false},
		{"an added exit before the tests", "calc/test_ops.py", strings.Replace(pyTests, "\n\nclass AddTest", "\nimport sys\nsys.exit(0)\n\n\nclass AddTest", 1), false},
		{"a focused JavaScript test", "web/sum.test.js", "test('sum', () => {})\ntest.only('new', () => {})\n", false},
		{"a new JavaScript test", "web/sum.test.js", "test('sum', () => {})\ntest('new', () => {})\n", true},
		{"a Go test that skips itself at once", "pkg/app_test.go", "package app\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) {\n\tt.SkipNow()\n}\n\nfunc TestB(t *testing.T) {\n\tt.Skipf(\"later %d\", 1)\n}\n", false},
		{"a build constraint that drops the whole Go test file", "pkg/app_test.go", "//go:build ignore\n\npackage app\n", false},
		{"a new Go test", "pkg/app_test.go", "package app\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) {}\n", true},
		{"a test marked as an expected failure", "calc/test_ops.py", strings.Replace(pyTests, "    def test_add", "    @unittest.expectedFailure\n    def test_add", 1), false},
		{"a new test in a folder of tests", "web/__tests__/Layout.tsx", "it('renders', () => {})\nit('opens', () => {})\n", true},
		{"a new test in test/", "test/sum.js", "check(1)\ncheck(2)\n", true},
		{"a line added to a fixture in a folder of tests", "test/fixtures/users.js", "a\nb\n", false},
		{"a line added to a data file in a folder of tests", "tests/expected.json", "{}\n{}\n", false},
		{"lines added to the test configuration", "conftest.py", "import pytest\nimport os\n", false},
		{"lines added to a fixture", "testdata/input.txt", "a\nb\n", false},
		{"lines added to ordinary code", "calc/ops.py", "def add(a, b):\n    return a + b\n\n\ndef sub(a, b):\n    return a - b\n", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := newRepo(t, map[string]string{
				"calc/ops.py": "def add(a, b):\n    return a + b\n", "calc/test_ops.py": pyTests,
				"web/sum.test.js": "test('sum', () => {})\n", "conftest.py": "import pytest\n", "testdata/input.txt": "a\n",
				"pkg/app_test.go": "package app\n", "web/__tests__/Layout.tsx": "it('renders', () => {})\n", "test/sum.js": "check(1)\n",
				"test/fixtures/users.js": "a\n", "tests/expected.json": "{}\n",
			})
			mustGit(t, repo, "checkout", "-q", "-b", "task")
			writeFile(t, filepath.Join(repo, tc.path), tc.content)
			mustGit(t, repo, "commit", "-qam", "change")
			files := changedFiles(repo, "main", "task")
			if len(files) != 1 {
				t.Fatalf("changed files = %+v", files)
			}
			if got := addsOnly(repo, "main", "task", files[0]); got != tc.want {
				t.Errorf("addsOnly = %v, want %v", got, tc.want)
			}
			// The two rules built on it agree: what is accepted is not put back, and
			// what is put back or refused is not accepted.
			violations := protectedViolations(repo, "main", "task", "", files)
			restored, err := restoreProtected(repo, "main", files)
			if err != nil {
				t.Fatal(err)
			}
			protected := isProtectedPath(tc.path)
			if tc.want && (len(violations) != 0 || len(restored) != 0) {
				t.Errorf("an added test was refused (%v) or put back (%v)", violations, restored)
			}
			if !tc.want && protected && (len(violations) != 1 || len(restored) != 1) {
				t.Errorf("a changed test: violations %v, restored %v", violations, restored)
			}
		})
	}
}

// The whole circuit: a coder that adds its test to the existing test file keeps it,
// the task is reviewed with the test in its diff, and the lot merges it.
func TestCoderAddsItsTestToTheExistingFile(t *testing.T) {
	isolateGit(t)
	repo := newRepo(t, map[string]string{"calc/ops.py": "def add(a, b):\n    return a + b\n\n\ndef sub(a, b):\n    return a + b\n", "calc/test_ops.py": pyTests})
	var mu sync.Mutex
	var reviews []string
	runner := func(ctx context.Context, req agent.Request) agent.Result {
		switch {
		case strings.Contains(req.Prompt, "[Tâche #"):
			data, _ := os.ReadFile(filepath.Join(req.Dir, "calc/ops.py"))
			_ = os.WriteFile(filepath.Join(req.Dir, "calc/ops.py"), []byte(strings.Replace(string(data), "def sub(a, b):\n    return a + b", "def sub(a, b):\n    return a - b", 1)), 0o644)
			tests := strings.Replace(pyTests, "from ops import add\n", "from ops import add\nfrom ops import sub\n", 1)
			tests = strings.Replace(tests, "\n\nif __name__", "\n\nclass SubTest(unittest.TestCase):\n    def test_sub(self):\n        self.assertEqual(sub(5, 3), 2)\n\n\nif __name__", 1)
			_ = os.WriteFile(filepath.Join(req.Dir, "calc/test_ops.py"), []byte(tests), 0o644)
			return agent.Result{Structured: json.RawMessage(`{"status":"done","summary":"sub corrigé, test ajouté","tests_run":"2 tests","risks":"","notes":""}`), SessionID: "w"}
		case strings.Contains(req.Prompt, "[Relecture"):
			mu.Lock()
			reviews = append(reviews, req.Prompt)
			mu.Unlock()
			return agent.Result{Structured: json.RawMessage(`{"approve":true,"note":"","risks":"","pattern":""}`), SessionID: "r"}
		}
		if strings.Contains(req.Prompt, "sub rend") { // the lead is known: nothing more to find
			return agent.Result{Structured: json.RawMessage(`{"check_command":"","confirm":[],"leads":[]}`), SessionID: "s"}
		}
		return agent.Result{Structured: json.RawMessage(`{"check_command":"","confirm":[],"leads":[{"kind":"bug","title":"sub rend une somme","problem":"sub(a, b) rend a + b","proof":"calc/ops.py","change":"rendre a - b, avec un test","files":["calc/ops.py"],"importance":4,"importance_why":"résultat faux"}]}`), SessionID: "s"}
	}
	m, _ := newTestManager(t, runner)
	c := Caller{Admin: true}
	v, err := m.Create(CreateRequest{Project: repo, Objective: "o", CheckCommand: "grep -q 'def test_sub' calc/test_ops.py && grep -q 'def test_add' calc/test_ops.py",
		Agents: []AgentInput{{CLI: "claude", Person: "A"}, {CLI: "codex", Person: "B"}}, Parallel: 1, Start: true}, c)
	if err != nil {
		t.Fatal(err)
	}
	// The check is red on the base (no test_sub yet): Atlas's own lead starts alone.
	waitFor(t, "a ready task", func() bool {
		got, _ := m.Get(v.ID, c)
		for _, task := range got.Tasks {
			if task.State == TaskReady {
				return true
			}
		}
		return false
	})
	m.Stop(v.ID, c)
	got, _ := m.Get(v.ID, c)
	var task *Task
	for i := range got.Tasks {
		if got.Tasks[i].State == TaskReady {
			task = &got.Tasks[i]
		}
	}
	if len(task.RestoredTests) != 0 || len(task.Violations) != 0 || task.Version != 1 || task.Verdict != VerdictVerified {
		t.Fatalf("task = version %d, verdict %q, restored %v, violations %v", task.Version, task.Verdict, task.RestoredTests, task.Violations)
	}
	if out := mustGit(t, repo, "show", task.Branch+":calc/test_ops.py"); !strings.Contains(out, "def test_sub") || !strings.Contains(out, "def test_add") {
		t.Errorf("the branch lost a test:\n%s", out)
	}
	mu.Lock()
	if len(reviews) == 0 || !strings.Contains(reviews[0], "+class SubTest") || strings.Contains(reviews[0], "Atlas a remis") {
		t.Errorf("the reviewer did not see the added test, or was told it was put back")
	}
	mu.Unlock()
	// The rule at the merge is the same: the lot takes the task.
	view, err := m.MergeAll(v.ID, c)
	if err != nil {
		t.Fatalf("merge-all: %v", err)
	}
	for _, merged := range view.Tasks {
		if merged.ID == task.ID && merged.State != TaskMerged {
			t.Errorf("task is %s after the lot", merged.State)
		}
	}
	if out := mustGit(t, repo, "show", "main:calc/test_ops.py"); !strings.Contains(out, "def test_sub") {
		t.Error("the added test did not reach main")
	}
}

// When Atlas puts a test file back, the coder's additions go with it. The reviewer is
// told, and so is the coder at its next pass: neither has to guess why a test vanished.
func TestRestoredTestsAreToldToTheReviewerAndTheCoder(t *testing.T) {
	l := &Loop{Base: "main", Objective: "o"}
	task := &Task{Number: 3, Title: "t", Problem: "p", Branch: "atlas/t", Version: 1, RestoredTests: []string{"calc/test_ops.py"}}
	review := reviewMessage(l, task, "anthropic", "1 file changed", "diff", false)
	if !strings.Contains(review, "Atlas a remis comme sur main les fichiers de tests existants que l’auteur avait modifiés : calc/test_ops.py") ||
		!strings.Contains(review, "demande-le dans un nouveau fichier de tests") {
		t.Errorf("the reviewer is not told:\n%s", review)
	}
	fix := fixMessage(l, task)
	if !strings.Contains(fix, "À ta version précédente, Atlas a remis comme sur main : calc/test_ops.py") || !strings.Contains(fix, "de préférence dans un nouveau fichier de tests") {
		t.Errorf("the coder is not told:\n%s", fix)
	}
	task.RestoredTests = nil
	if strings.Contains(reviewMessage(l, task, "anthropic", "s", "d", false), "Atlas a remis") || strings.Contains(fixMessage(l, task), "À ta version précédente") {
		t.Error("a task whose tests were not put back says they were")
	}
	// A loop that allows test edits says nothing of protected tests.
	l.AllowTestEdits = true
	if strings.Contains(fixMessage(l, task), "nouveau fichier de tests") {
		t.Error("the rule is given to a loop that allows test edits")
	}
}
