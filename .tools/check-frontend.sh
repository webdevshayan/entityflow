#!/usr/bin/env bash
# Frontend quality gate for apps/web (issue #46, escalation #45 point 4).
# Stages:
#   1. lint   — eslint over apps/web using apps/web/eslint.config.mjs (flat config)
#   2. format — prettier --check over apps/web using the repo-root .prettierrc
#   3. tests  — vitest run over apps/web/__tests__ (CI mode, no watch)
# Contract: exit non-zero on any failure; print one summary line per stage.

set -euo pipefail

cd "$(dirname "$0")/.."

fail() {
  echo "FAIL: $1" >&2
  exit 1
}

WEB_DIR="apps/web"

# 0. Environment sanity: pinned toolchain must be installed before the gate runs.
command -v node >/dev/null 2>&1 || fail "node is not installed"
[ -d "$WEB_DIR/node_modules/.bin" ] || fail "$WEB_DIR/node_modules missing — run: npm ci --prefix $WEB_DIR"

# 1. Lint apps/web. ESLint auto-detects apps/web/eslint.config.mjs (flat config) from $WEB_DIR.
(cd "$WEB_DIR" && ./node_modules/.bin/eslint .) \
  || fail "eslint reported problems in $WEB_DIR"
echo "STAGE OK: lint (eslint apps/web)"

# 2. Format check. Prettier resolves the repo-root .prettierrc by walking up from each file.
./"$WEB_DIR"/node_modules/.bin/prettier --check "$WEB_DIR/**/*.{ts,tsx,css,mjs,json}" \
  || fail "prettier check reported unformatted files in $WEB_DIR"
echo "STAGE OK: format (prettier apps/web)"

# 3. Unit suite. `vitest run` is one-shot CI mode; never leave a watcher running.
(cd "$WEB_DIR" && ./node_modules/.bin/vitest run) \
  || fail "vitest suite failed in $WEB_DIR"
echo "STAGE OK: tests (vitest run, $WEB_DIR/__tests__)"

echo "check-frontend: all stages passed"
