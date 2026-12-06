#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")/.."

echo "==> [1/5] Cross-OS go vet (darwin, linux, windows)"
for os in darwin linux windows; do
  echo "  GOOS=$os go vet ./..."
  GOOS="$os" go vet ./...
done

echo "==> [2/5] Cross-OS test compilation (linux, windows)"
for pkg in ./internal/os/linux ./internal/os/linux/xdg; do
  echo "  GOOS=linux go test -c $pkg"
  GOOS=linux go test -c -o /dev/null "$pkg"
done
echo "  GOOS=windows go test -c ./internal/os/windows"
GOOS=windows go test -c -o /dev/null ./internal/os/windows

echo "==> [3/5] Architecture & arena memory invariants"
go test -count=1 -run="TestSemanticTierImportDAG|TestNoExportedInternalTypeLeaks" .
go test -count=1 -run="TestArenaSlabsZeroGCPointers|TestNodeStructSizes" ./ui

echo "==> [4/5] Race-detector test suite"
host_os="$(go env GOOS)"
go test -count=1 -race . ./sys/... ./native/... ./gfx/... ./rt/... ./kit/... ./examples/... ./cmd/etch/... \
  ./internal/os/driver/... ./internal/os/stub/... ./internal/os/mock/... "./internal/os/${host_os}/..." \
  ./internal/gpu/... ./internal/devhost/... ./ui/uitest/...

# Run ./ui in its own uncontended invocation to keep sub-frame latency tests deterministic under -race.
go test -count=1 -race ./ui

echo "==> [4b/5] AuditParity cross-backend & incremental parity gate"
audit_out="$(go test -count=1 -v -run='AuditParity' ./rt/... ./ui/... ./ui/uitest/...)"
echo "$audit_out"
if ! echo "$audit_out" | awk '/^--- PASS: .*AuditParity/ { p++ } END { exit (p == 0 ? 1 : 0) }'; then
  echo "ERROR: AuditParity gate matched 0 passing tests" >&2
  exit 1
fi

echo "==> [5/5] Steady-state 0 allocs/op benchmark gate"
check_zero_allocs() {
  local pkg="$1"
  local pat="$2"
  local out
  out="$(go test -run=^$ -bench="$pat" -benchmem "$pkg")"
  echo "$out"
  if echo "$out" | awk '/^Benchmark/ && $NF == "allocs/op" { m++; if ($(NF-1)+0 != 0) bad=1 } END { exit (m == 0 || bad != 0) ? 1 : 0 }'; then
    return 0
  fi
  echo "ERROR: zero-alloc gate failed or matched 0 benchmarks in $pkg ($pat)" >&2
  return 1
}

check_zero_allocs ./gfx/scene '^BenchmarkIdleCompile$'
check_zero_allocs ./ui '^(BenchmarkPresenceSteadyZeroAlloc|BenchmarkTextStateLeafPatch|BenchmarkReactiveColor120Hz|BenchmarkPaintedTextRow3000ColorTick120Hz)$'

echo "==> All release verification gates PASSED."
