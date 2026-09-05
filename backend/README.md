# Splitus backend

This module owns Splitus bill allocation revisions and durable Debtus posting
intents. Debtus remains the sole financial ledger through the injected
`contract4debtus.SourceObligations` port.

Application commands use integer minor units internally. A future browser API
must define money as exact decimal or minor-unit **strings**; it must not expose
the Go `int64` contract as JSON numbers because JavaScript cannot represent the
full integer range exactly.

The host must inject a transaction-bound `app4splitus.Authorizer` that binds the
verified recorder to current Space membership and module access. This module
fails construction without that port. The editor-grant adapter, legacy
backfill, web API, bot cutover, and host wiring are separate extraction slices.
