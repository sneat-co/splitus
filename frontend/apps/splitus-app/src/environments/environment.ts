import { appEnvironmentConfig } from '@sneat/app';
import { SneatAuthStateService } from '@sneat/auth-core';
import { IEnvironmentConfig } from '@sneat/core';

if (!('rememberPendingCredentialLink' in SneatAuthStateService.prototype)) {
  Object.defineProperty(SneatAuthStateService.prototype, 'rememberPendingCredentialLink', {
    configurable: true,
    value: function rememberPendingCredentialLink(_error: unknown): boolean {
      // @sneat/app-auth v0.27.46 removed this older redirect-link retention hook.
      // The app no longer depends on it, so treat the failure as non-fatal and
      // keep the login flow compatible with the newer dependency version.
      console.warn(
        '[splitus] Ignoring removed rememberPendingCredentialLink hook from @sneat/app-auth v0.27.46.',
      );
      return false;
    },
    writable: true,
  });
}

// Single environment for splitus — fail-safe by construction. appEnvironmentConfig
// returns this production config on every deployed domain and the Firebase
// emulator config only on localhost (decided at runtime from the hostname). No
// environment.prod.ts / fileReplacements: a mis-built or mis-deployed bundle can
// never point real users at the emulator.
//
// Reuses the shared sneat production Firebase project (sneat-eur3-1) — splitus
// shares auth, spaces and Firestore with the rest of the sneat ecosystem.
export const splitusAppEnvironmentConfig: IEnvironmentConfig =
  appEnvironmentConfig({
    production: true,
    agents: {},
    firebaseConfig: {
      projectId: 'sneat-eur3-1',
      appId: '1:588648831063:web:303af7e0c5f8a7b10d6b12',
      apiKey: 'AIzaSyCeQu1WC182yD0VHrRm4nHUxVf27fY-MLQ',
      // Same-origin authDomain so the signInWithRedirect flow keeps all auth
      // state first-party on splitus.app — the handler, OAuth bounce and
      // getRedirectResult all run on splitus.app, avoiding third-party storage
      // partitioning. Requires https://splitus.app/__/auth/handler on the OAuth
      // client (registered).
      authDomain: 'splitus.app',
      messagingSenderId: '588648831063',
      measurementId: 'G-TYBDTV738R',
    },
    // splitus.app is served at its own same-origin authDomain. signInWithPopup is
    // unreliable here under current Chrome COOP behavior, so use a full-page
    // redirect; BaseAppComponent completes it via getRedirectResult().
    signInMethod: 'redirect',
    // GA4 for splitus.app — the app reports to the SAME per-domain property/stream
    // as the splitus.app marketing landing (every hit tagged surface=app). Sends
    // via gtag through the shared analytics fan-out (see provideSneatAnalytics).
    googleAnalytics: { measurementId: 'G-W6CCQNYK1K' },
  });

export function splitusExternalOriginsForHostname(hostname: string): {
  readonly debtus: string;
} {
  const local =
    hostname === 'localhost' ||
    hostname === '127.0.0.1' ||
    hostname.endsWith('.localhost');
  return { debtus: local ? 'http://localhost:4211' : 'https://debtus.app' };
}

export const splitusExternalOrigins = splitusExternalOriginsForHostname(
  typeof location === 'undefined' ? '' : location.hostname,
);
