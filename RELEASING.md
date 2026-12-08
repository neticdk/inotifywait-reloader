# Releasing inotifywait-reloader

Pushing a tag `vX.Y.Z` or `vX.Y.Z-rc.N` runs the CD workflow. GoReleaser
builds the binaries and the image, creates the GitHub release and pushes the
image to `ghcr.io/neticdk/inotifywait-reloader`, and the workflow attests the
build provenance.

## Release notes

Every release has two parts:

- **Hand-written notes** from `release-notes/`, at the top. These tell users
  what changed and what they need to do.
- **A generated changelog** below them, which GoReleaser groups into Features,
  Fixes, Dependencies and Other by the PR title.

A PR that users will notice, such as a new setting or a change in behavior,
adds its note to `release-notes/.unreleased.md` in the same PR. Renovate's
`(deps)` PRs need no note.

## Release candidates

Tag a release candidate from `main`:

```sh
git switch main && git pull
git tag -a v0.2.0-rc.1 -m "v0.2.0-rc.1"
git push origin v0.2.0-rc.1
```

A tag with a suffix is published as a prerelease, with the notes in
`release-notes/.unreleased.md`. The image gets only the tag of the release
candidate and does not move `latest`. Name release candidates `-rc.1`, `-rc.2`
and so on.

## Releases

A release covers the changes since the previous release, which is the latest
tag on `main` without a suffix.

1. **Choose the version.** Bump the minor version when the release has new
   features or behavior changes, and the patch version when it has only fixes.
2. **Open a release PR**, titled `chore: release vX.Y.Z`, that renames
   `release-notes/.unreleased.md` to `release-notes/vX.Y.Z.md`. Edit the notes
   in the same PR: merge related notes and check the links.
3. **Merge the release PR, then tag the merge commit:**
   ```sh
   git switch main && git pull
   git tag -a vX.Y.Z -m "vX.Y.Z"
   git push origin vX.Y.Z
   ```
4. **Check the release page** when the CD workflow has finished.

Prefer pushing a tag to creating a release in the GitHub UI. A release created
there is public before the CD workflow has built anything. GoReleaser then
replaces its notes with the notes file and the generated changelog, so text
typed into the UI is lost. For the same reason, change notes in
`release-notes/vX.Y.Z.md` rather than on the release page: running the CD
workflow again for the tag writes the notes again.
