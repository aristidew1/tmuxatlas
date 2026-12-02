// Package autoloop runs autonomous improvement loops on a git project.
//
// A loop gives an objective to a few agents (Claude, Codex, Antigravity accounts).
// Atlas does everything that costs no token: it runs the project's checks, keeps a
// map of the project, deduplicates leads, commits, merges. Agents only do what needs
// judgment, each with the smallest context that suffices, in sessions kept warm:
//
//  1. Atlas checks the project; a failing check becomes a lead with its proof.
//  2. Scouts of different model families look for leads, read-only, and confirm the
//     leads found by the others.
//  3. A lead starts by itself when it matters (importance 4 or 5) and two families,
//     or Atlas's own check, saw it. The user decides the others.
//  4. A coder fixes one task on its own branch; Atlas commits and runs the checks.
//  5. An agent of another family reviews the diff.
//  6. The user merges.
package autoloop

import (
	"strings"
	"time"

	"github.com/LosFurina/tmuxatlas/pkg/autoloop/agent"
)

// Loop states.
const (
	LoopRunning  = "running"
	LoopStopped  = "stopped"
	LoopFinished = "finished" // nothing left to find or do; resumes on a new decision
	LoopBudget   = "budget"   // daily token budget spent; resumes the next day
)

// Task states, in order of a task's life.
const (
	TaskLead      = "lead"      // found, waits for a go-ahead
	TaskApproved  = "approved"  // go-ahead given, waits for a coder
	TaskCoding    = "coding"    // a coder works on it (Atlas checks right after)
	TaskReviewing = "reviewing" // waits for, or gets, a review by another family
	TaskReady     = "ready"     // coded, checked, reviewed: the user can merge
	TaskFailed    = "failed"    // the check still fails after the retries
	TaskMerged    = "merged"
	TaskRejected  = "rejected" // refused by the user, never coded
	TaskDropped   = "dropped"  // the coder found nothing to change
)

// Action kinds.
const (
	ActScout  = "scout"
	ActFix    = "fix"
	ActReview = "review"
	ActCheck  = "check" // Atlas only, no agent
	ActPlan   = "plan"
)

// Loop modes and plan states.
const (
	ModeFix          = "fix"
	ModeBuild        = "build"
	PlanDrafting     = "drafting"
	PlanProposed     = "proposed"
	PlanAccepted     = "accepted"
	SourcePlan       = "plan"
	VerdictVerified  = "verified"
	VerdictRefuted   = "refuted"
	VerdictUnchecked = "unverified"
)

// SourceAtlas marks leads found by Atlas's own checks.
const SourceAtlas = "atlas"

// Limits that keep a loop from burning tokens.
const (
	maxLeadsPerScout = 3
	maxFixAttempts   = 3 // coder passes on one task before it is marked failed
	maxReviewRounds  = 2 // review rejections before the user decides
)

// AgentSpec is an account that works in a loop.
type AgentSpec struct {
	ID     string `json:"id"`
	CLI    string `json:"cli"`
	Person string `json:"person,omitempty"`
	Model  string `json:"model,omitempty"`
	Effort string `json:"effort,omitempty"`
	Paused bool   `json:"paused,omitempty"`
	// HomePerson is the account the agent was created with, when it now works on
	// another one (Claude relay: same folder, same conversation, another account).
	HomePerson string `json:"home_person,omitempty"`
}

// Family returns the agent's model family.
func (a AgentSpec) Family() string { return agent.Family(a.CLI, a.Model) }

// AccountKey identifies the account behind an agent: quotas are per account.
func (a AgentSpec) AccountKey() string { return a.CLI + ":" + a.Person }

func agentID(cli, person, model string) string {
	id := cli + ":" + person
	if model != "" {
		id += ":" + model
	}
	return id
}

// Check is a result observed by Atlas.
type Check struct {
	Command    string    `json:"command"`
	ExitCode   int       `json:"exit_code"`
	Passed     bool      `json:"passed"`
	Output     string    `json:"output,omitempty"`
	DurationMs int64     `json:"duration_ms"`
	At         time.Time `json:"at"`
}

// Review is the verdict of an agent on a coded task.
type Review struct {
	AgentID    string `json:"agent_id"`
	Family     string `json:"family"`
	Approve    bool   `json:"approve"`
	Note       string `json:"note,omitempty"`
	Risks      string `json:"risks,omitempty"`
	SameFamily bool   `json:"same_family,omitempty"` // no other family was available
	// Round is the version of the task that was reviewed.
	Round int       `json:"round"`
	At    time.Time `json:"at"`
}

