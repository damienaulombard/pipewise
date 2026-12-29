// Package pipewise analyses a GitLab CI configuration or a GitHub Actions
// workflow and reports the jobs that run more often than they need to, as
// `pipewise lint` does.
//
// [Analyze] is the whole API: it takes the file and [Options], and returns
// the [Report] that `pipewise lint --format json` prints. Encoded with
// encoding/json, a Report is that output: the same fields, the same names,
// the same values, described by schema/lint.json in the repository; byte for
// byte once HTML escaping is off, as the Report documentation shows. Like
// the JSON report and the rule ids, the exported identifiers of this
// package change only with a major version of pipewise.
//
// The parser, the evaluator and the rules stay internal: the package gives
// their result, not their model.
package pipewise

import (
	"fmt"

	"github.com/damienaulombard/pipewise/internal/actions"
	"github.com/damienaulombard/pipewise/internal/eval"
	"github.com/damienaulombard/pipewise/internal/rules"
)

// schemaVersion is the version of the shape of a Report, as in its Schema
// field: the one of every JSON report of pipewise.
const schemaVersion = rules.ReportSchema

// Platform is what a file is read as.
type Platform string

// Platforms. PlatformAuto, the zero value, is only an option: a Report
// always names the platform the file was read as.
const (
	// PlatformAuto reads a file directly in a .github/workflows directory
	// as a GitHub Actions workflow, and anything else as a GitLab CI
	// configuration, as `pipewise lint --platform auto` does.
	PlatformAuto Platform = ""
	// PlatformGitLab reads the file as a GitLab CI configuration.
	PlatformGitLab Platform = "gitlab"
	// PlatformGitHubActions reads the file as a GitHub Actions workflow.
	PlatformGitHubActions Platform = "github-actions"
)

// Setting is the value of a project setting, which is not in the analysed
// file. Its zero value, SettingUnknown, is the safe one when the project
// has not been asked: what depends on it is "maybe".
type Setting int

// Setting values.
const (
	// SettingUnknown means the project has not been asked: the verdicts
	// that depend on the setting are "maybe".
	SettingUnknown Setting = iota
	// SettingTrue means the setting is on.
	SettingTrue
	// SettingFalse means the setting is off.
	SettingFalse
)

// Options describe the file and the project around it. The zero value
// analyses a GitLab CI configuration whose default branch is main.
type Options struct {
	// File is the name of the analysed file, reported as the File of the
	// Report. With PlatformAuto it also decides the platform: a file
	// directly in a .github/workflows directory is a GitHub Actions
	// workflow.
	File string
	// Platform is what the file is read as; PlatformAuto when empty.
	Platform Platform
	// DefaultBranch is the project's default branch; "main" when empty.
	DefaultBranch string
	// SkipBranchPipelinesForMRs is the GitLab project setting "skip branch
	// pipelines for merge requests" (--skip-branch-pipelines-for-mrs).
	// duplicate-pipeline reports unless it is SettingTrue.
	SkipBranchPipelinesForMRs Setting
	// ReadFile reads a file of the repository by its slash-separated path
	// from the repository root, as in ".github/workflows/build.yml": the
	// local reusable workflows a GitHub Actions workflow calls. When nil,
	// they are not read and are reported as unresolved-workflow. It is not
	// used for a GitLab CI configuration.
	//
	// The name comes from the uses: of the analysed file, so it is as
	// untrusted as that file. Analyze only passes a valid io/fs path
	// (fs.ValidPath): slash-separated, relative, no "..", and with no
	// backslash nor colon, so no drive letter. Any other uses: is reported
	// as unresolved-workflow, pointing outside the repository, without
	// calling ReadFile. ReadFile should still
	// confine its reads to the repository, with an os.Root or an fs.FS such
	// as os.DirFS, rather than open the name as given; an error wrapping
	// fs.ErrNotExist is reported as a missing file.
	ReadFile func(name string) ([]byte, error)
}

// Severity of a finding.
type Severity string

