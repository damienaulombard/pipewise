# Contributing to pipewise

Notes for anyone changing the code, human or coding agent. What pipewise does
and why is in the [README](README.md); the planned work is on the
[milestones](https://github.com/damienaulombard/pipewise/milestones).

## Scope

pipewise reads a GitLab CI configuration, works out for each job whether it
runs on three events, and reports the jobs that run more often than they need
to. It is static analysis only: no service, no network access except
`pipewise fetch`.

GitHub Actions workflows (`internal/actions`) are parsed, with the reusable
workflows of the same repository they call, and evaluated on the same three
events (`internal/eval/actions_*.go`): the merge request is a `pull_request`
targeting the default branch, the default branch and the tag are a `push`.
A job's verdict combines `on:`, its `if:` and its `needs:`; a job of a local
reusable workflow is named `caller/called` and carries the file it is in.
Only `redundant-job` runs on them: the other rules give GitLab advice.

The three simulated events, with the predefined variables they set
(`internal/eval/context.go`):

| Event | Set | Undefined |
| --- | --- | --- |
| merge request | `CI_PIPELINE_SOURCE=merge_request_event`, `CI_MERGE_REQUEST_IID`, `CI_MERGE_REQUEST_TARGET_BRANCH_NAME` | `CI_COMMIT_BRANCH`, `CI_COMMIT_TAG` |
| push to the default branch | `CI_PIPELINE_SOURCE=push`, `CI_COMMIT_BRANCH=<default>` | `CI_COMMIT_TAG`, `CI_MERGE_REQUEST_*` |
| tag | `CI_PIPELINE_SOURCE=push`, `CI_COMMIT_TAG` | `CI_COMMIT_BRANCH`, `CI_MERGE_REQUEST_*` |

Each job gets a verdict per event: `runs`, `skipped`, `manual` or `maybe`.
`maybe` covers what the configuration alone cannot decide (`changes:`,
`exists:`, a variable pipewise cannot know) and never counts towards
`redundant-job` or `duplicate-pipeline`: pipewise only reports what it can prove.

A fourth context, `branchWithMR` in `internal/eval/context.go`, is internal: a
push to a branch other than the default one, with an open merge request. Only
`duplicate-pipeline` reads its verdict (`JobResult.BranchWithMR`), next to the
merge request's. It sets `CI_PIPELINE_SOURCE=push`, `CI_COMMIT_BRANCH` and
`CI_COMMIT_REF_NAME` (value unknown, but known to differ from the default
branch: `DefinedOther`) and `CI_OPEN_MERGE_REQUESTS` (value unknown);
`CI_COMMIT_TAG` and `CI_MERGE_REQUEST_*` are undefined. It is not in `Events`,
nor in the reports, `explain` or the Go package: schema 1 is frozen with three
events, and a fourth would need a major version. An expression only this
context reaches is not reported as a problem.

`duplicate-pipeline` is the one exception to "only reports what it can prove":
it also reports when `--skip-branch-pipelines-for-mrs` is `unknown`, the
default, though that project setting, when on, suppresses the branch pipeline.
With `true`, the context's verdicts are all `skipped` and the rule reports
nothing.

Handled without failing: `trigger:` jobs and child pipelines are ignored;
unresolved `include:` and `extends` parents defined in an included file are
reported, and the analysis goes on with the rest.

## Layout

```
pipewise.go         the public Go package (package pipewise): Analyze, Options,
                    Report; example_test.go holds its Go doc examples,
                    external_test.go builds testdata/external as a program of
                    its own module
cmd/pipewise/       CLI (cobra): lint, explain, fetch, version; lint goes
                    through the public package
internal/config/    YAML → typed model; extends, anchors, !reference
internal/actions/   GitHub Actions workflow → its own model; local reusable workflows
internal/eval/      rules evaluator: events, if: expressions, verdicts; for
                    GitHub Actions too (on:, if:, needs:), on internal/actions
internal/rules/     one rule per file; rule.go holds Rule, Finding, All() and Analyze
internal/report/    text and JSON output, from pipewise.Report for lint
internal/fix/       lint --fix: safe fixes as a unified diff
internal/gitlab/    minimal API client for fetch (merged YAML, --fix settings)
tools/formula/      Homebrew formula of a release, for the release workflow
tools/mutate/       compares a mutation testing report with the baselines, for make mutate
schema/             JSON Schemas of the lint and explain JSON reports
testdata/           fixtures and golden files
```

Dependencies: `go.yaml.in/yaml/v3` (the maintained fork of the archived
`gopkg.in/yaml.v3`) and `github.com/spf13/cobra`; in tests only,
`github.com/santhosh-tekuri/jsonschema/v6`, which checks the golden reports
against the published schemas. Add another only with a reason stated in the
pull request.

## Public interface

The JSON reports (`lint --format json`, `explain --format json`), the rule
ids and the Go package at the root of the module (`github.com/damienaulombard/pipewise`)
are what other tools build on. Rule ids are stable and kebab-case. None of
them changes without a major version; until v1.0, a change is called out in
the changelog of the release (see Releasing).

The Go package is a facade: `Analyze`, its `Options` and the `Report` it
returns, field for field the `lint --format json` report. Every exported
identifier of it is part of the public interface and has a doc comment; it
names no type of `internal/` (`TestNoInternalTypes`), so the engine under
`internal/` can still change freely. `cmd/pipewise lint` prints the `Report`
of `Analyze`: the CLI and the library cannot drift apart.

The shape of the reports is published in `schema/lint.json` and
`schema/explain.json` (`"schema": 1`). `internal/report/schema_test.go`
validates every golden report under `testdata/` against them, and checks
that the `rule` enum of `schema/lint.json` holds exactly the ids pipewise
emits: a change to the output updates the schema in the same pull request.

## Adding a rule

1. A file in `internal/rules/` implementing `Rule`, registered in `All()`.
2. A message written for a developer who has not read the README: one sentence
   for what was found, one for the consequence, and a concrete YAML fix.
3. Table-driven tests with a fixture per case, including the cases that must
   not be reported.
4. The rule in the README table, in the `rule` enum of `schema/lint.json`,
   and in `testdata/report/all-rules.*` when it changes the report; out of
   the README Roadmap, where a planned rule is listed
   (`internal/rules/readme_roadmap_test.go` checks it).

## Tests

- Table-driven, fixtures in `testdata/`.
- Golden files (the reports, the `lint --fix` diffs, the Homebrew formula);
  regenerate with `go test ./internal/report ./internal/fix ./tools/formula
  -update` and review the diff.
- The packages listed in `COVER_PKGS` in the `Makefile` stay at **100 %
  statement coverage**, enforced by the single target `make cover-gate`, which
  `make check` and the CI run. An untested branch fails the build instead of
  waiting for review. To gate another package, add it to `COVER_PKGS` and
  nowhere else: `coverage_gate_test.go` checks the `Makefile` and the CI.
- `make mutate`, run by `make check` and the CI, checks what coverage cannot:
  that a test fails when the behaviour changes.
  [gremlins](https://github.com/go-gremlins/gremlins) changes operators and
  conditions in the packages of `MUTATE_BASELINE` in the `Makefile` (each
  change is a mutant) and runs the tests on each. The number after each
  package is how many mutants survive today; the build fails on any other
  number. The output lists every surviving mutant, the known ones included:
  compare its `LIVED` lines (file:line:column, kind of change) with those of
  `make mutate` on `main` to find the new one. Then add a test that fails on
  that change instead of raising the number; when fewer survive, lower the
  number. Two things it does not catch, which still need their own test: an
  inverted order in a list, such as `[]Verdict{Skipped, Maybe, Runs}`, and a
  new condition of a `case` that no test reaches (counted as not covered,
  which does not fail). `coverage_gate_test.go` checks that `make check` and the CI
  still run it.
- An invalid configuration never panics: it becomes a finding and the
  analysis continues.

## Before a pull request

Go 1.26+ and golangci-lint v2. `make mutate`, so `make check` too, needs the
network the first time: it downloads gremlins and the newer Go it asks for.

```sh
make fmt
make check   # tidy check, lint, tests, 100 % coverage of the packages in COVER_PKGS, mutation testing
```

## Releasing

Releases come from the commits, through
[release-please](https://github.com/googleapis/release-please-action)
(`.github/workflows/release.yml`):

- Every push to `main` updates one release pull request: the next version and
  `CHANGELOG.md`, built from the commit titles. `feat` bumps the minor
  version, `fix` the patch; before 1.0 a breaking change (`!`) bumps the
  minor version too.
- Merging the release pull request is the decision to release, usually when a
  milestone is done. It creates a draft GitHub release and its tag; the same
  workflow then builds the archives, smoke-tests the Linux binary, uploads
  them with `SHA256SUMS` and publishes the release. The tag is created with
  the draft (`force-tag-creation`): GitHub would otherwise create it only on
  publishing, and release-please, looking for the previous release in the
  same run, would rebuild a release pull request from the whole history.
- If that publish job fails, the release stays a draft and nothing is public.
  *Re-run failed jobs* from the Actions tab builds the same commit again: it
  is enough for a transient failure. Not *Re-run all jobs*: release-please
  would then see the release as done and skip the publish job. If the code at
  that commit is at fault, delete the draft release and its tag, fix it on
  `main` through a pull request, and release the fix as the next version from
  the next release pull request.
- To call out a change to the public interface, edit the description of the
  release pull request (it becomes the release notes) and `CHANGELOG.md` in
  it, just before merging: release-please rewrites that pull request on every
  push to `main`.
- Once the release is published, the `homebrew` job of the same workflow
  generates the formula from the release's `SHA256SUMS` (`tools/formula`) and
  pushes `Formula/pipewise.rb` to the tap `studio-fita/homebrew-tap`. It is
  the only job that receives the secret `HOMEBREW_TAP_TOKEN`, a fine-grained
  token limited to that repository, Contents read and write. The formula
  exists from v0.7.0 on; releases up to v0.6.0 have none. If the
  job fails, the release stays published; *Re-run failed jobs* runs it alone,
  and pushes nothing when the tap already has the formula at that version.
  A push refused with 401 or 403 means the token expired or lost its access:
  renew it, update the secret, then re-run.
- Do not push version tags by hand: the release workflow only builds what
  release-please creates.
- The repository setting *Settings → Actions → General → Allow GitHub Actions
  to create and approve pull requests* must stay on: release-please opens its
  pull request with the workflow token. Pull requests opened that way do not
  start the CI; the release pull request only changes the changelog and the
  version manifest.
- The ruleset on `main` requires a pull request with a green `Lint + test`,
  squash merges only, and refuses force pushes and deletion. Since the release
  pull request has no CI run, the repository admin merges it through the
  ruleset's bypass, which applies to pull requests only.

## Conventions

- Everything in English: code, comments, CLI messages, docs, issues, pull
  requests.
- [Conventional Commits](https://www.conventionalcommits.org) with a scope:
  `feat(eval): …`, `fix(config): …`, `docs(readme): …`, `chore(repo): …`.
- One pull request per issue, squash-merged.
- No tool attribution in commits, pull requests or issues: no
  `Co-Authored-By` trailer, no "Generated with" line.
- CI runs on pull requests only, and the release workflow on `main` builds and
  publishes without testing again: the project follows its own rules.
