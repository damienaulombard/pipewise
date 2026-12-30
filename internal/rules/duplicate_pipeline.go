package rules

import (
	"fmt"

	"github.com/damienaulombard/pipewise/internal/eval"
)

// duplicatePipeline reports, once per pipeline, the jobs that surely run
// both in the merge request pipeline and in the branch pipeline GitLab
// creates for the same push. As for redundant-job, only "runs" verdicts
// count, never "manual" or "maybe".
//
// It is the one rule that reports what it cannot prove: the project setting
// "Skip branch pipelines for merge requests" suppresses the branch pipeline,
// and counts as off as long as pipewise is not told otherwise.
type duplicatePipeline struct{}

func (duplicatePipeline) ID() string { return "duplicate-pipeline" }

// onePipelinePerPush creates a pipeline on each of the three events only.
var onePipelinePerPush = "workflow:\n  rules:\n" +
	"    - if: " + keepRules[eval.MergeRequest] + "\n" +
	"    - if: " + keepRules[eval.DefaultBranch] + "\n" +
	"    - if: " + keepRules[eval.Tag] + "\n"

func (r duplicatePipeline) Check(a *Analysis) []Finding {
	var names []string
	line := 0
	for _, jr := range a.Result.Jobs {
		if jr.Job.Trigger || jr.On(eval.MergeRequest) != eval.Runs || jr.BranchWithMR != eval.Runs {
			continue
		}
		if len(names) == 0 {
			line = jr.Job.Line
		}
		names = append(names, fmt.Sprintf("%q", jr.Job.Name))
	}
	if len(names) == 0 {
		return nil
	}

	msg := fmt.Sprintf("Job %s runs twice for the same push to a branch with an open merge request: "+
		"in the branch pipeline and in the merge request pipeline.", names[0])
	if len(names) > 1 {
		msg = fmt.Sprintf("%d jobs run twice for the same push to a branch with an open merge request, "+
			"in the branch pipeline and in the merge request pipeline: %s.", len(names), joinAnd(names))
	}
	fix := onePipelinePerPush
	if w := a.Pipeline.Workflow; w != nil && len(w.Rules) > 0 {
		fix = "# replaces the current workflow: rules:; carry over their other conditions\n" + fix
	}
	return []Finding{{
		Rule:     r.ID(),
		Severity: Warning,
		Line:     line,
		Message:  msg,
		Explanation: "When a branch has an open merge request, one push to it creates two pipelines, " +
			"one for the branch and one for the merge request, and a job in both takes runner time twice. " +
			"With the suggested block, a branch without a merge request gets no pipeline; to keep one there, " +
			"exclude branch pipelines instead with a rule `if: $CI_COMMIT_BRANCH && $CI_OPEN_MERGE_REQUESTS` " +
			"and `when: never`. " +
			"Adding workflow: rules: removes GitLab's default only: [branches, tags], " +
			"so jobs without rules or only will also run in merge request pipelines. " +
			"This finding does not apply when the project setting \"Skip branch pipelines for merge requests\" is on, " +
			"which pipewise cannot see: pass --skip-branch-pipelines-for-mrs true to say so.",
		Suggestion: fix,
	}}
}
