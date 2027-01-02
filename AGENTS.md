# Repository Instructions

This repository (`github.com/adipppp/discordgo`) is a fork of `bwmarrin/discordgo` with user-account session support (`*_user.go`).

## Agent Skills

This project follows the `addyosmani/agent-skills` workflow. The pack is installed at `.agents/skills/` and tracked in `skills-lock.json`.

### Core Rules

- Before acting, check whether a skill applies and load it with the `skill` tool, even when the match seems unlikely. Do not implement directly when a skill applies.
- At session start, or when unsure which skill applies, load `using-agent-skills`.
- Follow the loaded skill's workflow strictly; do not partially apply it or skip its required gates (spec, plan, tests, verification).
- Skills are workflows, not suggestions. For non-trivial work with no spec, start with `spec-driven-development`.
- If a skill conflicts with this file's Git Workflow, Code Conventions, or Verification rules, the repository-specific rules here take precedence.

### Intent → Skill Mapping

- Underspecified request → `interview-me`, then `spec-driven-development`
- Feature or new functionality → `spec-driven-development` → `planning-and-task-breakdown` → `incremental-implementation` + `test-driven-development`
- Bug, failure, or unexpected behavior → `debugging-and-error-recovery`, then `test-driven-development`
- Code review → `code-review-and-quality`
- Refactoring or simplification → `code-simplification`
- API or interface design → `api-and-interface-design`
- Library or API correctness → `source-driven-development`
- High-stakes or unfamiliar change → `doubt-driven-development`
- Git commits, branching, or PRs → `git-workflow-and-versioning`
- CI/CD or release work → `ci-cd-and-automation`, `shipping-and-launch`
- Documentation or ADRs → `documentation-and-adrs`

Lifecycle: DEFINE (`spec-driven-development`) → PLAN (`planning-and-task-breakdown`) → BUILD (`incremental-implementation` + `test-driven-development`) → VERIFY (`debugging-and-error-recovery`) → REVIEW (`code-review-and-quality`) → SHIP (`shipping-and-launch`).

### Execution Model

1. Determine whether any skill applies to the request.
2. Load the matching skill with the `skill` tool, in sequence when the lifecycle requires it.
3. Follow the workflow and its verification gates exactly.
4. Only implement after required spec and plan steps are complete, and report verification evidence before finishing.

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
