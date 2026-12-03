#!/usr/bin/env bash
# CI smoke validation — runs in CI before the real quality jobs (issue #1).
# Guards:
#   1. vercel.json parses, defines web/api services, and routes /api/(.*) -> api
#      before /(.*) -> web.
#   2. .env.example documents DATABASE_URL and JWT_SECRET.
#   3. BYOK: no LLM_*/OPENAI_*/ANTHROPIC_* variable may appear in any committed env file —
#      LLM keys enter per-request via the X-LLM-API-Key header, never via the environment.
set -euo pipefail

cd "$(dirname "$0")/.."

fail() {
  echo "FAIL: $1" >&2
  exit 1
}

# 1. vercel.json — parse + services + rewrite order & destinations.
command -v jq >/dev/null 2>&1 || fail "jq is not installed"
if ! err=$(jq -e . vercel.json 2>&1 >/dev/null); then
  fail "vercel.json is not valid JSON ($err)"
fi

jq -e '.services.web.root and .services.api.root' vercel.json >/dev/null \
  || fail "vercel.json must define services.web and services.api with root paths"

api_idx=$(jq -r '.rewrites | map(.source) | index("/api/(.*)") // empty' vercel.json)
web_idx=$(jq -r '.rewrites | map(.source) | index("/(.*)") // empty' vercel.json)

[ -n "$api_idx" ] || fail "vercel.json is missing the /api/(.*) rewrite (backend)"
[ -n "$web_idx" ] || fail "vercel.json is missing the /(.*) rewrite (frontend)"
[ "$api_idx" -lt "$web_idx" ] || fail "vercel.json must evaluate /api/(.*) before /(.*)"

jq -e '.rewrites[] | select(.source == "/api/(.*)") | .destination.service == "api"' vercel.json >/dev/null \
  || fail "vercel.json /api/(.*) rewrite must target service \"api\""
jq -e '.rewrites[] | select(.source == "/(.*)") | .destination.service == "web"' vercel.json >/dev/null \
  || fail "vercel.json /(.*) rewrite must target service \"web\""

echo "OK: vercel.json parses; web/api services configured and rewrites ordered properly"

# 2. .env.example — both server-side secrets are documented.
grep -q '^DATABASE_URL=' .env.example || fail ".env.example is missing DATABASE_URL"
grep -q '^JWT_SECRET=' .env.example || fail ".env.example is missing JWT_SECRET"
echo "OK: .env.example contains DATABASE_URL and JWT_SECRET"

# 3. BYOK grep-guard — scan every committed env file for LLM provider variables.
env_files=$(git ls-files | grep -E '(^|/)\.env' || true)
if [ -z "$env_files" ]; then
  fail "no committed env files found (expected at least .env.example)"
fi
while IFS= read -r f; do
  if grep -Eq '^[[:space:]]*(export[[:space:]]+)?(LLM_|OPENAI_|ANTHROPIC_)[A-Za-z0-9_]*=' "$f"; then
    fail "BYOK violation: $f defines an LLM_/OPENAI_/ANTHROPIC_ variable"
  fi
done <<<"$env_files"
echo "OK: BYOK grep-guard clean — no LLM_/OPENAI_/ANTHROPIC_ vars in committed env files"

echo "All config guards passed."
