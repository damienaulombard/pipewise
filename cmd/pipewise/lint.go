package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	lib "github.com/damienaulombard/pipewise"
	"github.com/damienaulombard/pipewise/internal/eval"
	"github.com/damienaulombard/pipewise/internal/fix"
	"github.com/damienaulombard/pipewise/internal/report"
	"github.com/damienaulombard/pipewise/internal/rules"
)

// failOnLevels ranks the severities --fail-on takes: a finding fails the
// command when its rank is at least the threshold's.
var failOnLevels = map[string]int{
	"info":    0,
	"warning": 1,
	"error":   2,
}

var settingValues = map[string]eval.Truth{
	"true":    eval.True,
	"false":   eval.False,
	"unknown": eval.Unknown,
}

// librarySettings and libraryPlatforms give the options of the public
// package for the checked flags.
var (
	librarySettings = map[eval.Truth]lib.Setting{
		eval.True:    lib.SettingTrue,
		eval.False:   lib.SettingFalse,
		eval.Unknown: lib.SettingUnknown,
	}
	libraryPlatforms = map[string]lib.Platform{
		platformGitLab: lib.PlatformGitLab,
		platformGitHub: lib.PlatformGitHubActions,
	}
)

type lintOptions struct {
	format        string
	failOn        string
	defaultBranch string
	skipBranch    string
	platform      string
	fix           bool
	fixExpireIn   string
	mergedResults string
	protected     string
}

func newLintCmd() *cobra.Command {
	var o lintOptions
	cmd := &cobra.Command{
		Use:   "lint <file|->",
		Short: "Analyse a GitLab CI configuration or a GitHub Actions workflow",
		Long: "Analyse a GitLab CI configuration or a GitHub Actions workflow and report jobs that run\n" +
			"more often than they need to.\n" +
			"Pass - to read the configuration from standard input.\n" +
			"In a GitHub Actions workflow, only redundant-job applies: the other rules give GitLab advice.\n" +
			"A job of a local reusable workflow is named after the job calling it, as in build/compile,\n" +
			"and reported at its line in that workflow.\n\n" +
			"With --fix, the report is replaced by a unified diff of the file that fixes the findings of\n" +
			"missing-interruptible and artifacts-no-expiry; the file itself is not modified:\n" +
			"  pipewise lint --fix .gitlab-ci.yml | git apply\n" +
			"It fixes redundant-job too, by keeping the job on one event, only when\n" +
			"--merged-results-pipelines and --protected-default-branch are both true.\n" +
			"A finding the diff cannot fix safely is named on standard error, with the reason.\n\n" +
			"Exit codes: 0 when no finding reaches --fail-on, 1 when one does, 2 on a usage or read error.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return lint(cmd, args[0], o)
		},
	}
	f := cmd.Flags()
	f.StringVar(&o.format, "format", "text", "output format: text or json")
	f.StringVar(&o.failOn, "fail-on", "error",
		"lowest severity that makes the command fail: error, warning, info or none")
	f.StringVar(&o.defaultBranch, "default-branch", "main", "the project's default branch")
	f.StringVar(&o.skipBranch, "skip-branch-pipelines-for-mrs", "unknown",
		"the project setting of that name: true, false or unknown")
	f.StringVar(&o.platform, "platform", "auto", platformUsage)
	f.BoolVar(&o.fix, "fix", false,
		"print a unified diff that fixes missing-interruptible, artifacts-no-expiry and, when both settings below are true, redundant-job, instead of the report")
	f.StringVar(&o.fixExpireIn, "fix-expire-in", fix.DefaultExpireIn,
		"the expire_in --fix adds to artifacts")
	f.StringVar(&o.mergedResults, "merged-results-pipelines", "unknown",
		"with --fix, whether the project runs merged results pipelines: true, false or unknown")
	f.StringVar(&o.protected, "protected-default-branch", "unknown",
		"with --fix, whether the default branch refuses direct pushes (merge only): true, false or unknown")
	return cmd
}

