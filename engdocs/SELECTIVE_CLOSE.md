# Selective close on the batch-applier role

`issueops.SelectiveCloseApplier` is an optional extension of the actual
`issueops.BatchApplier` returned by a backend. Call
`issueops.ApplySelectiveClose(ctx, role, request)` with a
`issueops.SelectiveCloseRequest`; an old role without the extension returns
`*issueops.ErrUnsupported` without calling its ordinary batch method. Do not
substitute Force, a pre-read followed by a close, or a raw transaction.

The fixed operation is one metadata patch followed by one close, on the same
exact issue ID, in the existing batch transaction. `ExpectedVersion` is required
by value and guards the metadata update against the lifecycle `RowVersion`.
Metadata uses the existing `MetadataPatch` rules, including sibling-key
preservation. The close persists `Reason` and `Session`. The result contains the
ordinary two ordered batch item results. A failed item returns no populated
outcomes and rolls back metadata, lifecycle changes, audit events, and derived
state together. Existing public validation, version, missing-row, and blocked
error identities are retained.

Only the open-children refusal is bypassed. No child lifecycle or metadata patch
is requested; ordinary derived blocked-state maintenance still runs. There is no
Force option on this request, and no new field on `CloseItem`,
`CloseRequest`, `ApplyBatchRequest`, Storage, or Lifecycle. Ordinary callers keep
their previous Force behavior: false enforces both policies; true bypasses both
policies but not a version precondition.

## The blocker predicate is not readiness

Selective close retains the historical close predicate:

- An already-closed target keeps the existing idempotent close semantics.
- Otherwise refusal requires stored `is_blocked` and at least one live direct
  `blocks`, `waits-for`, or `conditional-blocks` target.
- Live direct targets exclude missing, closed, and pinned targets. The direct
  list does not reimplement waits-for gate evaluation or broader readiness.
- Purely inherited blocking or a stale blocked flag without a live direct
  target does not introduce a new refusal.

Blocker-edge inserts and metadata refreshes coordinate on the source target of
this decision. Blocked-state mark/recompute writers coordinate on their existing
mutation/affected IDs, covering dependency removal, blocker status changes, and
waiter child changes. They reuse the existing dependency-coordination cells for
both tiers; no new graph scan, lock, schema, migration, or retry mechanism is
introduced. The close and relevant writers rewrite the same cells with distinct
values so an overlapping stale snapshot must conflict rather than cell-merge.

## Implementations and verification boundary

Both SQL store roles use the existing common batch executor. The independent
UOW executor uses an operation-specific optional domain accessor and repository
method. Missing domain support refuses before the first data item; it does not
fall back to the forced or unchecked close. Hook and telemetry decorators
preserve the operation. UOW notifications remain buffered until commit; rolled
back attempts announce nothing, and only changed items announce success.

Focused tests exercise real embedded SQL transactions, metadata rollback, old
Force controls, a causal two-connection race in one native pool, and the actual
UOW/domain/repository path over an embedded engine. These are not SQL-server,
HTTP, independent-runtime, or full-suite conformance evidence. Those transports
need their own executed witnesses before claiming parity. No HTTP implementation
or capability registry entry is added here. ReadyUpdater is outside this change.
