#!/usr/bin/env bash
# The checks CI runs, before a push (Git Bash on Windows, or Linux):
#
#   scripts/check.sh          everything below
#   scripts/check.sh go       gofmt, vet, tests, Linux vet, golangci-lint
#   scripts/check.sh edge     the Lua driver: tests, syntax, profiles, luacheck
#
# .githooks/pre-push runs it; `git config core.hooksPath .githooks` turns
# that on for a clone. The linter's version and the Linux package list are
# read from ci.yml, so there is one place to change them.
set -uo pipefail
cd "$(dirname "$0")/.."
export CGO_ENABLED=0
what=${1:-all}
failed=()

step() { # step <name> <command...>: runs all steps, reports at the end
  local name=$1 out
  shift
  printf '%-28s' "$name"
  if out=$("$@" 2>&1); then
    echo ok
  else
    echo FAILED
    printf '%s\n' "$out" | grep -vE '^ok |no test files' | tail -n 60
    failed+=("$name")
  fi
}

fmt_clean() {
  local bad
  bad=$(gofmt -l .) || return 1
  [ -z "$bad" ] || { echo "run gofmt -w on:"; echo "$bad"; return 1; }
}

ci=.github/workflows/ci.yml
lint_version=$(sed -n 's/^ *version: \(v2\.[0-9.]*\) *$/\1/p' "$ci")
linux_packages=$(sed -n '/LINUX_PACKAGES: >-/,/steps:/p' "$ci" | grep -oE '\./[A-Za-z0-9_/]+' | tr '\n' ' ')
if [ -z "$lint_version" ] || [ -z "$linux_packages" ]; then
  echo "check.sh: cannot read the linter version or LINUX_PACKAGES from $ci" >&2
  exit 1
fi

if [ "$what" = all ] || [ "$what" = go ]; then
  step gofmt fmt_clean
  step "go vet" go vet ./...
  # shellcheck disable=SC2086 # a list of packages
  step "go vet (linux)" env GOOS=linux go vet $linux_packages
  step "go test" go test ./...
  # Built from source by the Go toolchain: nothing to install, and the same
  # version as CI. The first run compiles it (a few minutes), then it is
  # cached.
  step "golangci-lint $lint_version" go run "github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$lint_version" run ./...
fi

if [ "$what" = all ] || [ "$what" = edge ]; then
  if ! command -v node >/dev/null; then
    echo "edge: skipped (no node); CI runs it"
  else
    cd edge || exit 1
    [ -d node_modules/fengari ] || step "npm install" npm install --no-audit --no-fund
    step "edge tests" node tools/lua.js tests/run.lua
    step "edge syntax" node tools/lua.js tests/syntax.lua
    step "edge profiles" node tools/gen-profiles.js --check
    if command -v luacheck >/dev/null; then
      step luacheck luacheck --codes src tests
    else
      echo "luacheck                    skipped (not installed); CI runs it"
    fi
    cd ..
  fi
fi

if [ ${#failed[@]} -gt 0 ]; then
  echo "failed: ${failed[*]}"
  exit 1
fi