// Task is one problem: a lead until it gets the go-ahead, then a change on its branch.
type Task struct {
	ExperimentHistory []Experiment `json:"experiment_history,omitempty"`
	ID                string       `json:"id"`
	Number            int          `json:"number"`
	Kind              string       `json:"kind"`
	Title             string       `json:"title"`
	Problem           string       `json:"problem"`
	Proof             string       `json:"proof,omitempty"`
	Change            string       `json:"change,omitempty"`
	Files             []string     `json:"files,omitempty"`
	Importance        int          `json:"importance"`
	Why               string       `json:"importance_why,omitempty"`
	// SeenBy lists the families (or "atlas") that found or confirmed the lead.
	SeenBy  []string `json:"seen_by"`
	FoundBy string   `json:"found_by"`
	State   string   `json:"state"`
	// AutoApproved is set when the lead started without the user.
	AutoApproved bool   `json:"auto_approved,omitempty"`
	Branch       string `json:"branch,omitempty"`
	Base         string `json:"base,omitempty"` // commit the branch started from
	CodedBy      string `json:"coded_by,omitempty"`
	CoderFamily  string `json:"coder_family,omitempty"`
	Attempts     int    `json:"attempts,omitempty"`
	// Version counts the coded versions; reviews apply to one version.
	Version int `json:"version,omitempty"`
	// ReviewRounds counts the reviewers' rejections.
	ReviewRounds int         `json:"review_rounds,omitempty"`
	Summary      string      `json:"summary,omitempty"` // what the coder changed
	Risks        string      `json:"risks,omitempty"`
	TestsRun     string      `json:"tests_run,omitempty"`
	Experiment   *Experiment `json:"experiment,omitempty"`
	LastCheck    *Check      `json:"last_check,omitempty"`
	// Verdict is verified (Atlas's checks passed), refuted or unverified (no check).
	Verdict string `json:"verdict,omitempty"`
	// Violations are the diff rules the last version broke (tests, paths, metrics).
	Violations []string `json:"violations,omitempty"`
	// RestoredTests are existing tests the coder changed and Atlas put back.
	RestoredTests []string       `json:"restored_tests,omitempty"`
	Metrics       []MetricResult `json:"metrics,omitempty"`
	// Order places a plan step (build loops); 0 for other tasks.
	Order int `json:"order,omitempty"`
	// DependsOn holds prerequisite task numbers. Nil preserves the order of older plans.
	DependsOn []int `json:"depends_on"`
	// Parent is the branch a plan step stacks on while the previous step is unmerged.
	Parent     string `json:"parent,omitempty"`
	CoderModel string `json:"coder_model,omitempty"`
	// BaseRed: the check also fails on the base without this change, so the failure
	// is not this task's fault.
	BaseRed bool     `json:"base_red,omitempty"`
	Reviews []Review `json:"reviews,omitempty"`
	// Note is the latest instruction for the next coder: a review note, a merge
	// conflict, a retry after a failed check.
	Note          string                `json:"note,omitempty"`
	NeedsSync     bool                  `json:"needs_sync,omitempty"` // the base moved under a conflict
	Interrupted   bool                  `json:"interrupted,omitempty"`
	RejectReason  string                `json:"reject_reason,omitempty"`
	DiffStat      string                `json:"diff_stat,omitempty"`
	Prediction    *StrategyDecision     `json:"prediction,omitempty"`
	HumanDecision string                `json:"human_decision,omitempty"`
	Evaluation    *EvaluationCase       `json:"evaluation,omitempty"`
	Observations  []DeliveryObservation `json:"observations,omitempty"`
	Reverts       string                `json:"reverts,omitempty"`
	Delivery      *DeliveryProof        `json:"delivery,omitempty"`
	Candidate     string                `json:"candidate,omitempty"`
	MergeCommit   string                `json:"merge_commit,omitempty"`
	Spent         agentUsage            `json:"spent"`
	Created       time.Time             `json:"created"`
	Updated       time.Time             `json:"updated"`
	// Outside are the entries of Files known to be outside the project (another
	// repository of the machine, a host, a sentence): sorted by Atlas, see outside.go.
	Outside      []string `json:"outside,omitempty"`
	FilesChecked bool     `json:"files_checked,omitempty"`
	// OutsideAll is computed for the page: nothing of the task is in the project, so
	// no agent can be sent on it.
	OutsideAll bool `json:"outside_all,omitempty"`
	// Disputed and HeldBy are computed for the page, never stored: a ready task whose
	// current version a reviewer refused, and the number of the disputed step a ready
	// task builds on. Neither goes into « Tout fusionner ».
	Disputed bool `json:"disputed,omitempty"`
	HeldBy   int  `json:"held_by,omitempty"`
}

