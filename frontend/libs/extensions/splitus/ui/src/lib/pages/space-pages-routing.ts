import { Route } from '@angular/router';

// Splitus bill routes, mounted under space/:spaceType/:spaceID.
export const spacePagesRoutes: Route[] = [
  {
    path: 'bills',
    data: { title: 'Bills' },
    loadComponent: () =>
      import('./splitus-home/splitus-home-page.component').then(
        (m) => m.SplitusHomePageComponent,
      ),
  },
  {
    path: 'new-bill',
    data: { title: 'New bill' },
    loadComponent: () =>
      import('./new-split/new-split-page.component').then(
        (m) => m.NewSplitPageComponent,
      ),
  },
  {
    path: 'bill/:billID',
    data: { title: 'Bill' },
    loadComponent: () =>
      import('./split-details/split-details-page.component').then(
        (m) => m.SplitDetailsPageComponent,
      ),
  },
  { path: 'splits', pathMatch: 'full', redirectTo: 'bills' },
  { path: 'new-split', pathMatch: 'full', redirectTo: 'new-bill' },
  { path: 'split/:billID', redirectTo: 'bill/:billID' },
];
