# pipewise

Find the GitLab CI jobs that run more often than they need to.

Teams often run the same build, lint and test jobs several times for the same
change: on the merge request, again when it lands on `main`, and again when it
is tagged. pipewise reads the pipeline configuration, works out which jobs run
on each of those events, and tells you which ones are redundant and how to fix
them.

```
.gitlab-ci.yml:8: error redundant-job
  Job "lint" runs on 2 events: on the default branch and on the tag.
  why: With merged results pipelines and no direct pushes to the default branch,
       the merge request pipeline already tests the same content that lands on
       the default branch, as long as the default branch has not moved since. A
       tag put on the resulting commit only names it. Under these conditions,
       running the job again cannot find anything new; it only costs runner time
       and delays the release.
  fix:
    lint:
      rules:
        - if: $CI_COMMIT_BRANCH == $CI_DEFAULT_BRANCH
```

> Status: early development.

## Install

```sh
brew install studio-fita/tap/pipewise
```

On macOS and Linux, amd64 or arm64. Or with Go:

```sh
go install github.com/damienaulombard/pipewise/cmd/pipewise@latest
```

Or download an archive for Linux, macOS or Windows from the
[releases](https://github.com/damienaulombard/pipewise/releases), and check it
against `SHA256SUMS`.

## Use

```sh
pipewise lint .gitlab-ci.yml
pipewise lint --format json .gitlab-ci.yml
cat .gitlab-ci.yml | pipewise lint -
```

pipewise analyses the configuration as written. If it uses `include:`, analyse
the merged configuration instead, which `pipewise fetch` downloads from GitLab
with every include expanded:

```sh
pipewise fetch --project group/app | pipewise lint -
pipewise fetch --project group/app --ref v1.2.0 -o merged.yml
```

`fetch` reads the token from `GITLAB_TOKEN` and the instance from `GITLAB_URL`
(default `https://gitlab.com`, or your self-managed instance). Public projects
need no token. A private project needs a token with the `read_api` scope;
without one, GitLab answers 404, as if the project did not exist.

| Flag | Default | Meaning |
| --- | --- | --- |
| `--format` | `text` | `text`, or `json` for tools |
| `--fail-on` | `error` | lowest severity that makes the command fail: `error`, `warning`, `info` or `none` |
| `--default-branch` | `main` | the project's default branch |
| `--skip-branch-pipelines-for-mrs` | `unknown` | the GitLab project setting of that name: `true`, `false` or `unknown` |
| `--platform` | `auto` | `gitlab`, `github`, or `auto`: a file under `.github/workflows/` is a GitHub Actions workflow, anything else (standard input included) GitLab CI |
| `--fix` | off | print a unified diff that fixes `missing-interruptible`, `artifacts-no-expiry` and, under the two flags below, `redundant-job`, instead of the report |
| `--fix-expire-in` | `1 week` | the `expire_in` that `--fix` adds to artifacts |
| `--merged-results-pipelines` | `unknown` | with `--fix`: whether the project runs merged results pipelines, `true`, `false` or `unknown` |
| `--protected-default-branch` | `unknown` | with `--fix`: whether the default branch refuses direct pushes (merge only), `true`, `false` or `unknown` |

Exit codes: `0` when no finding reaches `--fail-on`, `1` when one does, `2` on
a usage or read error.

`--fix` writes the fixes as a diff of the file, and never modifies the file
itself:

```sh
pipewise lint --fix .gitlab-ci.yml | git apply
```

The fixes of two rules cannot change what a pipeline does: `--fix` adds
`interruptible: true` to each job reported by `missing-interruptible`, and
`expire_in` under the `artifacts:` reported by `artifacts-no-expiry`: the
job's own, or the one it inherits through `extends` or an anchor, where it is
written. Every other line is kept as written, comments included. A finding it
cannot fix without rewriting a line or changing what other jobs share (a key
from a `<<:` merge key, a parent from an `include:`, a `{...}` mapping) is named
on standard error with the reason.

It fixes `redundant-job` too, and that fix changes when a job runs: the job
keeps the first event it runs on, with the `rules:` the finding suggests. Its
own `rules:` is replaced, its `only:` and `except:` are removed, and a job
without them (a `rules:` from `extends` included) gets its own `rules:` as
its first key. Dropping the other runs is only safe when the merge request
pipeline tests the same content that lands on the default branch, as long as
the default branch has not moved since, so this fix is written only when you
state both project settings:

```sh
pipewise lint --fix --merged-results-pipelines true --protected-default-branch true .gitlab-ci.yml
```

Otherwise each `redundant-job` finding is named on standard error, with the
setting that is missing and where to turn it on in GitLab. `lint` stays
offline and does not read these settings; `pipewise fetch` does: after the
merged configuration, it prints both flags on standard error, read from the
same project with the same token:

```text
lint --fix flags: --merged-results-pipelines=true --protected-default-branch=false
```

`--merged-results-pipelines` is the project's *Enable merged results
pipelines* setting; `--protected-default-branch` is `true` only when the
default branch is protected with *Allowed to push and merge* set to *No one*,
and `false` when it is not protected or someone may push to it. A setting
GitLab does not tell (a token without access, an error, a missing field) is
`unknown`, and the line ends with `(unknown: set it by hand, see lint --help)`.
Reading them never changes what `fetch` writes or its exit code.

A job whose `only:` or `except:` comes from `extends`, whose `rules:` holds
an anchor other jobs may use or a rule that sets more than `if:` (`variables:`, `when:`, ...),
that another job of the file lists in its `needs:` or `dependencies:` (for
`rules:needs` and `!reference`, see [What it reports](#what-it-reports)), or
that another job inherits (through `extends:`, a `<<:` merge or an alias of
the job's anchor, or a `!reference` to the job or to its `rules:`, `only:`
or `except:`), is left as it is, with the reason. In a file with
`include:`, every `redundant-job` finding is left as it is: a job of an
included file may inherit or need it; run `--fix` on the merged
configuration that `pipewise fetch` prints instead. The new `rules:` keeps
only that one event: the job no longer runs in other pipelines its old `rules:` allowed, such as
scheduled or API pipelines; review the diff before applying it.

The exit code is the one `lint` gives without `--fix`. `--fix` needs a file,
not standard input: the diff names the file it applies to.

GitHub Actions workflows are analysed too:
`pipewise lint .github/workflows/ci.yml` reads the workflow and the reusable workflows of the
same repository it calls. The merge request is a `pull_request` targeting the
default branch, the default branch and the tag are a `push`. Each job's verdict
combines the workflow's `on:` (event, branch and tag filters; `paths:` and
activity `types:` make it "maybe"), the job's `if:` and its `needs:`: a job whose
needed job is skipped is skipped, unless its `if:` calls `always()` (then the
`if:` decides) or `failure()`/`cancelled()` (then it is "maybe"). A job of a
local reusable workflow takes the `on:` of the caller, and the `if:` and
`needs:` of the job calling it; it is named after that job, as in
`build/compile`, and reported at its own line, in its own file: findings and
jobs in a called workflow carry a `file` in the JSON report. Only
`redundant-job` runs on GitHub Actions jobs, with a fix written as an `if:`;
the other rules give GitLab advice. The jobs of a reusable workflow pipewise
did not read (another repository's, or an unknown repository's) get no
verdict. A workflow called from several jobs is evaluated once per calling job,
and calls nest up to ten levels: pipewise evaluates at most 256 jobs per
analysed workflow, its own and those of the workflows it calls. A call that
would go past that limit is not expanded: it is reported as
`unresolved-workflow`, with the number of jobs it would add, and its jobs get
no verdict.

To see why a job runs, or does not, on each event, ask for it by name:

```sh
pipewise explain test                  # reads .gitlab-ci.yml
pipewise explain --format json test merged.yml
```

```
Job "test" (.gitlab-ci.yml:9)

merge request    runs     rule 1 (.gitlab-ci.yml:13) matched: if:
                          $CI_PIPELINE_SOURCE == "merge_request_event"
default branch   maybe    rule 2 (.gitlab-ci.yml:14) may match: if:
                          $CI_COMMIT_BRANCH == $CI_DEFAULT_BRANCH, changes
                          (depends on changed files)
tag              skipped  rule 3 (.gitlab-ci.yml:16) matched: if:
                          $CI_COMMIT_TAG, when: never
```

`explain` takes the same `--format`, `--default-branch` and
`--skip-branch-pipelines-for-mrs` flags as `lint`, and exits with `2` when the
job does not exist. For a GitHub Actions job, `decided_by` in the JSON holds
the `trigger` of `on:` (`event`, `line`, `filter`, `pattern`), the `if` of the
job and of the jobs calling it (`job`, `line`, `expr`, `result`), the `needs`
(`job`, `verdict`), `certain` and `unknowns`; `file` and `line` are where the
job is written, and `trigger` and each `if` entry carry a `file` of their own
when they are written in another file (the caller's, for a job of a reusable
workflow).

## What it reports

| Rule | Severity | When |
| --- | --- | --- |
| `redundant-job` | error | a job surely runs on two or more of merge request, default branch and tag; the only rule that runs on GitHub Actions jobs (pull request, push to the default branch, tag) |
| `no-rules` | warning | a job has no `rules`, `only` or `except`, so GitLab's defaults decide where it runs |
| `missing-interruptible` | info | a job runs on merge requests without setting `interruptible` |
| `floating-image` | warning | an image uses `latest` or no tag |
| | info | an image is pinned by tag but not by digest |
| `artifacts-no-expiry` | info | `artifacts:` without `expire_in` |
| `no-cache` | info | a job installs dependencies (npm, pnpm, yarn, pip, composer, go, bundler, maven, gradle) without a `cache:` |
| `e2e-everywhere` | warning | an end-to-end job (name or stage containing `e2e`, `end-to-end`, `acceptance`, `cypress`, `playwright` or `selenium`) surely runs on two or more events |
| `version-baked-at-build` | warning | a build job (`docker build`, `buildx`, kaniko, buildah, podman, or stage `build`) reads `CI_COMMIT_TAG`, directly or through `variables:` |
| `stages-without-needs` | info | in a pipeline with two stages or more (not counting `.pre` and `.post`), jobs after the first stage declare no `needs:`; reported once, listing them |
| `duplicate-pipeline` | warning | jobs surely run in both the branch pipeline and the merge request pipeline of one push to a branch with an open merge request; reported once, listing them |

Problems reading the configuration are findings too: `parse-error` (error),
`unresolved-include` and `unresolved-reference` (warning) for GitLab CI;
`parse-error` (an invalid `if:` included) and `unresolved-workflow` (warning,
a reusable workflow of another repository, which pipewise never fetches, one
it could not read, or a call past the limit of 256 jobs evaluated) for GitHub
Actions.

Rule ids are stable: they are part of pipewise's interface, like the JSON
report (see [JSON output](#json-output)).

pipewise only reports what it can prove from the configuration, with one
exception: `duplicate-pipeline` also reports when
`--skip-branch-pipelines-for-mrs` is `unknown`, the default, since pipewise
does not read that project setting. When the setting is on, GitLab creates no
branch pipeline for an open merge request and the rule does not apply: pass
`--skip-branch-pipelines-for-mrs true`. What depends on things it cannot see
(changed files, project variables, the name of a tag or of a branch other than
the default one) is "maybe", and never counts towards `redundant-job`,
`e2e-everywhere` or `duplicate-pipeline`.

`redundant-job`, `e2e-everywhere` and `no-rules` print no fix when it would
break another job. Their fix keeps the job on one event: if another job needs
it on an event the fix drops, GitLab refuses to create that pipeline. The
finding is still reported, with an explanation naming the jobs to change
first. A job needs another one when it lists it in `needs:`, in the `needs:` of
one of its rules (`rules:needs`, whichever rule matches) or in `dependencies:`.
A `needs:` entry with `optional: true` does not count: GitLab then creates the
pipeline without the job, so the fix is printed.

`--fix` is stricter: it skips a `redundant-job` finding as soon as another job
lists the reported one directly in `needs:` or `dependencies:`, on any event
and even as optional. When the job is named only in a `rules:needs`, or in a
list stored under another key that `needs:` or `dependencies:` takes with
`!reference`, `--fix` skips it for this reason only if `lint` prints no fix.

## JSON output

`lint --format json` and `explain --format json` are meant for tools. Their
shape is published as JSON Schemas (draft 2020-12) in the repository:
[`schema/lint.json`](schema/lint.json) and
[`schema/explain.json`](schema/explain.json), with a description of each
field. Both reports start with the same two fields:

- `"schema": 1`, the version of the shape;
- `"platform"`, what the file was read as: `"gitlab"` or `"github-actions"`.
  In `explain`, it says which shape `decided_by` has: the GitLab `rules:`
  entry, `only:`/`except:` or default that decided, or the GitHub Actions
  `trigger`, `if` and `needs`.

Two conventions hold everywhere:

- `"line": 0` means there is no line to point to: a finding about a file that
  cannot be read at all, or a clause that is not written in the file (GitLab's
  default, no rule matched, an event missing from `on:`).
- A string with no value is `""`, not omitted (`"suggestion": ""` when there
  is no fix, `"from": ""`, `"filter": ""`, `"pattern": ""`), and a list with no
  item is `[]`. Only `job` and `file` are omitted when they do not apply: a
  finding not about one job, and a finding, job, trigger or `if` entry written
  in the analysed file.

**Compatibility:** the JSON shape (`schema` 1) and the rule ids change only
with a major version of pipewise, and `schema` changes with the shape. The
one exception: a minor version can add a rule, and so add its id to the
`rule` enum of `schema/lint.json`; it never renames or removes one. A tool
that validates the report strictly against an older schema must take the
schema of the newer version, or accept rule ids it does not know. Nothing
else in the shape or the ids changes without a major version.

## Go package

The analysis is also a Go package, `github.com/damienaulombard/pipewise`, for
programs that would otherwise run `pipewise lint --format json` and read its
output:

```go
report, err := pipewise.Analyze(src, pipewise.Options{File: ".gitlab-ci.yml"})
if err != nil {
	return err // invalid options only
}
for _, f := range report.Findings {
	fmt.Printf("%s:%d: %s %s\n", report.File, f.Line, f.Severity, f.Rule)
}
```

Its whole API:

- `Analyze(src []byte, opts Options) (Report, error)` analyses a GitLab CI
  configuration or a GitHub Actions workflow, as `pipewise lint` does. The
  error is only for invalid options; a configuration pipewise cannot read is
  reported as findings, as on the command line.
- `Options`: `File`, the name reported, which also tells GitLab CI from GitHub
  Actions as `--platform auto` does; `Platform` (`PlatformAuto`, the default,
  `PlatformGitLab` or `PlatformGitHubActions`); `DefaultBranch` (`main` when
  empty); `SkipBranchPipelinesForMRs` (`SettingUnknown`, the default,
  `SettingTrue` or `SettingFalse`); and `ReadFile`, which reads the local
  reusable workflows a GitHub Actions workflow calls (when nil, they are
  reported as `unresolved-workflow`). The name `ReadFile` gets comes from the
  `uses:` of the analysed file, so it is untrusted: it is always a valid
  `io/fs` path relative to the repository root (slash-separated, no `..`, no
  backslash or drive letter; any other `uses:` is reported as
  `unresolved-workflow` without calling `ReadFile`), and `ReadFile` should
  still confine its reads to the repository, with an `os.Root` or an `fs.FS`
  such as `os.DirFS`.
- `Report`, with `Finding`, `Job`, `Verdicts` and `Summary`: field for field
  the report of `lint --format json`, with the same JSON names. Encoded with a
  `json.Encoder` with `SetIndent("", "  ")` and `SetEscapeHTML(false)`, it is
  byte for byte what the CLI prints, and it validates against
  `schema/lint.json`.
- `Severity` (`SeverityError`, `SeverityWarning`, `SeverityInfo`), `Verdict`
  (`VerdictRuns`, `VerdictSkipped`, `VerdictManual`, `VerdictMaybe`),
  `Platform` and `Setting`: their values are those of the JSON report.

The parser, the evaluator, the rules, `--fix` and the GitLab client stay
internal. The package follows the compatibility of the JSON report: its
exported identifiers change only with a major version of pipewise. The
documentation and examples are on
[pkg.go.dev](https://pkg.go.dev/github.com/damienaulombard/pipewise).

## Why these rules

CI observability tools measure durations, trends and flaky tests. None of them
reads the configuration to see that a job runs three times for one change, and
proposes the fix. The rules follow from a few principles:

- **One stage validates.** With merged results pipelines and no direct pushes
  to the default branch, the merge request pipeline tests the same content
  that lands on the default branch, as long as the default branch has not
  moved since. Testing it again there, or on a tag put on the resulting
  commit, cannot reveal anything new.
- **A tag is a name, not new code.** The tag pipeline publishes and deploys;
  it does not validate again.
- **Build once, deploy many.** Building more than once is a known delivery
  anti-pattern. Rebuilding on the tag is acceptable only when the build is
  strictly reproducible (lockfiles, base images pinned by digest) and followed
  by a smoke test.
- **A smoke test checks the packaging, not the logic:** start the published
  image, check its health and version, send a request or two.
- **Each pipeline has one role:** the merge request validates, the default
  branch publishes (or does nothing), the tag names and deploys.

Further reading: GitLab's
[pipeline efficiency](https://docs.gitlab.com/ci/pipelines/pipeline_efficiency/)
guide, [Continuous Delivery](https://continuousdelivery.com) (Humble and
Farley), the anti-patterns of the AWS Well-Architected DevOps Guidance,
*Software Engineering at Google* (chapter 23), and the DORA reports on lead
time for changes.

## Roadmap

No dates: each step ships when it is ready. The issues of each step are on the
[milestones page](https://github.com/damienaulombard/pipewise/milestones).

- **v1.0 — GitHub Actions**: the same analysis for GitHub Actions workflows.

Ideas and use cases are welcome in the
[issues](https://github.com/damienaulombard/pipewise/issues).

## Develop

Requires Go 1.26+ and [golangci-lint](https://golangci-lint.run) v2. The first
`make check` downloads the mutation testing tool and the newer Go it needs.

To propose a change, start with [CONTRIBUTING.md](CONTRIBUTING.md). How the
code is organised and the conventions to follow are in [AGENTS.md](AGENTS.md).

```sh
make build   # bin/pipewise
make test
make lint
make check   # tidy check, lint, tests, 100 % coverage of the packages in COVER_PKGS and mutation testing, as the CI runs them
```

The maintainer uses AI agents for triage and routine maintenance; issues,
pull requests and comments they write end with a "Generated by Claude Code"
line.

## License

[Apache License 2.0](LICENSE)
