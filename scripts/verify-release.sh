#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")/.."

echo "==> [1/5] Cross-OS go vet (darwin, linux, windows)"
for os in darwin linux windows; do
  echo "  GOOS=$os go vet ./..."
  GOOS="$os" go vet ./...
done

echo "==> [2/5] Cross-OS test compilation (linux, windows)"
for pkg in ./internal/gpu/vulkan ./internal/os/linux ./internal/os/linux/xdg ./internal/rt; do
  echo "  GOOS=linux go test -c $pkg"
  GOOS=linux go test -c -o /dev/null "$pkg"
done
for pkg in ./internal/gpu/d3d12 ./internal/os/windows ./internal/rt; do
  echo "  GOOS=windows go test -c $pkg"
  GOOS=windows go test -c -o /dev/null "$pkg"
done

echo "==> [3/5] Architecture & ABI invariants"
go test -count=1 -run="TestSemanticTierImportDAG|TestNoExportedInternalTypeLeaks" .
go test -count=1 ./internal/gfx/scene ./internal/gfx/gpu

echo "==> [4/5] Full race-detector test suite"
go test -count=1 -race -p 1 ./...

echo "==> [4b/5] Three-way parity gate"
go test -count=1 -v -run='TestThreeWayDifferentialFuzz' ./internal/gpu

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

if [ "$(go env GOOS)" = "darwin" ]; then
  check_zero_allocs ./internal/gpu/metal '^(BenchmarkMetal3CPUEncode|BenchmarkStagingRing2048Write)$'
fi
check_zero_allocs ./internal/rt '^BenchmarkChannelBank50kIdleHover$'

echo "==> All release verification gates PASSED."
