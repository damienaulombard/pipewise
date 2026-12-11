// Command external is a program outside the pipewise module: it imports the
// public package as any other Go program would, and prints the report of a
// file as `pipewise lint --format json` does.
//
// Usage: external [-skip-branch-pipelines-for-mrs=true|false] <file> <name> [<repository root>]
//
// <name> is the name reported, also used to tell GitLab CI from GitHub
// Actions; the local reusable workflows are read from <repository root>.
// Without the flag, the project setting is unknown.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"os"

	"github.com/damienaulombard/pipewise"
)

func main() {
	skip := flag.String("skip-branch-pipelines-for-mrs", "unknown", "the project setting: true, false or unknown")
	flag.Parse()
	settings := map[string]pipewise.Setting{
		"true":    pipewise.SettingTrue,
		"false":   pipewise.SettingFalse,
		"unknown": pipewise.SettingUnknown,
	}
	setting, ok := settings[*skip]
	if flag.NArg() < 2 || !ok {
		fmt.Fprintln(os.Stderr, "usage: external [-skip-branch-pipelines-for-mrs=true|false] <file> <name> [<repository root>]")
		os.Exit(2)
	}
	src, err := os.ReadFile(flag.Arg(0))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	opts := pipewise.Options{File: flag.Arg(1), SkipBranchPipelinesForMRs: setting}
	if flag.NArg() > 2 {
		repo := os.DirFS(flag.Arg(2))
		opts.ReadFile = func(name string) ([]byte, error) { return fs.ReadFile(repo, name) }
	}
	report, err := pipewise.Analyze(src, opts)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	if err := enc.Encode(report); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
}