// Severities, from the most severe.
const (
	// SeverityError is the most severe level, such as a redundant job or a
	// file the CI platform would reject: fix it first.
	SeverityError Severity = "error"
	// SeverityWarning is a finding to fix, such as a job left to GitLab's
	// defaults or a part of the file pipewise could not read.
	SeverityWarning Severity = "warning"
	// SeverityInfo is an improvement worth considering.
	SeverityInfo Severity = "info"
)

// Verdict says whether a job runs on an event.
type Verdict string

// Verdicts.
const (
	// VerdictRuns means the job is added to the pipeline and runs on its
	// own.
	VerdictRuns Verdict = "runs"
	// VerdictSkipped means the job is not added to the pipeline.
	VerdictSkipped Verdict = "skipped"
	// VerdictManual means the job is added and waits for someone to start
	// it.
	VerdictManual Verdict = "manual"
	// VerdictMaybe means the configuration alone cannot decide (changed
	// files, files in the repository, a variable pipewise cannot know). It
	// never counts towards redundant-job or duplicate-pipeline.
	VerdictMaybe Verdict = "maybe"
)

// Report is the result of an analysis, field for field the JSON report of
// `pipewise lint --format json` (schema 1, schema/lint.json).
//
// Encoded with a json.Encoder with SetIndent("", "  ") and
// SetEscapeHTML(false), it is byte for byte what the CLI prints. json.Marshal
// gives the same document, except that it writes the characters <, > and &
// of strings as the escapes `\u003c`, `\u003e` and `\u0026`.
type Report struct {
	// Schema is the version of the shape of the report: 1.
	Schema int `json:"schema"`
	// Platform is what the file was read as: PlatformGitLab or
	// PlatformGitHubActions.
	Platform Platform `json:"platform"`
	// File is Options.File.
	File string `json:"file"`
	// Findings are sorted by file (the analysed file first), then line,
	// rule id and job. Never nil.
	Findings []Finding `json:"findings"`
	// Jobs are the jobs that got verdicts, in the order of the file. Never
	// nil.
	Jobs []Job `json:"jobs"`
	// Summary counts the findings by severity.
	Summary Summary `json:"summary"`
}

// Finding is one thing to fix.
type Finding struct {
	// Rule is the id of the rule, or of the problem met while reading the
	// file (parse-error, unresolved-include, unresolved-reference,
	// unresolved-workflow). Rule ids are stable.
	Rule string `json:"rule"`
	// Severity is how much the finding matters.
	Severity Severity `json:"severity"`
	// Job is the job the finding is about; empty when it is not about one
	// job.
	Job string `json:"job,omitempty"`
	// File is the workflow the finding is in, from the repository root,
	// when it is not the analysed file: a reusable workflow it calls.
	// Empty otherwise, and always for GitLab CI.
	File string `json:"file,omitempty"`
	// Line is the 1-based line of the finding in File, or in the analysed
	// file when File is empty; 0 when there is no line to point to.
	Line int `json:"line"`
	// Message says what was found, in one sentence.
	Message string `json:"message"`
	// Explanation says why it matters.
	Explanation string `json:"explanation"`
	// Suggestion is a YAML snippet that fixes the finding; empty when there
	// is none.
	Suggestion string `json:"suggestion"`
}

// Job is a job and its verdict on each simulated event.
type Job struct {
	// Name is the job name. A job of a GitHub Actions reusable workflow is
	// named after the job calling it, as in build/compile.
	Name string `json:"name"`
	// File is the workflow the job is written in, when it is not the
	// analysed file. Empty otherwise, and always for GitLab CI.
	File string `json:"file,omitempty"`
	// Line is the 1-based line of the job, 0 when it is not known.
	Line int `json:"line"`
	// Verdicts are the job's verdicts on the three simulated events.
	Verdicts Verdicts `json:"verdicts"`
}

// Verdicts are the verdicts of a job on the three simulated events.
type Verdicts struct {
	// MergeRequest: a merge request (pull request) targeting the default
	// branch.
	MergeRequest Verdict `json:"merge_request"`
	// DefaultBranch: a push to the default branch.
	DefaultBranch Verdict `json:"default_branch"`
	// Tag: a tag pushed.
	Tag Verdict `json:"tag"`
}

