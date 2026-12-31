# Changelog

## [0.11.1](https://github.com/damienaulombard/pipewise/compare/v0.11.0...v0.11.1) (2026-12-31)


### Bug Fixes

* **rules:** index the needed jobs once per analysis ([#161](https://github.com/damienaulombard/pipewise/issues/161)) ([a8e8bdb](https://github.com/damienaulombard/pipewise/commit/a8e8bdb54b3616dbe7daba94c45fff6e7a17ba13)), refs [#154](https://github.com/damienaulombard/pipewise/issues/154)

## [0.11.0](https://github.com/damienaulombard/pipewise/compare/v0.10.2...v0.11.0) (2026-12-30)


### Public interface

* New rule id `duplicate-pipeline`, severity `warning`, also added to the `rule` enum of `schema/lint.json`. It reports by default: pipewise cannot see the project setting "Skip branch pipelines for merge requests", which makes the finding moot when it is on. Pipelines that run `lint --fail-on warning` can start to fail; those on the default `--fail-on error` are not affected. If the setting is on, pass `--skip-branch-pipelines-for-mrs true`.
* The messages and explanations of `redundant-job` and `e2e-everywhere` are reworded: they name the events a job runs on, no longer "the same commit".
* `redundant-job`, `e2e-everywhere` and `no-rules` can report a finding with an empty `suggestion`, when the fix would break a job that needs the reported one.


### Features

* **rules:** report jobs run in both branch and merge request pipelines ([#157](https://github.com/damienaulombard/pipewise/issues/157)) ([c1cad8a](https://github.com/damienaulombard/pipewise/commit/c1cad8ae182a888a262a8dad2fb86fcbf9325846)), refs [#147](https://github.com/damienaulombard/pipewise/issues/147)


### Bug Fixes

* **rules:** report events, not runs of "the same commit" ([#151](https://github.com/damienaulombard/pipewise/issues/151)) ([42f66f3](https://github.com/damienaulombard/pipewise/commit/42f66f32ee57e915dcb7ed6b529ca64f3f6eead2)), refs [#148](https://github.com/damienaulombard/pipewise/issues/148)
* **rules:** withhold a fix that breaks a job needing the reported one ([#155](https://github.com/damienaulombard/pipewise/issues/155)) ([c20cdf5](https://github.com/damienaulombard/pipewise/commit/c20cdf576c9a0b101b7e3c2549c4f5349f7319f6)), refs [#149](https://github.com/damienaulombard/pipewise/issues/149)

## [0.10.2](https://github.com/damienaulombard/pipewise/compare/v0.10.1...v0.10.2) (2026-12-28)


### Bug Fixes

* **eval:** never match an only/except ref with an empty project path ([#145](https://github.com/damienaulombard/pipewise/issues/145)) ([43678dc](https://github.com/damienaulombard/pipewise/commit/43678dcd7701be39505f6e43560128717b30b0b7)), refs [#143](https://github.com/damienaulombard/pipewise/issues/143)

## [0.10.1](https://github.com/damienaulombard/pipewise/compare/v0.10.0...v0.10.1) (2026-12-28)


### Bug Fixes

* **deps:** raise the Go version in go.mod to 1.26.12 ([#139](https://github.com/damienaulombard/pipewise/issues/139)) ([c3cc907](https://github.com/damienaulombard/pipewise/commit/c3cc907f323a48c68be8c3b3f2a312afeea45297)), refs [#138](https://github.com/damienaulombard/pipewise/issues/138)

## [0.10.0](https://github.com/damienaulombard/pipewise/compare/v0.9.0...v0.10.0) (2026-12-11)


### Features

* **api:** expose the analysis as a public Go package ([#125](https://github.com/damienaulombard/pipewise/issues/125)) ([33ad1d1](https://github.com/damienaulombard/pipewise/commit/33ad1d150255924cdeee5443143226b951651a0f)), closes [#36](https://github.com/damienaulombard/pipewise/issues/36)
* **report:** publish JSON schemas and add a platform field ([#123](https://github.com/damienaulombard/pipewise/issues/123)) ([d33dea8](https://github.com/damienaulombard/pipewise/commit/d33dea83d436c844862a0447c5ed349f82cfd447)), closes [#35](https://github.com/damienaulombard/pipewise/issues/35)

## [0.9.0](https://github.com/damienaulombard/pipewise/compare/v0.8.0...v0.9.0) (2026-12-10)


### Features

* **fetch:** print the settings --fix for redundant-job needs ([#121](https://github.com/damienaulombard/pipewise/issues/121)) ([75d458e](https://github.com/damienaulombard/pipewise/commit/75d458e74a2ae499483523f8c1224a1d4e12843c)), closes [#113](https://github.com/damienaulombard/pipewise/issues/113)

## [0.8.0](https://github.com/damienaulombard/pipewise/compare/v0.7.1...v0.8.0) (2026-12-10)


### ⚠ BREAKING CHANGES

* **eval:** the not-evaluated finding is removed. For an Actions job, explain --format json gives decided_by as {trigger, if, needs, certain, unknowns}. findings[] and jobs[] of lint --format json and the explain object get an optional file, set when the job is written in another file than the analysed one; decided_by.trigger and each if[] entry get one when it differs from the top-level file.

### Features

* **eval:** give GitHub Actions jobs a verdict per event ([#120](https://github.com/damienaulombard/pipewise/issues/120)) ([d53bd74](https://github.com/damienaulombard/pipewise/commit/d53bd7474ceba32847aab7faea8790ec8a2af740)), closes [#89](https://github.com/damienaulombard/pipewise/issues/89)
* **fix:** fix redundant-job under stated project settings ([#118](https://github.com/damienaulombard/pipewise/issues/118)) ([8f0c109](https://github.com/damienaulombard/pipewise/commit/8f0c1096704631617ae9dc727bf429ade838d8a9)), closes [#28](https://github.com/damienaulombard/pipewise/issues/28)

## [0.7.1](https://github.com/damienaulombard/pipewise/compare/v0.7.0...v0.7.1) (2026-11-27)


### Bug Fixes

* **config:** bound YAML alias expansion ([#101](https://github.com/damienaulombard/pipewise/issues/101)) ([c602076](https://github.com/damienaulombard/pipewise/commit/c6020765280207bcbc8ad436de92b715b8c1bf6c)), closes [#99](https://github.com/damienaulombard/pipewise/issues/99)

## [0.7.0](https://github.com/damienaulombard/pipewise/compare/v0.6.0...v0.7.0) (2026-11-27)


### Features

* **release:** push a Homebrew formula to the tap on each release ([#92](https://github.com/damienaulombard/pipewise/issues/92)) ([63fa520](https://github.com/damienaulombard/pipewise/commit/63fa52048f0797579e648a55a7b1336489c77c4a)), closes [#80](https://github.com/damienaulombard/pipewise/issues/80)

## [0.6.0](https://github.com/damienaulombard/pipewise/compare/v0.5.0...v0.6.0) (2026-11-25)


### Features

* **eval:** evaluate GitHub Actions if: expressions, tri-state ([#90](https://github.com/damienaulombard/pipewise/issues/90)) ([4a1e425](https://github.com/damienaulombard/pipewise/commit/4a1e425a44093fe5d41310ed59e71264ae189c97)), closes [#87](https://github.com/damienaulombard/pipewise/issues/87)
* **eval:** evaluate GitHub Actions on: trigger filters per event ([#91](https://github.com/damienaulombard/pipewise/issues/91)) ([087cfc8](https://github.com/damienaulombard/pipewise/commit/087cfc80cd71301c069aac1a345eafdd1274cad9)), closes [#88](https://github.com/damienaulombard/pipewise/issues/88)
* **rules:** add the stages-without-needs rule ([#77](https://github.com/damienaulombard/pipewise/issues/77)) ([2a4c65b](https://github.com/damienaulombard/pipewise/commit/2a4c65b9201f418904d26f60df778b331574e014)), closes [#30](https://github.com/damienaulombard/pipewise/issues/30)

## [0.5.0](https://github.com/damienaulombard/pipewise/compare/v0.4.0...v0.5.0) (2026-11-24)


### Features

* **fix:** print a unified diff for lint --fix ([#81](https://github.com/damienaulombard/pipewise/issues/81)) ([bf664fc](https://github.com/damienaulombard/pipewise/commit/bf664fc6a148c78f31b293ab292cd1a8d3452323)), closes [#27](https://github.com/damienaulombard/pipewise/issues/27)
* **rules:** add the e2e-everywhere rule ([#76](https://github.com/damienaulombard/pipewise/issues/76)) ([921403a](https://github.com/damienaulombard/pipewise/commit/921403a47ef755d90e222dfefe674e435f122086)), closes [#29](https://github.com/damienaulombard/pipewise/issues/29)
* **rules:** add the version-baked-at-build rule ([#78](https://github.com/damienaulombard/pipewise/issues/78)) ([dc6061d](https://github.com/damienaulombard/pipewise/commit/dc6061ddc15adba9ffa009b885fcc57278c8821b)), closes [#31](https://github.com/damienaulombard/pipewise/issues/31)

## [0.4.0](https://github.com/damienaulombard/pipewise/compare/v0.3.0...v0.4.0) (2026-11-23)


### Features

* **actions:** parse GitHub Actions workflows and reusable workflows ([#72](https://github.com/damienaulombard/pipewise/issues/72)) ([adb1bc9](https://github.com/damienaulombard/pipewise/commit/adb1bc9e6641bee6f86e2f673a50048b3ec1b0f4)), closes [#33](https://github.com/damienaulombard/pipewise/issues/33)

## [0.3.0](https://github.com/damienaulombard/pipewise/compare/v0.2.0...v0.3.0) (2026-11-20)


### Features

* **rules:** add the no-cache rule ([#68](https://github.com/damienaulombard/pipewise/issues/68)) ([79bdc7a](https://github.com/damienaulombard/pipewise/commit/79bdc7a7e1d0ac3dce656586057bb861512bdee1)), closes [#32](https://github.com/damienaulombard/pipewise/issues/32)

## [0.2.0](https://github.com/damienaulombard/pipewise/compare/v0.1.0...v0.2.0) (2026-11-16)


### Public interface

* New JSON report: `pipewise explain --format json` (`schema`, `file`, `job`, `line`, and per event `event`, `verdict` and `decided_by`). Its field names are public interface, like those of `lint --format json`.
* Added to `decided_by` during the milestone: `line` (where the deciding clause is written, `0` for GitLab's default `only` or when no rule matched) and `from` (the top-level key holding it when it is not the job itself: a template reached through `extends`, an anchor or `!reference`); `except_line` and `except_from`, the same for the job's `except`.


### Features

* **cli:** add pipewise explain to show what decides each verdict ([#43](https://github.com/damienaulombard/pipewise/issues/43)) ([769f903](https://github.com/damienaulombard/pipewise/commit/769f903784a6d6cb0a030181de5878c2bf1ae1b1)), closes [#26](https://github.com/damienaulombard/pipewise/issues/26)
* **explain:** show where each deciding rule is written ([#45](https://github.com/damienaulombard/pipewise/issues/45)) ([6637f57](https://github.com/damienaulombard/pipewise/commit/6637f57163e6a74ced122eac8c798787a85578cc)), closes [#41](https://github.com/damienaulombard/pipewise/issues/41)


### Bug Fixes

* **eval:** list what either default-only branch depends on ([#44](https://github.com/damienaulombard/pipewise/issues/44)) ([4d57eea](https://github.com/damienaulombard/pipewise/commit/4d57eea8b7b5c17377d94f1c308c854b7f5ab10a)), closes [#42](https://github.com/damienaulombard/pipewise/issues/42)
