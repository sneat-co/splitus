import {
  IContactWithBrief,
  RoleSpaceMember,
} from '@sneat/extension-contactus-contract';
import { BehaviorSubject, of, Subject, throwError } from 'rxjs';
import {
  selectSpaceMembers,
  SpaceMembersLoadState,
  watchSpaceMembers,
} from './splitus-housemates-page.component';

describe('selectSpaceMembers', () => {
  it('keeps only contacts carrying the canonical member role', () => {
    const contacts: IContactWithBrief[] = [
      { id: 'member', brief: { type: 'person', roles: [RoleSpaceMember] } },
      { id: 'supplier', brief: { type: 'company', roles: ['supplier'] } },
      { id: 'unclassified', brief: { type: 'person' } },
    ];

    expect(selectSpaceMembers(contacts).map((contact) => contact.id)).toEqual([
      'member',
    ]);
  });
});

describe('watchSpaceMembers', () => {
  it('clears stale members and recovers after a Space-specific error', () => {
    const spaceIDs = new Subject<string>();
    const firstSpace = new BehaviorSubject<readonly IContactWithBrief[]>([
      {
        id: 'first-member',
        brief: { type: 'person', roles: [RoleSpaceMember] },
      },
    ]);
    const secondSpace = new Subject<readonly IContactWithBrief[]>();
    const states: SpaceMembersLoadState[] = [];
    const latestState = (): SpaceMembersLoadState | undefined =>
      states[states.length - 1];

    watchSpaceMembers(spaceIDs, (spaceID) =>
      spaceID === 'first' ? firstSpace : secondSpace,
    ).subscribe((state) => states.push(state));

    spaceIDs.next('first');
    expect(latestState()?.members?.map(({ id }) => id)).toEqual([
      'first-member',
    ]);

    spaceIDs.next('second');
    expect(latestState()).toEqual({});
    secondSpace.error(new Error('Space access denied'));
    expect(latestState()).toEqual({ error: 'Space access denied' });

    spaceIDs.next('first');
    expect(latestState()?.members?.map(({ id }) => id)).toEqual([
      'first-member',
    ]);
  });

  it('returns an empty list without loading when there is no active Space', () => {
    const spaceIDs = new Subject<string | undefined>();
    const watchContactBriefs = vi.fn();
    const states: SpaceMembersLoadState[] = [];

    watchSpaceMembers(spaceIDs, watchContactBriefs).subscribe((state) =>
      states.push(state),
    );
    spaceIDs.next(undefined);

    expect(states).toEqual([{}, { members: [] }]);
    expect(watchContactBriefs).not.toHaveBeenCalled();
  });

  it('uses a safe message for non-Error load failures', () => {
    const states: SpaceMembersLoadState[] = [];

    watchSpaceMembers(of('home'), () =>
      throwError(() => 'permission-denied'),
    ).subscribe((state) => states.push(state));

    expect(states).toEqual([{}, { error: 'We could not load the members.' }]);
  });
});
