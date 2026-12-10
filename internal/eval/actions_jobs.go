package eval

import (
	"fmt"
	"strconv"

	"github.com/damienaulombard/pipewise/internal/actions"
	"github.com/damienaulombard/pipewise/internal/config"
)

// WorkflowResult is the evaluation of a GitHub Actions workflow.
type WorkflowResult struct {
	// Jobs are the jobs that run steps, in file order, with the jobs of
	// the local reusable workflows a job calls in its place.
	Jobs []ActionsJobResult
	// Problems are job-level `if:` GitHub would reject.
	Problems []WorkflowProblem
}

// WorkflowProblem is a problem found in a workflow file.
type WorkflowProblem struct {
	config.Problem
	// File is the workflow it is in, from the repository root; empty for
	// the analysed workflow.
	File string
}

// ActionsJobResult holds a GitHub Actions job's verdict for each event.
type ActionsJobResult struct {
	// Name is the job id; for a job of a local reusable workflow, the
	// calling job's name and the job id, as in `build/compile`, or
	// `a/b/c` through nested calls.
	Name string
	// File is the workflow the job is written in, from the repository
	// root; empty for the analysed workflow.
	File     string
	Job      *actions.Job
	Verdicts [3]Verdict
	// Reasons say, for each event, what decided the verdict.
	Reasons [3]ActionsReason
}

// On returns the job's verdict for ev.
func (r ActionsJobResult) On(ev Event) Verdict { return r.Verdicts[ev] }

// ActionsReason says what decided a GitHub Actions job's verdict on one
// event.
type ActionsReason struct {
	// Event is the GitHub event the simulated event is: `pull_request` or
	// `push`.
	Event string
	// Trigger is what the `on:` of the analysed workflow decided.
	Trigger TriggerResult
	// Ifs are the `if:` of the calling jobs, outermost first, then the
	// job's own.
	Ifs []IfResult
	// Needs are the jobs needed by the calling jobs, then by the job.
	Needs []NeedResult
	// Sure is false when the verdict is Maybe.
	Sure bool
	// Unknowns are what pipewise cannot see and the verdict depends on.
	Unknowns []string
}

// IfResult is one job-level `if:` evaluated on an event.
type IfResult struct {
	// Job is the name of the job it belongs to, File the workflow it is
	// written in (empty for the analysed workflow) and Line its line.
	Job   string
	File  string
	Line  int
	Expr  string
	Truth Truth
}

// NeedResult is a needed job and its verdict on the event.
type NeedResult struct {
	Job     string
	Verdict Verdict
}

// EvaluateWorkflow decides, for every job of w, whether it runs on a pull
// request targeting the default branch, on a push to it, and on a tag, and
// records what decided each verdict.
//
// A job's verdict combines the workflow's `on:`, its `if:` and its needs:
// following GitHub, a job whose needed job is skipped is skipped, unless its
// `if:` calls a status function that lets it continue. The jobs of a local
// reusable workflow take the `on:` of w, and the `if:` and needs of the
// jobs calling them. A job calling a workflow pipewise did not read gets
// no verdict.
func EvaluateWorkflow(w *actions.Workflow, defaultBranch string) *WorkflowResult {
	e := &workflowEval{
		exprs: map[string]*ActionsExpr{}, reported: map[string]bool{}, res: &WorkflowResult{},
		sizes: map[*actions.Workflow]int{},
	}
	var gate [3]Verdict
	var base [3]ActionsReason
	for _, ev := range Events {
		e.ctx[ev] = NewActionsContext(ev, defaultBranch)
		t := WorkflowStarts(w.Triggers, ev, defaultBranch)
		gate[ev] = t.Verdict
		base[ev] = ActionsReason{Event: githubEvent(ev), Trigger: t}
		if t.Verdict == Maybe {
			base[ev].Unknowns = []string{"on." + base[ev].Event + "." + t.Filter}
		}
	}
	e.workflow(w, "", "", gate, base)
	return e.res
}

