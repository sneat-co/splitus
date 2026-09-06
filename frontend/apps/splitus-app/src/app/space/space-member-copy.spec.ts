import { ISpaceContext } from '@sneat/space-models';
import { spaceMemberCopy } from './space-member-copy';

describe('spaceMemberCopy', () => {
  it('uses housemates wording for a housemates group', () => {
    const space = {
      id: 'home',
      type: 'group',
      brief: { title: 'Our home', type: 'group', groupKind: 'housemates' },
    } satisfies ISpaceContext;

    expect(spaceMemberCopy(space)).toEqual({
      title: 'Housemates',
      inviteAction: 'Invite housemate',
    });
  });

  it('prefers authoritative dbo metadata over the cached brief', () => {
    const space = {
      id: 'friends',
      type: 'group',
      brief: { title: 'Friends', type: 'group', groupKind: 'housemates' },
      dbo: {
        title: 'Friends',
        type: 'group',
        groupKind: 'friends',
        countryID: 'IE',
        userIDs: [],
        metrics: [],
      },
    } satisfies ISpaceContext;

    expect(spaceMemberCopy(space)).toEqual({
      title: 'Members',
      inviteAction: 'Invite member',
    });
  });

  it('does not reuse cached housemates wording when the dbo has no group kind', () => {
    const space = {
      id: 'general',
      type: 'group',
      brief: { title: 'General', type: 'group', groupKind: 'housemates' },
      dbo: {
        title: 'General',
        type: 'group',
        countryID: 'IE',
        userIDs: [],
        metrics: [],
      },
    } satisfies ISpaceContext;

    expect(spaceMemberCopy(space)).toEqual({
      title: 'Members',
      inviteAction: 'Invite member',
    });
  });

  it('uses generic wording when group metadata is absent', () => {
    expect(spaceMemberCopy()).toEqual({
      title: 'Members',
      inviteAction: 'Invite member',
    });
  });
});
