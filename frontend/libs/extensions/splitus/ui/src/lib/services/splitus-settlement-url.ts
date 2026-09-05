import { InjectionToken } from '@angular/core';
import { ISplitusDebtusSettlementTargetV1 } from '@sneat/extension-splitus-contract';

export interface ISplitusSettlementTarget
  extends ISplitusDebtusSettlementTargetV1 {
  readonly spaceType: string;
}

/** App-owned cross-product navigation boundary for settling a split share. */
export type SplitusSettlementUrlBuilder = (
  target: ISplitusSettlementTarget,
) => string | undefined;

export const SPLITUS_SETTLEMENT_URL_BUILDER =
  new InjectionToken<SplitusSettlementUrlBuilder>(
    'SPLITUS_SETTLEMENT_URL_BUILDER',
  );