type agentUsage = agent.Usage

// Contested reports a ready task that reached the user without the reviewers'
// agreement: a reviewer refused the version waiting to be merged.
func (t *Task) Contested() bool {
	if t.State != TaskReady {
		return false
	}
	for _, r := range t.Reviews {
		if r.Round == t.Version && !r.Approve {
			return true
		}
	}
	return false
}

// FirstPass reports a task approved at its first review: reviewed, and never refused.
func (t *Task) FirstPass() bool {
	for _, r := range t.Reviews {
		if !r.Approve {
			return false
		}
	}
	return len(t.Reviews) > 0
}

// mergeHolds returns, for each ready task that must not be merged in a lot, the
// number of the contested task behind it: its own number when it is contested, the
// contested step it builds on otherwise (declared prerequisite or stacked branch).
// Merging a step carries the steps under it, so they are decided one by one.
func mergeHolds(l *Loop) map[string]int {
	holds := map[string]int{}
	for _, t := range l.Tasks {
		if t.Contested() {
			holds[t.ID] = t.Number
		}
	}
	for changed := len(holds) > 0; changed; {
		changed = false
		for _, t := range l.Tasks {
			if _, held := holds[t.ID]; held || t.State != TaskReady {
				continue
			}
			for _, earlier := range l.Tasks {
				number, held := holds[earlier.ID]
				if !held || earlier.State != TaskReady {
					continue
				}
				declared := t.DependsOn != nil && planPrerequisite(t, earlier)
				stacked := earlier.Branch != "" && earlier.Branch == t.Parent
				if declared || stacked {
					holds[t.ID] = number
					changed = true
					break
				}
			}
		}
	}
	return holds
}

// Seen reports whether family already saw the lead.
func (t *Task) Seen(family string) bool {
	for _, f := range t.SeenBy {
		if f == family {
			return true
		}
	}
	return false
}

// Confirmed reports whether two families, or Atlas's own check, saw the lead.
func (t *Task) Confirmed() bool {
	if t.Seen(SourceAtlas) {
		return true
	}
	families := 0
	for _, f := range t.SeenBy {
		if f != SourceAtlas {
			families++
		}
	}
	return families >= 2
}

// RequiredReviews returns how many families must approve the task.
func (t *Task) RequiredReviews() int {
	if t.Importance >= 5 {
		return 2
	}
	return 1
}

// Open reports whether the task still waits for something.
func (t *Task) Open() bool {
	switch t.State {
	case TaskLead, TaskApproved, TaskCoding, TaskReviewing, TaskReady, TaskFailed:
		return true
	}
	return false
}

