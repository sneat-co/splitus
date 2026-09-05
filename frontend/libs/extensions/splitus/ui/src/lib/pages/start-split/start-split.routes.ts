import { Route } from '@angular/router';

// Unguarded entry point for a first-time visitor to start a bill before
// signing in. Deliberately NOT space-scoped — kept separate from
// spacePagesRoutes, which mounts under space/:spaceType/:spaceID.
export const startBillRoute: Route = {
  path: 'start-bill',
  data: { title: 'Split a bill' },
  loadComponent: () =>
    import('./start-split-page.component').then(
      (m) => m.StartSplitPageComponent,
    ),
};

export const legacyStartSplitRoute: Route = {
  path: 'start-split',
  pathMatch: 'full',
  redirectTo: 'start-bill',
};
