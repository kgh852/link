# 0003 Release by pushing a tag

## Context

The lab Image Updater deploys new semver image tags. Something has to create the `vX.Y.Z`
git tag that triggers the release image build.

## Options

| Option | For | Against |
|---|---|---|
| release-please | Version and changelog derived from Conventional Commits | Its release PR is opened with `GITHUB_TOKEN`, so CI does not run on it and required checks stay empty. Fixing that needs a PAT or a GitHub App, one more secret to manage. |
| Manual `git tag` + push | One command, no extra secret, tag push runs CI normally | Version number is chosen by hand |

## Decision

Push the tag by hand. CI on the tag runs tests, pushes the image and creates a GitHub
release with `gh release create --generate-notes`, which lists merged PRs.

## Costs

- No `CHANGELOG.md` in the repo; release notes live on GitHub releases.
- Choosing the version is a manual step.

## Revisit when

- Releases become frequent enough that picking versions by hand causes mistakes.
- A GitHub App token is already available for other automation.
