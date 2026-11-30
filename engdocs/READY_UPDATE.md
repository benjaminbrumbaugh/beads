# Exact-ID versioned ready-update

`issueops.ReadyUpdateApplier` is an optional extension of the actual
`issueops.BatchApplier` role. Call `issueops.ApplyReadyUpdate(ctx, role, request)`.
An older role returns `*issueops.ErrUnsupported` before its ordinary batch method
is called. Do not substitute a ready pre-read plus CAS, claim, or raw transaction.
No existing required interface, update flag, HTTP wire, or registry entry changes.

`ReadyUpdateRequest` requires an exact `IssueID`, `Actor`, and an
`ExpectedVersion` by value. `Patch` is the existing `IssuePatch`, including its
field, label, and metadata merge/replace/unset rules. The result contains one
ordinary update item, with its transactional post-update snapshot and version.
A failed operation returns no populated outcomes and commits no partial fields,
metadata, events, or notifications. Existing validation, missing-row, and version
error identities remain usable through `errors.Is`; admission refusal is
`issueops.ErrNotReady`.

## Admission, not an implicit claim

The **pre-patch** row must:

- match the expected lifecycle RowVersion;
- have no assignee and not be ephemeral;
- have status other than `closed`, `in_progress`, or `deferred`;
- have no `defer_until` later than the operation's UTC clock;
- have no exact type in supplied `ExcludeTypes` and no exact label in supplied
  `ExcludeLabels`; and
- not be blocked according to the existing `IsBlockedInTx` predicate, including
  inherited blocking and the maintained waits-for/conditional-blocks state.

The status projection is deliberately **not raw-open-only**: blocked, pinned,
and custom raw statuses remain eligible if the other predicates hold. A row
still recorded deferred is refused even with a past date; a recorded wake to
open permits admission after the date. NoHistory alone does not exclude a row.
The supplied exclusions contain no orchestrator-specific constants in Beads.

This operation does not pick an issue, claim it, or implicitly mint a lease.
Explicit requested fields retain ordinary update behavior. Admission is a gate
on the act, not a promise that the patch leaves the issue ready forever.
RowVersion retains its documented partial coverage; graph and label admission
are not inferred from that token.

## Transaction and capability boundary

Both SQL store roles use the common batch executor. The independent UOW executor
first obtains an optional `domain.ReadyUpdateUseCase` callable backed by an
optional repository admission method; absent support, accessor errors, and nil
callables refuse before any data item. It then runs its own existing domain
update executor, not the common SQL update body. The repository shares only the
transactional admission leaf. Hook and telemetry role decorators forward or
refuse explicitly; the notifying UOW forwards admission and buffers the existing
update notification until commit.

Admission rewrites the existing dependency-coordination cells before observing
the predicates. Relevant graph writers already coordinate there; ordinary
common-SQL and domain label add/remove writers now join those same cells, with
fresh distinct values. This prevents a stale ready snapshot and an unseen
blocking-edge or excluded-label writer from both committing via cell-wise merge.
No new schema, engine lock, driver, retry framework, or consumer fallback is added.
Legacy Force and selective-close behavior are unchanged.

Focused tests use owned embedded storage, including independent transactions in
one native pool and the independent UOW/domain path. These are **not** evidence
for a separate runtime/process, TCP SQL server, HTTP transport, or full-suite
conformance. Those layers need their own executed witnesses before parity can
be claimed.
