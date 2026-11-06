## What does this change?

<!-- A short description of the change and why it's needed. Link related issues, e.g. "Closes #123". -->

## How did you verify it?

<!-- Commands you ran and what you checked in the app. For UI changes, add light and dark mode screenshots. -->

- [ ] `gofmt` clean, `go vet ./...` and `go build ./...` pass
- [ ] `npm --prefix web run build` passes
- [ ] Tried the change in a running Milo (web UI or desktop client)

## Checklist

- [ ] The pull request focuses on one change
- [ ] Docs updated if behavior changed
- [ ] `CHANGELOG.md` updated under **Unreleased** if users will notice the change
- [ ] UI changes use the `--milo-*` design tokens and respect `prefers-reduced-motion`
