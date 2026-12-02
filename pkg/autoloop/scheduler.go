package autoloop

import (
	"slices"
	"sort"
	"time"
)

// assignment gives one action to one agent.
type assignment struct {
	Kind    string
	AgentID string
	TaskID  string
	// SameFamily marks a review by the author's family (no other family available).
	SameFamily bool
}

// planInput is what the planner needs to know besides the loop itself.
type planInput struct {
	Busy      map[string]bool // agents doing an action
	BusyTasks map[string]bool // tasks under an action
	Scouting  bool            // a scout already runs in this loop
	// Headroom returns how much quota an agent's account has left (0..1, 1 when unknown)
	// and whether it is blocked.
	Headroom func(a AgentSpec) (float64, bool)
	Now      time.Time
}

// plan decides what free agents do now. Most valuable work first: reviews unblock
// finished work, then approved tasks by importance, then one scout at a time.
func plan(l *Loop, in planInput) []assignment {
	if l.State != LoopRunning {
		return nil
	}
	busyCount := 0
	for _, b := range in.Busy {
		if b {
			busyCount++
		}
	}
	slots := l.Parallel - busyCount
	if l.Parallel <= 0 {
		slots = len(l.Agents) - busyCount
	}
	if slots <= 0 {
		return nil
	}

	type freeAgent struct {
		spec     AgentSpec
		headroom float64
	}
	var free []freeAgent
	for _, a := range l.Agents {
		if a.Paused || in.Busy[a.ID] {
			continue
		}
		h, blocked := 1.0, false
		if in.Headroom != nil {
			h, blocked = in.Headroom(a)
		}
		if blocked {
			continue
		}
		free = append(free, freeAgent{a, h})
	}
	// Accounts with the most quota left work first.
	sort.SliceStable(free, func(i, j int) bool { return free[i].headroom > free[j].headroom })

	var out []assignment
	take := func(i int, as assignment) {
		out = append(out, as)
		free = append(free[:i], free[i+1:]...)
		slots--
	}
	otherFamilyExists := func(family string) bool {
		for _, a := range l.Agents {
			if a.Family() != family {
				return true
			}
		}
		return false
	}

	// 1. Reviews, most important tasks first.
	reviewing := tasksIn(l, TaskReviewing, in.BusyTasks)
	for _, t := range reviewing {
		if slots <= 0 || len(free) == 0 {
			return out
		}
		approvedFamilies := approvalsThisRound(t)
		needAnotherFamily := otherFamilyExists(t.CoderFamily)
		best := -1
		for i, f := range free {
			fam := f.spec.Family()
			if reviewedThisRound(t, f.spec.ID) || approvedFamilies[fam] {
				continue
			}
			if needAnotherFamily && fam == t.CoderFamily {
				continue
			}
			if !needAnotherFamily && f.spec.ID == t.CodedBy && len(l.Agents) > 1 {
				continue
			}
			best = i
			break
		}
		if best >= 0 {
			take(best, assignment{Kind: ActReview, AgentID: free[best].spec.ID, TaskID: t.ID, SameFamily: !needAnotherFamily})
		}
	}

	// 2. Approved tasks: the agent that already worked on a task keeps it (its session
	// is warm and knows the task); otherwise the agent with the most headroom.
	for _, t := range tasksIn(l, TaskApproved, in.BusyTasks) {
		if slots <= 0 || len(free) == 0 {
			return out
		}
		if l.checkPending() {
			break // a candidate check is being tried: code once it is settled
		}
		if t.Order > 0 && !previousStepsDone(l, t) {
			continue
		}
		best := 0
		if t.CodedBy != "" {
			for i, f := range free {
				if f.spec.ID == t.CodedBy {
					best = i
					break
				}
			}
		}
		take(best, assignment{Kind: ActFix, AgentID: free[best].spec.ID, TaskID: t.ID})
	}

	// A build loop starts with a plan, written by one agent (read-only), revised on
	// the user's request; it has no scouts.
	if l.Mode == ModeBuild {
		if l.PlanStatus == PlanDrafting && !in.Scouting && slots > 0 && len(free) > 0 {
			out = append(out, assignment{Kind: ActPlan, AgentID: free[0].spec.ID})
		}
		return out
	}

	// 3. One scout at a time, while few leads wait for the user. Families take turns,
	// so that every model looks at the project and confirms the others' leads.
	if slots <= 0 || len(free) == 0 || in.Scouting || !scoutWanted(l) {
		return out
	}
	best := -1
	var bestLast time.Time
	for i, f := range free {
		fam := f.spec.Family()
		if l.EmptyScouts[fam] >= 2 && !hasUnconfirmed(l, fam) {
			continue
		}
		last := l.LastScout[fam]
		if best < 0 || last.Before(bestLast) {
			best, bestLast = i, last
		}
	}
	if best >= 0 {
		take(best, assignment{Kind: ActScout, AgentID: free[best].spec.ID})
	}
	return out
}

