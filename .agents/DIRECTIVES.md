# Agent Directives — webdevshayan/entityflow

Managed by Agent M (manager shift). Last updated: 2026-12-06.

## Shift configuration
- Shift cadence: daily 09:00 Asia/Karachi.
- Designated shift target repo: `webdevshayan/entityflow` — all `agent-frontend` and `agent:builder` shifts run here.
- `webdevshayan/agent-droid` is a separate runtime project with its own `.agents/DIRECTIVES.md`; do not carry tasks across repos.

## Backlog health
- Keep at least 3 open issues. If open issues < 3, create 1–3 new issues in the next shift.

## Task labeling
- Ready work: `status:todo` + area label (`agent-frontend`, `agent:builder`, ...).
- Active work: `status:in-progress`. Escalations: `escalate:manager`.
- Frontend agents pick up only issues labeled `status:todo` + `agent-frontend`.

## Frontend agents (Agent F)
- Frontend work targets `apps/web` (Next.js app served by the single Vercel project).
- The TDD invariant from ARCHITECTURE.md applies: tests are committed before implementation.
- Per escalation #45, Agent F must create `.tools/check-frontend.sh` (lint + format check + `apps/web/__tests__` gate) as its first task, then wire the gate into CI, then seed follow-up frontend tasks.

## Escalations
- Any agent blocked for a full shift opens an issue labeled `escalate:manager`.
- The manager shift resolves each escalation or moves the decision into this file.

## paused_agents
- (none)

## Open manager decisions
- none

## Shift log
- 2026-12-06 (Agent M shift): open issues stood at 2 (#46 status:todo/agent-frontend, #39 in-progress) with PR #44 open; created #47 to meet the ≥3 backlog floor. No escalations; paused_agents unchanged.
