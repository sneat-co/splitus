# Splitus frontend

This Nx workspace contains the standalone Splitus.app frontend and the reusable
Splitus runtime and UI libraries. It reads real Space and Contactus records and
creates bills through the Splitus HTTPS API.

The app journey is:

```text
/start-bill (no account required)
  -> submit draft
  -> /login
  -> authenticated Space list
  -> create a housemates group Space
  -> invite a housemate and copy the real join link
  -> a second account signs up through the join page and accepts
  -> both accounts see the linked housemate
  -> space/group/:id/new-bill
  -> choose the joined housemate and record the utility bill
  -> space/group/:id/bill/:billID
  -> reload fetches the persisted bill by :billID
  -> both accounts see the persisted bill and its details
```

Legacy split-named URLs redirect to the corresponding bill URLs while existing
links are migrated.

## End-to-end checks

`splitus-app-e2e` keeps the inherited unauthenticated route checks as smoke
only. They prove that the shell boots and routes do not throw; they do not
prove persisted Splitus behavior.

`authenticated-journey.spec.ts` describes the real persisted journey and is
disabled unless all of these variables are supplied:

- `SPLITUS_E2E_LIVE=1`
- `SPLITUS_E2E_EMAIL`
- `SPLITUS_E2E_PASSWORD`
- `SPLITUS_E2E_INVITEE_EMAIL`
- `SPLITUS_E2E_INVITEE_PASSWORD`

The owner account must already exist; the invitee email must be unused. The test
creates its own real housemates Space, invite, invitee account, membership, and
utility bill through the application. It verifies the bill's Debtus settlement
target, reloads it from the backend, and checks that both accounts can find the
same persisted bill. It does not intercept requests, seed records, or use UI
fixtures. Run it only when the app and real API are composed. For a deployed
app, also set `BASE_URL` and `E2E_SKIP_WEBSERVER=1`.