// Summary is the number of findings of each severity.
type Summary struct {
	// Error is the number of findings of SeverityError.
	Error int `json:"error"`
	// Warning is the number of findings of SeverityWarning.
	Warning int `json:"warning"`
	// Info is the number of findings of SeverityInfo.
	Info int `json:"info"`
}

// settings maps a Setting to the truth value of the evaluator.
var settings = map[Setting]eval.Truth{
	SettingUnknown: eval.Unknown,
	SettingTrue:    eval.True,
	SettingFalse:   eval.False,
}

// Analyze analyses src, a GitLab CI configuration or a GitHub Actions
// workflow, as `pipewise lint` does.
//
// The error is only for options Analyze cannot honour, such as an unknown
// platform; the Report is then empty. A file that cannot be read as a
// configuration is not an error: what pipewise could not read is reported
// as findings (parse-error, unresolved-include…), and the analysis goes on
// with the rest.
func Analyze(src []byte, opts Options) (Report, error) {
	platform, err := resolvePlatform(opts)
	if err != nil {
		return Report{}, err
	}
	skip, ok := settings[opts.SkipBranchPipelinesForMRs]
	if !ok {
		return Report{}, fmt.Errorf("pipewise: unknown SkipBranchPipelinesForMRs setting %d", opts.SkipBranchPipelinesForMRs)
	}
	evalOpts := eval.Options{DefaultBranch: opts.DefaultBranch, SkipBranchPipelinesForMRs: skip}
	if evalOpts.DefaultBranch == "" {
		evalOpts.DefaultBranch = "main"
	}
	var o *rules.Outcome
	if platform == PlatformGitHubActions {
		o = rules.AnalyzeWorkflow(src, opts.ReadFile, evalOpts)
	} else {
		o = rules.Analyze(src, evalOpts)
	}
	return newReport(opts.File, o), nil
}

// resolvePlatform returns what the file of opts is read as.
func resolvePlatform(opts Options) (Platform, error) {
	switch opts.Platform {
	case PlatformGitLab, PlatformGitHubActions:
		return opts.Platform, nil
	case PlatformAuto:
		if _, ok := actions.RepositoryRoot(opts.File); ok {
			return PlatformGitHubActions, nil
		}
		return PlatformGitLab, nil
	default:
		return "", fmt.Errorf("pipewise: unknown platform %q: use PlatformAuto, PlatformGitLab or PlatformGitHubActions", opts.Platform)
	}
}

// newReport converts the outcome of the rules into a Report.
func newReport(file string, o *rules.Outcome) Report {
	r := Report{
		Schema:   schemaVersion,
		Platform: PlatformGitLab,
		File:     file,
		Findings: []Finding{},
		Jobs:     []Job{},
	}
	if o.Platform == rules.GitHubActions {
		r.Platform = PlatformGitHubActions
	}
	for _, f := range o.Findings {
		sev := Severity(f.Severity.String())
		switch sev {
		case SeverityError:
			r.Summary.Error++
		case SeverityWarning:
			r.Summary.Warning++
		default:
			r.Summary.Info++
		}
		r.Findings = append(r.Findings, Finding{
			Rule:        f.Rule,
			Severity:    sev,
			Job:         f.Job,
			File:        f.File,
			Line:        f.Line,
			Message:     f.Message,
			Explanation: f.Explanation,
			Suggestion:  f.Suggestion,
		})
	}
	for _, jr := range o.Jobs {
		r.Jobs = append(r.Jobs, Job{Name: jr.Job.Name, Line: jr.Job.Line, Verdicts: verdicts(jr.Verdicts)})
	}
	for _, jr := range o.ActionsJobs {
		r.Jobs = append(r.Jobs, Job{Name: jr.Name, File: jr.File, Line: jr.Job.Line, Verdicts: verdicts(jr.Verdicts)})
	}
	return r
}

// verdicts converts the verdicts of the evaluator, one per event.
func verdicts(v [3]eval.Verdict) Verdicts {
	return Verdicts{
		MergeRequest:  Verdict(v[eval.MergeRequest].String()),
		DefaultBranch: Verdict(v[eval.DefaultBranch].String()),
		Tag:           Verdict(v[eval.Tag].String()),
	}
}