// githubEvent is the GitHub event of a simulated event.
func githubEvent(ev Event) string {
	if ev == MergeRequest {
		return "pull_request"
	}
	return "push"
}

// maxWorkflowJobs bounds the jobs evaluated for one analysed workflow, its
// own and those of the reusable workflows it calls, each call counted
// again. Calls nest ten levels deep, so expanding every one could give
// billions of jobs; GitHub itself runs at most 256 jobs from a matrix and,
// in practice, far fewer per workflow run. A call that would go past it is
// not expanded and is reported.
const maxWorkflowJobs = 256

// maxCounted is where counting the jobs a call would add stops: past it,
// the count is maxCounted+1.
const maxCounted = 1_000_000

type workflowEval struct {
	ctx      [3]*ActionsContext
	exprs    map[string]*ActionsExpr
	reported map[string]bool
	res      *WorkflowResult
	// evaluated counts the jobs evaluated so far, sizes the jobs each
	// called workflow brings, calls included.
	evaluated int
	sizes     map[*actions.Workflow]int
}

// size counts the jobs of w and of the workflows it calls, up to
// maxCounted+1.
func (e *workflowEval) size(w *actions.Workflow) int {
	if n, ok := e.sizes[w]; ok {
		return n
	}
	n := 0
	for _, j := range w.Jobs {
		n++
		if j.Uses != nil && j.Uses.Workflow != nil {
			n += e.size(j.Uses.Workflow)
		}
	}
	n = min(n, maxCounted+1)
	e.sizes[w] = n
	return n
}

// ajob is a job of one call of a workflow, evaluated once its needs are.
type ajob struct {
	job        *actions.Job
	busy, done bool
	verdicts   [3]Verdict
	reasons    [3]ActionsReason
}

// workflow evaluates the jobs of w, called with the name prefix and from
// file, under the verdicts gate of what calls it and their reasons base.
func (e *workflowEval) workflow(w *actions.Workflow, prefix, file string, gate [3]Verdict, base [3]ActionsReason) {
	e.evaluated += len(w.Jobs)
	jobs := map[string]*ajob{}
	for _, j := range w.Jobs {
		jobs[j.Name] = &ajob{job: j}
	}
	var visit func(n *ajob)
	visit = func(n *ajob) {
		if n.busy || n.done {
			return
		}
		n.busy = true
		for _, need := range n.job.Needs {
			if m, ok := jobs[need]; ok {
				visit(m)
			}
		}
		for _, ev := range Events {
			n.verdicts[ev], n.reasons[ev] = e.job(n.job, prefix, file, ev, gate[ev], base[ev], jobs)
		}
		n.busy, n.done = false, true
	}
	for _, j := range w.Jobs {
		n := jobs[j.Name]
		visit(n)
		switch {
		case j.Uses == nil:
			e.res.Jobs = append(e.res.Jobs, ActionsJobResult{
				Name: prefix + j.Name, File: file, Job: j, Verdicts: n.verdicts, Reasons: n.reasons,
			})
		case j.Uses.Workflow == nil:
		case e.evaluated+e.size(j.Uses.Workflow) > maxWorkflowJobs:
			count := strconv.Itoa(e.size(j.Uses.Workflow))
			if e.size(j.Uses.Workflow) > maxCounted {
				count = "more than " + strconv.Itoa(maxCounted)
			}
			e.res.Problems = append(e.res.Problems, WorkflowProblem{
				Problem: config.Problem{Kind: actions.KindUnresolvedWorkflow, Job: prefix + j.Name, Line: j.Uses.Line,
					Message: fmt.Sprintf("uses: %s: its %s jobs would bring the jobs of the analysed workflow past %d, "+
						"the most pipewise evaluates; its jobs are not analysed", j.Uses.Ref, count, maxWorkflowJobs)},
				File: file,
			})
		default:
			e.workflow(j.Uses.Workflow, prefix+j.Name+"/", j.Uses.Path, n.verdicts, n.reasons)
		}
	}
}