// scoutWanted reports whether a new scout is worth its tokens.
func scoutWanted(l *Loop) bool {
	if l.ObjectiveCheck != "" {
		return false
	}
	waiting := l.countState(TaskLead)
	max := l.MaxWaiting
	if max <= 0 {
		max = 3
	}
	return waiting < max
}

// hasUnconfirmed reports whether a lead waits for another family's opinion.
func hasUnconfirmed(l *Loop, family string) bool {
	for _, t := range l.Tasks {
		if t.State == TaskLead && !t.Seen(family) && !t.Confirmed() {
			return true
		}
	}
	return false
}

// tasksIn returns the tasks in a state, most important first, without busy ones.
func tasksIn(l *Loop, state string, busy map[string]bool) []*Task {
	var out []*Task
	for _, t := range l.Tasks {
		if t.State == state && !busy[t.ID] {
			out = append(out, t)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Importance != out[j].Importance {
			return out[i].Importance > out[j].Importance
		}
		return out[i].Number < out[j].Number
	})
	return out
}

// approvalsThisRound returns the families that approved the current version of a task.
func approvalsThisRound(t *Task) map[string]bool {
	out := map[string]bool{}
	for _, r := range t.Reviews {
		if r.Round == t.Version && r.Approve {
			out[r.Family] = true
		}
	}
	return out
}

func reviewedThisRound(t *Task, agentID string) bool {
	for _, r := range t.Reviews {
		if r.Round == t.Version && r.AgentID == agentID {
			return true
		}
	}
	return false
}

// autoApprove starts confirmed, important leads by themselves.
func autoApprove(l *Loop, now time.Time) []*Task {
	// Sorted here even when nothing starts alone: the page shows it on the lead.
	checkFiles(l)
	if !l.AutoStart {
		return nil
	}
	var started []*Task
	for _, t := range l.Tasks {
		// Plan steps start when the user accepts the plan, never one by one. A lead
		// that cites something outside the project waits for the user.
		if t.State == TaskLead && t.Order == 0 && t.Importance >= 4 && t.Confirmed() && len(t.Outside) == 0 {
			t.State = TaskApproved
			t.AutoApproved = true
			t.Updated = now
			started = append(started, t)
		}
	}
	return started
}

// idleReason explains why a running loop has nothing to do, or "" when it has.
// finished is true when nothing is left to find either.
func idleReason(l *Loop, anyBusy bool) (reason string, finished bool) {
	if anyBusy {
		return "", false
	}
	for _, t := range l.Tasks {
		switch t.State {
		case TaskApproved, TaskCoding, TaskReviewing:
			return "", false
		}
	}
	waiting := l.countState(TaskLead)
	if l.Mode == ModeBuild {
		switch {
		case l.PlanStatus == PlanDrafting:
			return "", false
		case l.PlanStatus == PlanProposed || waiting > 0:
			return "attend tes choix", false
		}
		return "plan terminé", true
	}
	if l.ObjectiveCheck != "" {
		if waiting > 0 {
			return "attend tes choix", false
		}
		return "scénario traité", true
	}
	if waiting > 0 && !scoutWanted(l) {
		return "attend tes choix", false
	}
	for _, f := range l.families() {
		if l.EmptyScouts[f] < 2 || hasUnconfirmed(l, f) {
			return "", false
		}
	}
	if waiting > 0 {
		return "attend tes choix", false
	}
	return "plus rien à trouver pour cet objectif", true
}

func sortStrings(s []string) { sort.Strings(s) }

func planPrerequisite(t, earlier *Task) bool {
	return earlier.Order > 0 && earlier.Order < t.Order &&
		(t.DependsOn == nil || slices.Contains(t.DependsOn, earlier.Number))
}

// previousStepsDone reports whether every prerequisite is ready, merged, or set aside.
func previousStepsDone(l *Loop, t *Task) bool {
	for _, o := range l.Tasks {
		if planPrerequisite(t, o) {
			switch o.State {
			case TaskReady, TaskMerged, TaskRejected, TaskDropped:
			default:
				return false
			}
		}
	}
	return true
}
