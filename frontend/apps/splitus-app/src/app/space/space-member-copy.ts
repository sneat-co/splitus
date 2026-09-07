import { ISpaceContext } from '@sneat/space-models';

export interface SpaceMemberCopy {
  readonly title: 'Housemates' | 'Members';
  readonly inviteAction: 'Invite housemate' | 'Invite member';
}

export function spaceMemberCopy(space?: ISpaceContext): SpaceMemberCopy {
  const groupKind = space?.dbo ? space.dbo.groupKind : space?.brief?.groupKind;
  return groupKind === 'housemates'
    ? { title: 'Housemates', inviteAction: 'Invite housemate' }
    : { title: 'Members', inviteAction: 'Invite member' };
}