// Loop is an objective on a project, given to a few agents.
type Loop struct {
	ID        string `json:"id"`
	Owner     string `json:"owner,omitempty"`
	OwnerName string `json:"owner_name,omitempty"`
	Name      string `json:"name"`
	Project   string `json:"project"`
	// Base is the branch tasks start from and are merged into.
	Base      string `json:"base"`
	Objective string `json:"objective"`
	// Expert is the ready-made expert the loop was created with, if any: its text
	// is frozen here and added to the agents' instructions.
	Expert *LoopExpert `json:"expert,omitempty"`
	// CheckCommand is run by Atlas after each change and to look for failures.
	DeliveryMode     string           `json:"delivery_mode,omitempty"`
	DeliveryKind     string           `json:"delivery_kind,omitempty"`
	DeliveryStrategy string           `json:"delivery_strategy,omitempty"`
	ObjectiveCheck   string           `json:"objective_check,omitempty"`
	PendingDelivery  *pendingDelivery `json:"pending_delivery,omitempty"`
	CheckCommand     string           `json:"check_command,omitempty"`
	// CheckProposal is a check nobody typed: found in the project's files or proposed
	// by an agent, tried on the base before it is adopted. It stays once adopted, to
	// say where the loop's check comes from. CheckRefused are the candidates set aside.
	CheckProposal *CheckProposal `json:"check_proposal,omitempty"`
	CheckRefused  []string       `json:"check_refused,omitempty"`
	Agents        []AgentSpec    `json:"agents"`
	// Parallel bounds the agents working at the same time.
	Parallel int `json:"parallel"`
	Priority int `json:"priority,omitempty"`
	// MaxWaiting stops scouting while that many leads wait for the user.
	MaxWaiting int `json:"max_waiting"`
	// AutoStart lets confirmed leads of importance 4 and 5 start without the user.
	AutoStart bool `json:"auto_start"`
	// DailyBudget bounds weighted tokens per day (0 = no bound).
	DailyBudget int64 `json:"daily_budget,omitempty"`
	// Mode is "fix" (scouts look for problems) or "build" (a planner proposes the
	// steps of a feature, the user accepts the plan).
	Mode        string `json:"mode,omitempty"`
	PlanStatus  string `json:"plan_status,omitempty"` // drafting, proposed, accepted
	PlanSummary string `json:"plan_summary,omitempty"`
	PlanNote    string `json:"plan_note,omitempty"` // the user's request for a new plan
	// Diff rules checked by Atlas.
	AllowTestEdits bool     `json:"allow_test_edits,omitempty"`
	Forbidden      []string `json:"forbidden,omitempty"`
	MaxFiles       int      `json:"max_files,omitempty"`
	Metrics        []Metric `json:"metrics,omitempty"`
	// Models compares models per role on results.
	Models map[string]*ModelStat `json:"models,omitempty"`
	// LastActivity is the end of the latest action (stall alert).
	LastActivity time.Time `json:"last_activity,omitempty"`
	State        string    `json:"state"`
	StateNote    string    `json:"state_note,omitempty"`
	Tasks        []*Task
	NextNumber   int `json:"next_number"`
	// RefusedHints are the user's reasons for refusals, given to scouts.
	RefusedHints []string `json:"refused_hints,omitempty"`
	// EmptyScouts counts, per family, the last scouts in a row that found nothing new.
	EmptyScouts map[string]int `json:"empty_scouts,omitempty"`
	// LastScout records when each family last scouted (rotation).
	LastScout map[string]time.Time `json:"last_scout,omitempty"`
	// CheckedHead is the base commit Atlas last checked.
	CheckedHead string `json:"checked_head,omitempty"`
	// CheckSnoozed is the base commit on which the user refused Atlas's check lead:
	// Atlas proposes it again only once the base has moved.
	CheckSnoozed string      `json:"check_snoozed,omitempty"`
	Spent        Spending    `json:"spent"`
	Created      time.Time   `json:"created"`
	Updated      time.Time   `json:"updated"`
	Sessions     SessionBook `json:"sessions,omitempty"`
}

// Spending sums the tokens of a loop.
type Spending struct {
	Total       agentUsage `json:"total"`
	Day         string     `json:"day"` // YYYY-MM-DD, local time
	DayWeighted int64      `json:"day_weighted"`
	Actions     int        `json:"actions"`
	Resumed     int        `json:"resumed"` // actions that reused a warm session
}

func (s *Spending) add(u agentUsage, resumed bool, now time.Time) {
	day := now.Format("2006-01-02")
	if s.Day != day {
		s.Day, s.DayWeighted = day, 0
	}
	s.Total = s.Total.Add(u)
	s.DayWeighted += u.Weighted()
	s.Actions++
	if resumed {
		s.Resumed++
	}
}

// dayWeighted returns today's weighted spending.
func (s Spending) dayWeighted(now time.Time) int64 {
	if s.Day != now.Format("2006-01-02") {
		return 0
	}
	return s.DayWeighted
}

func (l *Loop) task(id string) *Task {
	for _, t := range l.Tasks {
		if t.ID == id {
			return t
		}
	}
	return nil
}

func (l *Loop) agentSpec(id string) *AgentSpec {
	for i := range l.Agents {
		if l.Agents[i].ID == id {
			return &l.Agents[i]
		}
	}
	return nil
}

// families returns the distinct families of the loop's agents.
func (l *Loop) families() []string {
	seen := map[string]bool{}
	var out []string
	for _, a := range l.Agents {
		if f := a.Family(); !seen[f] {
			seen[f] = true
			out = append(out, f)
		}
	}
	return out
}

func (l *Loop) countState(state string) int {
	n := 0
	for _, t := range l.Tasks {
		if t.State == state {
			n++
		}
	}
	return n
}

// slug turns a title into a branch-safe word list.
func slug(s string, max int) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(foldAccents(s)) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			dash = false
		default:
			if !dash && b.Len() > 0 {
				b.WriteByte('-')
				dash = true
			}
		}
		if b.Len() >= max {
			break
		}
	}
	return strings.Trim(b.String(), "-")
}

var accentFolder = strings.NewReplacer(
	"à", "a", "â", "a", "ä", "a", "á", "a", "ç", "c", "é", "e", "è", "e", "ê", "e", "ë", "e",
	"î", "i", "ï", "i", "í", "i", "ô", "o", "ö", "o", "ó", "o", "ù", "u", "û", "u", "ü", "u", "ú", "u",
	"œ", "oe", "æ", "ae", "ÿ", "y", "ñ", "n",
)

func foldAccents(s string) string { return accentFolder.Replace(strings.ToLower(s)) }
