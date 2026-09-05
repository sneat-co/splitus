import { createDebtusSettlementUrlBuilder } from './debtus-settlement-url';

describe('debtusSettlementUrl', () => {
  it('encodes every Space-scoped path and query segment', () => {
    const debtusSettlementUrl = createDebtusSettlementUrlBuilder(
      'https://debtus.example',
    );
    expect(
      debtusSettlementUrl({
        spaceType: 'family/shared',
        spaceID: 'space 1',
        route: 'debtus.source-obligations',
        sourceNamespace: 'splitus',
        sourceRecordID: 'bill/1',
        lineID: 'line/1',
      }),
    ).toBe(
      'https://debtus.example/space/family%2Fshared/space%201/source-obligations?sourceNamespace=splitus&sourceRecordID=bill%2F1&lineID=line%2F1',
    );
  });
});
