import { Route } from '@angular/router';
import { membersRoutes } from '@sneat/extension-contactus';
import { spacePagesRoutes } from '@sneat/extension-splitus-ui';
import { SpaceComponentBaseParams } from '@sneat/space-components';
import { SplitusSpaceMenuComponent } from './splitus-space-menu.component';

// Thin, splitus-only space shell. It provides SpaceComponentBaseParams (which
// resolves the active space from the :spaceType/:spaceID route params) to all
// children, then mounts ONLY the splitus routes — unlike sneat-app's
// @sneat/space-pages, which bundles every extension. This keeps splitus.app
// decoupled while reusing the published @sneat/space-components context wiring.
export const splitusSpaceRoutes: Route[] = [
  {
    path: '',
    providers: [SpaceComponentBaseParams],
    children: [
      {
        path: '',
        component: SplitusSpaceMenuComponent,
        outlet: 'menu',
      },
      {
        path: '',
        pathMatch: 'full',
        redirectTo: 'bills',
      },
      {
        path: 'members',
        data: { title: 'Members' },
        loadComponent: () =>
          import('./splitus-housemates-page.component').then(
            (m) => m.SplitusHousematesPageComponent,
          ),
      },
      ...membersRoutes.filter((route) => route.path !== 'members'),
      {
        path: 'invite/member',
        data: { title: 'Invite member' },
        loadComponent: () =>
          import('@sneat/extension-contactus-ui').then(
            (m) => m.InviteMemberPageComponent,
          ),
      },
      ...spacePagesRoutes,
    ],
  },
];