// job decides the verdict of j on ev, under the verdict gate of what starts
// or calls it, whose reason is base.
func (e *workflowEval) job(j *actions.Job, prefix, file string, ev Event, gate Verdict, base ActionsReason, jobs map[string]*ajob) (Verdict, ActionsReason) {
	why := ActionsReason{
		Event:   base.Event,
		Trigger: base.Trigger,
		Ifs:     append([]IfResult{}, base.Ifs...),
		Needs:   append([]NeedResult{}, base.Needs...),
	}
	own, unknowns := Runs, []string(nil)
	var x *ActionsExpr
	if j.If != "" {
		r := IfResult{Job: prefix + j.Name, File: file, Line: j.IfLine, Expr: j.If, Truth: Unknown}
		x = e.expr(j, prefix+j.Name, file)
		if x != nil {
			res := x.Eval(e.ctx[ev])
			r.Truth, unknowns = res.Truth, res.Unknowns
		} else {
			unknowns = []string{"an invalid if:"}
		}
		why.Ifs = append(why.Ifs, r)
		switch r.Truth {
		case False:
			own = Skipped
		case Unknown:
			own = Maybe
		}
	}
	skipped, maybe := false, []string(nil)
	for _, need := range j.Needs {
		m, ok := jobs[need]
		if !ok {
			continue
		}
		// A job not decided yet needs itself, through needs GitHub rejects.
		v := Maybe
		if m.done {
			v = m.verdicts[ev]
		}
		why.Needs = append(why.Needs, NeedResult{Job: prefix + need, Verdict: v})
		switch v {
		case Skipped:
			skipped = true
		case Maybe:
			maybe = append(maybe, "needs."+need)
		}
	}
	always := x != nil && x.calls("always")
	var status []string
	for _, f := range []string{"failure", "cancelled"} {
		if x != nil && x.calls(f) {
			status = append(status, f+"()")
		}
	}
	switch {
	case skipped && len(status) > 0:
		// Whether the job continues depends on how earlier jobs end.
		own, unknowns = Maybe, status
	case skipped && !always:
		own, unknowns = Skipped, nil
	case !skipped && len(maybe) > 0 && !always && own != Skipped:
		own, unknowns = Maybe, append(unknowns, maybe...)
	}
	v := combine(gate, own)
	if v == Maybe {
		if gate == Maybe {
			why.Unknowns = merge(base.Unknowns)
		}
		if own == Maybe {
			why.Unknowns = merge(why.Unknowns, unknowns)
		}
	}
	why.Sure = v != Maybe
	return v, why
}

// combine applies the verdict of what starts or calls a job to the job's
// own: a job runs only if what starts it does.
func combine(gate, own Verdict) Verdict {
	switch {
	case gate == Skipped || own == Skipped:
		return Skipped
	case gate == Maybe || own == Maybe:
		return Maybe
	default:
		return Runs
	}
}

// expr parses the `if:` of j, once per condition. One GitHub would reject
// is reported once, on the first job it is met in, and gives nil.
func (e *workflowEval) expr(j *actions.Job, name, file string) *ActionsExpr {
	if x, ok := e.exprs[j.If]; ok {
		return x
	}
	x, err := ParseActionsExpr(j.If)
	if err != nil {
		msg := fmt.Sprintf("invalid if: of job %q: %v", j.Name, err)
		if key := file + "\x00" + strconv.Itoa(j.IfLine) + "\x00" + msg; !e.reported[key] {
			e.reported[key] = true
			e.res.Problems = append(e.res.Problems, WorkflowProblem{
				Problem: config.Problem{Kind: config.KindParseError, Job: name, Line: j.IfLine, Message: msg},
				File:    file,
			})
		}
		return nil
	}
	e.exprs[j.If] = x
	return x
}
