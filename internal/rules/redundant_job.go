package rules

import (
	"fmt"
	"strings"

	"github.com/damienaulombard/pipewise/internal/eval"
)

// redundantJob reports a job that surely runs on more than one of the
// events a change meets: the merge request, the default branch, the tag.
//
// Only "runs" verdicts count. A manual job does not run on its own, and a
// "maybe" is not certain: this rule never reports a redundancy it cannot
// prove from the configuration.
type redundantJob struct{}

func (redundantJob) ID() string { return "redundant-job" }

// eventPhrases and keepRules are indexed by eval.Event.
var eventPhrases = [...]string{"on the merge request", "on the default branch", "on the tag"}

var keepRules = [...]string{
	`$CI_PIPELINE_SOURCE == "merge_request_event"`,
	`$CI_COMMIT_BRANCH == $CI_DEFAULT_BRANCH`,
	`$CI_COMMIT_TAG`,
}

// actionsPhrases are eventPhrases for GitHub Actions, indexed by eval.Event.
var actionsPhrases = [...]string{"on the pull request", "on the push to the default branch", "on the tag"}

// surelyRuns returns the events a job surely runs on, given its verdicts.
func surelyRuns(verdicts [3]eval.Verdict) []eval.Event {
	var runs []eval.Event
	for _, ev := range eval.Events {
		if verdicts[ev] == eval.Runs {
			runs = append(runs, ev)
		}
	}
	return runs
}

// redundantMessage states that job runs on the events runs, named with
// phrases.
func redundantMessage(job string, runs []eval.Event, phrases [3]string) string {
	where := make([]string, len(runs))
	for i, ev := range runs {
		where[i] = phrases[ev]
	}
	return fmt.Sprintf("Job %q runs on %d events: %s.", job, len(runs), joinAnd(where))
}

func (r redundantJob) Check(a *Analysis) []Finding {
	var out []Finding
	for _, jr := range a.Result.Jobs {
		if jr.Job.Trigger {
			continue
		}
		runs := surelyRuns(jr.Verdicts)
		if len(runs) < 2 {
			continue
		}
		out = append(out, Finding{
			Rule:     r.ID(),
			Severity: Error,
			Job:      jr.Job.Name,
			Line:     jr.Job.Line,
			Message:  redundantMessage(jr.Job.Name, runs, eventPhrases),
			Explanation: "With merged results pipelines and no direct pushes to the default branch, " +
				"the merge request pipeline already tests the same content that lands on the default branch, " +
				"as long as the default branch has not moved since. A tag put on the resulting commit only names it. " +
				"Under these conditions, running the job again cannot find anything new; " +
				"it only costs runner time and delays the release.",
			Suggestion: suggestion(jr.Job.Name, keepRules[runs[0]], jr.Job.Only != nil || jr.Job.Except != nil),
		})
	}
	return out
}

// checkWorkflow is Check for the jobs of a GitHub Actions workflow, in a
// repository whose default branch is defaultBranch: the same verdicts
// count, the message and the fix are written for GitHub Actions.
func (r redundantJob) checkWorkflow(jobs []eval.ActionsJobResult, defaultBranch string) []Finding {
	keep := [...]string{
		"github.event_name == 'pull_request'",
		"github.ref == 'refs/heads/" + defaultBranch + "'",
		"startsWith(github.ref, 'refs/tags/')",
	}
	var out []Finding
	for _, jr := range jobs {
		runs := surelyRuns(jr.Verdicts)
		if len(runs) < 2 {
			continue
		}
		var fix strings.Builder
		fmt.Fprintf(&fix, "%s:\n", jr.Job.Name)
		if jr.Job.If != "" {
			fix.WriteString("  # replaces the current if:; keep its condition with &&\n")
		}
		fmt.Fprintf(&fix, "  if: %s\n", keep[runs[0]])
		out = append(out, Finding{
			Rule:     r.ID(),
			Severity: Error,
			Job:      jr.Name,
			File:     jr.File,
			Line:     jr.Job.Line,
			Message:  redundantMessage(jr.Name, runs, actionsPhrases),
			Explanation: "When pull requests must be up to date with the default branch before they merge, " +
				"and nobody pushes to it directly, the pull request run already tests the same content " +
				"that lands on the default branch, as long as the default branch has not moved since. " +
				"A tag put on the resulting commit only names it. Under these conditions, running the job again " +
				"cannot find anything new; it only costs runner minutes and delays the release.",
			Suggestion: fix.String(),
		})
	}
	return out
}

// RedundantCondition returns the rules: condition that keeps a job on the
// first event it surely runs on, the one the redundant-job suggestion prints;
// false when it surely runs on none.
func RedundantCondition(jr eval.JobResult) (string, bool) {
	for _, ev := range eval.Events {
		if jr.On(ev) == eval.Runs {
			return keepRules[ev], true
		}
	}
	return "", false
}

// suggestion keeps the job on one event. GitLab rejects rules next to
// only/except, so a job using them is told to drop them.
func suggestion(job, rule string, legacy bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s:\n", job)
	if legacy {
		b.WriteString("  # replaces only: and except:, which cannot be used with rules:\n")
	}
	fmt.Fprintf(&b, "  rules:\n    - if: %s\n", rule)
	return b.String()
}

// usedBy says which jobs use a default value, in the singular or plural.
func usedBy(jobs []string, what string) string {
	if len(jobs) == 1 {
		return fmt.Sprintf("job %s uses %s", jobs[0], what)
	}
	return fmt.Sprintf("jobs %s use %s", joinAnd(jobs), what)
}

// joinAnd joins "a", "b", "c" as "a, b and c". It takes two items or more.
func joinAnd(items []string) string {
	return strings.Join(items[:len(items)-1], ", ") + " and " + items[len(items)-1]
}
