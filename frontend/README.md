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
  -> choose an existing housemates group Space
  -> space/group/:id/new-bill
  -> choose real Contactus people and record the utility bill
  -> space/group/:id/bill/:billID
  -> reload fetches the persisted bill by :billID
  -> space/group/:id/bills lists the persisted bill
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
- `SPLITUS_E2E_HOUSEMATES_SPACE_TITLE`
- `SPLITUS_E2E_CONTACT_1_TITLE`
- `SPLITUS_E2E_CONTACT_2_TITLE`

The account and housemates group Space must already exist. The authenticated
user must be linked to a Contactus person in that Space, and the Space must
contain both named real contacts. The test creates a real utility bill through
the application, verifies its Debtus settlement target, reloads it from the
backend, and finds it in the real bill list. It does not intercept requests,
seed records, or use UI fixtures. Run it only when the app and real API are
composed. For a deployed app, also set `BASE_URL` and
`E2E_SKIP_WEBSERVER=1`.
