# Splitus

The Splitus extension combines a [Go backend](backend/go.mod) with an [Angular workspace](frontend/package.json).

## Find the implementation

- [Application logic](backend/app4splitus/) handles bill operations and write checks.
- [Storage](backend/dal4splitus/) defines persistence keys.
- [Minor units](backend/internal/minorunits/) contains amount parsing.
- [UI](frontend/libs/extensions/splitus/ui/) and [runtime](frontend/libs/extensions/splitus/runtime/) are separate frontend libraries.

## Local verification

From the repository root, with the Go toolchain declared in the module and access to its dependencies, run

```sh
(cd backend && go test ./... && go vet ./...)
```

After installing the frontend workspace dependencies with its lockfile's package manager, inspect available targets and run project checks.

```sh
cd frontend
npx --no-install nx show projects
npx --no-install nx run-many -t lint test build
```

Check which targets exist for each project before interpreting the results. Library checks do not verify a host deployment. Record the consuming application's pinned version and verify its integration before release.
