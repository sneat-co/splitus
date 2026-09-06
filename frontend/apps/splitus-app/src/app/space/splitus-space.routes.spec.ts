import { membersRoutes } from '@sneat/extension-contactus';
import { spacePagesRoutes } from '@sneat/extension-splitus-ui';
import { SplitusSpaceMenuComponent } from './splitus-space-menu.component';
import { splitusSpaceRoutes } from './splitus-space.routes';

describe('splitusSpaceRoutes', () => {
  const children = splitusSpaceRoutes[0]?.children ?? [];

  it('uses the honest Splitus menu and defaults to bills', () => {
    expect(children.find((route) => route.outlet === 'menu')?.component).toBe(
      SplitusSpaceMenuComponent,
    );
    expect(children.find((route) => route.redirectTo)?.redirectTo).toBe(
      'bills',
    );
  });

  it('mounts published member and bill journeys', () => {
    for (const route of [
      ...membersRoutes.filter((route) => route.path !== 'members'),
      ...spacePagesRoutes,
    ]) {
      expect(children).toContain(route);
    }
    expect(
      typeof children.find((route) => route.path === 'members')?.loadComponent,
    ).toBe('function');
    const invite = children.find((route) => route.path === 'invite/member');
    expect(invite?.data?.['title']).toBe('Invite member');
    expect(typeof invite?.loadComponent).toBe('function');
  });
});
