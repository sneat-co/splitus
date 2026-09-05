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

`app4splitus.BotApplication` is the module-owned boundary for bot delivery. It
owns space-scoped draft/create/edit, participants/join, currency, shares and
split mode, finalize/post, delete/restore, callback lookup and group assignment,
space members/settings, settlement, inline, and chat operations. Its read
models contain no Telegram, bots-fw, Debtus DAL, or record-wrapper types. Every
command carries an authenticated actor and authorization runs before the
writer gate or persistence port.

`app4splitus.DalgoBotBillStore` persists that interaction state through DALgo under
`/spaces/{spaceID}/ext/splitus/botBillWorkflows`. These records are editable
drafts and bot read projections. Finalization promotes the workflow through
`BillProviderFinalizedBillPoster` into the canonical `bills`,
`allocationRevisions`, and `postingIntents` aggregate used by Splitus.app.
The workflow then keeps only the result needed to render callbacks and replay
commands. It is not a second financial ledger.

Retained `/api4debtus/bill-*` and `/api4splitus/*` routes are registered by
`api4splitus.CompatibilityHandlers`. They decode the old wire shape and call
`app4splitus.CompatibilityForwarder`, which uses the same `BotApplication`
lifecycle as current callers. The aliases contain no persistence or settlement
implementation.

There are no legacy production Splitus records to migrate. Production uses a
direct code cutover: the host removes the Debtus-owned Splitus runtime and wires
the Splitus-owned services to its existing DALgo database handle. Splitus does
not create a native Firestore client or maintain a dual-writer mode.

The parked legacy inventory leaves several product behaviors undefined. The
Telegram finalize callback rendered a confirmation but did not perform the
status transition; the new port therefore keeps `FinalizeBill` and
`PostFinalizedBill` explicit. `/settle`, group settlement selection, and inline
group join returned “not implemented”; the new ports delegate an explicit
counterparty/currency/amount settlement to Debtus and require a trusted Space
before inline creation, but do not invent selection or defaulting rules. The
old inline path created records with an empty Space ID; consumers must now
resolve the actor's authorized Space before calling it. The legacy create-split
HTTP endpoint defined equal, exact-amount, and percentage modes but no weighted
share wire contract, so the compatibility forwarder rejects weighted shares
until that behavior is specified.