func lint(cmd *cobra.Command, path string, o lintOptions) error {
	render, ok := map[string]func(io.Writer, lib.Report) error{
		"text": report.Text,
		"json": report.JSON,
	}[o.format]
	if !ok {
		return fmt.Errorf("--format must be text or json, not %q", o.format)
	}
	threshold, ok := failOnLevels[o.failOn]
	if !ok && o.failOn != "none" {
		return fmt.Errorf("--fail-on must be error, warning, info or none, not %q", o.failOn)
	}
	opts, err := projectOptions(o.defaultBranch, o.skipBranch)
	if err != nil {
		return err
	}
	platform, err := detectPlatform(o.platform, path)
	if err != nil {
		return err
	}
	fixOpts, err := checkFixOptions(cmd, path, platform, o)
	if err != nil {
		return err
	}

	data, name, err := readConfig(cmd.InOrStdin(), path)
	if err != nil {
		return err
	}
	// The report and the exit code come from the public package, so that
	// the CLI and the library cannot drift apart. With --fix, the diff comes
	// from a second analysis by rules.Analyze: fix.Fix needs the internal
	// outcome.
	rep, err := lib.Analyze(data, lib.Options{
		File:                      name,
		Platform:                  libraryPlatforms[platform],
		DefaultBranch:             opts.DefaultBranch,
		SkipBranchPipelinesForMRs: librarySettings[opts.SkipBranchPipelinesForMRs],
		ReadFile:                  workflowReader(path),
	})
	if err != nil {
		return err
	}
	if o.fix {
		// --fix applies to GitLab CI configurations only.
		if err := writeFix(cmd, path, data, rules.Analyze(data, opts), fixOpts); err != nil {
			return err
		}
	} else if err := render(cmd.OutOrStdout(), rep); err != nil {
		return fmt.Errorf("write the report: %w", err)
	}

	if o.failOn == "none" {
		return nil
	}
	n := 0
	for _, finding := range rep.Findings {
		if failOnLevels[string(finding.Severity)] >= threshold {
			n++
		}
	}
	if n > 0 {
		return &findingsError{count: n}
	}
	return nil
}

// fixOnly are the flags that only apply with --fix.
var fixOnly = []string{"fix-expire-in", "merged-results-pipelines", "protected-default-branch"}

// checkFixOptions checks --fix and the flags that tune it.
func checkFixOptions(cmd *cobra.Command, path, platform string, o lintOptions) (fix.Options, error) {
	if !o.fix {
		for _, name := range fixOnly {
			if cmd.Flags().Changed(name) {
				return fix.Options{}, fmt.Errorf("--%s only applies with --fix", name)
			}
		}
		return fix.Options{}, nil
	}
	switch {
	case path == "-":
		return fix.Options{}, fmt.Errorf("--fix needs a file: the diff names the file it applies to")
	case platform == platformGitHub:
		return fix.Options{}, fmt.Errorf("--fix applies to GitLab CI configurations only")
	case strings.TrimSpace(o.fixExpireIn) == "":
		return fix.Options{}, fmt.Errorf("--fix-expire-in cannot be empty")
	case strings.ContainsAny(o.fixExpireIn, "\r\n"):
		return fix.Options{}, fmt.Errorf("--fix-expire-in must be on one line")
	}
	merged, ok := settingValues[o.mergedResults]
	if !ok {
		return fix.Options{}, fmt.Errorf("--merged-results-pipelines must be true, false or unknown, not %q", o.mergedResults)
	}
	protected, ok := settingValues[o.protected]
	if !ok {
		return fix.Options{}, fmt.Errorf("--protected-default-branch must be true, false or unknown, not %q", o.protected)
	}
	return fix.Options{ExpireIn: o.fixExpireIn, MergedResultsPipelines: merged, ProtectedDefaultBranch: protected}, nil
}

// writeFix prints the diff that fixes what it can of outcome, and names on
// standard error the findings it leaves.
func writeFix(cmd *cobra.Command, path string, data []byte, outcome *rules.Outcome, opts fix.Options) error {
	res := fix.Fix(filepath.ToSlash(filepath.Clean(path)), data, outcome, opts)
	for _, s := range res.Skipped {
		where := "default:"
		if s.Job != "" {
			where = fmt.Sprintf("job %q", s.Job)
		}
		// Like the report, a message stderr cannot take has nowhere else to go.
		_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "pipewise: --fix skipped %s on %s (line %d): %s\n",
			s.Rule, where, s.Line, s.Reason)
	}
	if _, err := io.WriteString(cmd.OutOrStdout(), res.Diff); err != nil {
		return fmt.Errorf("write the diff: %w", err)
	}
	return nil
}

// projectOptions checks the flags that describe the project around the
// configuration.
func projectOptions(defaultBranch, skipBranch string) (eval.Options, error) {
	skip, ok := settingValues[skipBranch]
	if !ok {
		return eval.Options{}, fmt.Errorf("--skip-branch-pipelines-for-mrs must be true, false or unknown, not %q", skipBranch)
	}
	if defaultBranch == "" {
		return eval.Options{}, fmt.Errorf("--default-branch cannot be empty")
	}
	return eval.Options{DefaultBranch: defaultBranch, SkipBranchPipelinesForMRs: skip}, nil
}

// readConfig reads path, or standard input for "-". It returns the name to
// show in the report.
func readConfig(stdin io.Reader, path string) ([]byte, string, error) {
	if path == "-" {
		data, err := io.ReadAll(stdin)
		if err != nil {
			return nil, "", fmt.Errorf("read standard input: %w", err)
		}
		return data, "<stdin>", nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, "", err
	}
	return data, path, nil
}
