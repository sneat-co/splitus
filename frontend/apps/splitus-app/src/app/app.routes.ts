import { Route } from '@angular/router';
import { sneatAuthGuard } from '@sneat/auth-core';
import {
  legacyStartSplitRoute,
  SPLITUS_START_CONTINUATION_URL,
  startBillRoute,
} from '@sneat/extension-splitus-ui';

const splitusStartBillRoute: Route = {
  ...startBillRoute,
  providers: [
    ...(startBillRoute.providers ?? []),
    {
      provide: SPLITUS_START_CONTINUATION_URL,
      useValue: '/login',
    },
  ],
};

export const appRoutes: Route[] = [
  // Unguarded: lets a first-time visitor start a bill before signing in.
  // This host's root is also guest-visible, so Continue must target the login
  // page explicitly instead of relying on a root auth guard to redirect it.
  splitusStartBillRoute,
  legacyStartSplitRoute,
  {
    // Invite details must be visible before auth; the page asks the invitee to
    // sign up or sign in only when they accept the invitation.
    path: 'join/:spaceType',
    loadComponent: () =>
      import('@sneat/extension-contactus-ui').then(
        (m) => m.JoinSpacePageComponent,
      ),
  },
  {
    // Guest-visible landing: the shared Spaces card accepts a name before
    // authentication and asks for sign-in only when Create is selected.
    path: '',
    pathMatch: 'full',
    loadComponent: () =>
      import('./home/splitus-home-page.component').then(
        (m) => m.SplitusHomePageComponent,
      ),
  },
  {
    // Space-scoped routes host the Splitus pages, mirroring Sneat.app's
    // space/:spaceType/:spaceID mount point.
    path: 'space/:spaceType/:spaceID',
    loadChildren: () =>
      import('./space/splitus-space.routes').then((m) => m.splitusSpaceRoutes),
  },
  {
    // sneat-auth-menu-item navigates here on sign-out; mirror sneat-app and
    // redirect to the login page (where the sign-in form is shown).
    path: 'signed-out',
    pathMatch: 'full',
    redirectTo: 'login',
  },
  {
    // User profile (linked auth accounts, country). Linked from the side menu's
    // sneat-auth-menu-item "signed in as" row. Authentication remains required.
    path: 'my',
    loadComponent: () =>
      import('./my/my-profile-page.component').then(
        (m) => m.MyProfilePageComponent,
      ),
    canActivate: [sneatAuthGuard],
    data: { title: 'My profile' },
  },
];
