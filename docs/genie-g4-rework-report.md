# Genie G4 focused rework report

Status: implementation committed for independent review. **G4 remains unaccepted; G5 has not started.**

## Revision and scope

- Base: `bfafe58471d181fe728e17141a6adc93efff225b`
- Rework commit: `06685cb75d13c5e70004180887b466494bb5fde2`
- Worktree: `feat/genie`, clean at report time. Main checkout was not edited; nothing was pushed.
- G4 only: fresh note-section context capture from the selection anchor, clear the prior query for a new context visit while preserving no-context Return to Search, keep clipped-context status and removal visible in the bounded chip, fail closed on missing Genie worker identity, and reject `snapshot_node_id` without `expected_hash` before mutation.
- The note snapshot uses the existing worker append path and application-owned tool event. Existing full-body audit and stale replacement behavior remain covered by the short Go suite.

## Red and green evidence

- Earlier committed red `c2281903373583a9a64dcdae2b7924fe1c8d4dff` and its actual `/tmp/g4g17-red-node.txt` and `/tmp/g4g17-red-go.txt` remain preserved. They are not recharacterized as complete acceptance evidence.
- Fresh section capture red: temporarily restored the old active-element-only capture implementation, then ran `node web/test/notes.test.js`; `focused rendered note section supplies fresh context after focus leaves Find` failed with actual `null`. Output: `/tmp/g4g17-red-section-context.tap`. Restored the fix; Notes suite passes 131/131.
- Existing GW-17 missing-hash red: preserved in `/tmp/g4g17-red-go.txt`; focused `TestGenieNoteSnapshotNodeRequiresCompareHash` passes after the guard.
- Focused browser suites: Genie context 5/5, Notes 131/131, Search 357/357.
- `env GOCACHE=/tmp/g4g-gocache GOTOOLCHAIN=auto go test -short ./...`: exit 0.
- `env GOCACHE=/tmp/g4g-gocache GOTOOLCHAIN=auto go vet ./...`: exit 0.
- `env GOCACHE=/tmp/g4g-gocache GOTOOLCHAIN=auto CGO_ENABLED=0 go build -o /tmp/scimux-genie-g4 ./cmd/scimux`: exit 0.
- `gofmt -d internal/app/notes.go` and `git diff --check`: clean before commit.
- Full Node command ran serially: 106 passed, 7 failed. Failures: `menu-coverage-ranges`, `remote-people-cleanup`, `team-e2e-audit`, `team-e2e-midbody-probe`, `team-e2e-toolchain`, `team-e2e-bootstrap`, `team-e2e-diagnostic-log`. No baseline comparison was completed; these are reported without attribution.

## Coverage and remaining review

- Official `/home/berger/sources/scimux-tools/gobranch/gobranch -base bfafe58471d181fe728e17141a6adc93efff225b ./internal/app` exited 1, reporting 269 unobserved branch outcomes and instrumented-test failures. This is branch-audit evidence only, not a clean suite result. No Go no-drop comparison, raw LCOV BRDA no-drop comparison, or complete branch ledger is claimed.
- Root owns the final build and fresh desktop/iPhone/iPad witness. In particular, phone geometry for the visible `Cut · 8,000` notice still needs independent rendered-geometry confirmation.
- No changes to dependencies, schemas, People behavior, or frozen characterization assertions.
