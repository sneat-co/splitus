# Splitus backend

This module owns Splitus bill allocation revisions and durable Debtus posting
intents. Debtus remains the sole financial ledger through the injected
`contract4debtus.SourceObligations` port.

Application commands use integer minor units internally. A future browser API
must define money as exact decimal or minor-unit **strings**; it must not expose
the Go `int64` contract as JSON numbers because JavaScript cannot represent the
full integer range exactly.

The host must reserve Core authority from the authenticated user context and
inject the transaction-bound `app4splitus.CoreAuthorizer`. Every reservation is
bound to the exact action payload and, for a designated editor, the current
household grant revision. Reads and writes recheck current membership and the
Splitus module marker in the transaction that accesses Splitus records.

The recovered legacy bot application surface still needs callback bill load
and Space assignment, currency/share/split-mode changes, join, create,
delete/restore, household settings, member addition, and delayed user/group
projections. Those commands must be rebuilt on immutable Splitus revisions and
the `app4splitus.Application` port. The old balance aggregation and
`Settle2members` path are not migration sources because Debtus is the only
financial ledger. Legacy backfill, public contract DTOs, web API, bot cutover,
and host wiring remain separate extraction slices.
