# Repository Instructions

This repository (`github.com/adipppp/discordgo`) is a fork of `bwmarrin/discordgo` with user-account session support (`*_user.go`).

## Git Workflow

- Work on a feature branch created from `master` (e.g., `feat/...`, `fix/...`, `chore/...`). Open a pull request to merge back into `master`.
- Never commit or push directly to `master`. Keep `.githooks/` enabled in every clone with:
  ```sh
  git config core.hooksPath .githooks
  ```
- Leave hooks intact; do not bypass them with `--no-verify`.
- Use Conventional Commit subjects (`feat:`, `fix:`, `chore:`, etc.).

## Code Conventions

- Follow [`CONTRIBUTING.md`](CONTRIBUTING.md) for REST method naming, parameter structs, event naming, and named returns.
- Preserve Go 1.13 compatibility in the root module (see `go.mod` and `.github/workflows/ci.yml`).
- Keep historical upstream links (PR comments, wiki pages, copyright headers, and related `bwmarrin/*` repos) pointing to `bwmarrin`.

## Verification

Before finishing code changes, run:

```sh
test -z "$(gofmt -d .)"
go vet ./...
go test ./...
```

Run `go test -race ./...` when supported by the local toolchain (matches CI).
