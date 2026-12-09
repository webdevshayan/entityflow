# List API contract — offset vs. cursor (keyset) pagination

Issue #64 scopes cursor pagination to the **deals**, **tasks/activities**
and **search** list endpoints. This document is the contract the web app
and any API consumer build against.

## Why the change

Offset pagination (`?page=&limit=`) computes a window by position. When a
row is inserted between two page requests, every window shifts: the walk
serves the same row twice on adjacent pages or skips one entirely. Keyset
(cursor) pagination anchors each page on the last row's
`(created_at DESC, id DESC)` pair and walks strictly downward, so concurrent
inserts are always "newer than the anchor" and can never disturb an
in-flight walk.

## The cursor contract (deals and tasks/activities)

- Opt-in: any presence of the `cursor` query parameter — **including the
  empty value**, which starts the walk — switches the endpoint into cursor
  mode. Without the parameter, the legacy `?page=&limit=` behavior is
  preserved for existing consumers.
- Request: `GET /api/deals?cursor=<opaque>&limit=<n>` (deals also honor
  `&stage=`; tasks also honor `&type=&status=&entity_type=&entity_id=` — the
  activity feed pair).
- Response:

  ```json
  {
    "data": [ ...rows... ],
    "meta": { "limit": 25, "total": 137, "next_cursor": "eyJ0cyI6..." }
  }
  ```

  - `total` is the filter's full row count — stable on every page of a
    walk (the anchor only positions the page inside it).
  - `next_cursor` is an opaque base64url token of the last row's
    `(created_at, id)` anchor; clients only ever echo it back. `""` means
    the walk is done.
  - A full page (`len(data) == limit`) always carries a non-empty
    `next_cursor`; walking one extra empty page at the exact end is
    possible and benign.
- Errors: a malformed cursor is `422 {"error":"invalid_request"}` — never a
  silent restart of the walk. `limit` is clamped to `[1, 100]`.
- Ordering: `created_at DESC`, tie-broken by `id DESC`. Rows are never
  duplicated or skipped across a walk, even when rows are inserted between
  page requests (verified by `TestDealsCursorPaginationStableUnderInserts`
  and the store-level `TestListDealsCursorStableUnderInserts`).

## Search

`GET /api/search?q=` keeps its grouped response shape (the web SearchPage
renders `{results: {leads, companies, contacts, deals, tasks}}`). The
offset-breakage risk inside search was the **lead scan** — it used to walk
`?page=` windows of the leads store while matching. It now walks
`leads.ListCursor` (same keyset contract as above), so concurrent inserts
can no longer duplicate or skip lead hits. CRM-side groups stay capped per
group (`maxSearchPerGroup`), which is a bounded in-memory scan by design.

## Agent runs (explicitly out of scope)

`GET /api/agent/runs` keeps `?page=&limit=` — issue #64's cursor scope is
deals/tasks/activities/search, and the run log is a bounded (500/tenant)
log, not a walkable ledger.

## Legacy mode

`?page=&limit=` keeps working exactly as before on every endpoint above
(defaults 1/25, clamped). New consumers should prefer cursor mode; the
offset mode remains for the current web pages and will be retired by the
frontend when those surfaces move to cursors.
