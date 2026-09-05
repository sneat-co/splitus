import type {
  ISplitusSettlementTarget,
  SplitusSettlementUrlBuilder,
} from '@sneat/extension-splitus-ui';

export function createDebtusSettlementUrlBuilder(
  debtusOrigin: string,
): SplitusSettlementUrlBuilder {
  return (target: ISplitusSettlementTarget): string => {
    const path = [target.spaceType, target.spaceID]
      .map((part) => encodeURIComponent(part))
      .join('/');
    const url = new URL(`/space/${path}/source-obligations`, debtusOrigin);
    url.searchParams.set('sourceNamespace', target.sourceNamespace);
    url.searchParams.set('sourceRecordID', target.sourceRecordID);
    if (target.lineID) {
      url.searchParams.set('lineID', target.lineID);
    }
    return url.toString();
  };
}
