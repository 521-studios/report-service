# Reviewer notes (orchestrator only; reviewers don't see this file)

Go reviewers for report-service (`service/` Go module), copied from membership-service's roster, plus this repo's own `security-reviewer`. The store and API tests need DynamoDB Local (see CLAUDE.md).

**Load on ares (TEAM.md):** every Go build, vet or test runs as `GOFLAGS=-p=4 GOMAXPROCS=4 nice -n 19 ionice -c3 go test ./internal/<pkg>`. Check `uptime` and /proc/pressure/memory first. Put this in every reviewer prompt; reviewers that run tests go one at a time.

**Dropped defaults:** `silent-failure-hunter` (covered by error-handling-reviewer), `comment-analyzer` (clarity-reviewer), `code-simplifier` (complexity-reviewer + dead-code-reviewer).

**Deferral:** a P2 or P3 finding may be deferred with a beads ticket linked in the PR; P1 is not deferrable.

**CI today:** gofmt, `go vet`, `go test ./...`, `go test -race ./...`. staticcheck, gocognit and deadcode are not in CI; their absence is not a finding.

No external review bots (TEAM.md rule 9); `config.json` disables them.
