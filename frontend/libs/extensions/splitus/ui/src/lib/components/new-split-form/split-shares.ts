import {
  formatHundredths,
  formatPercentValue,
  parseDecimal,
} from '../../services/exact-decimal';

export type SplitMode = 'equally' | 'exact-amount' | 'percentage';

export {
  formatHundredths,
  formatPercentValue,
  parseDecimal,
} from '../../services/exact-decimal';

// Pure client-side share reconciliation for the create-split form.
// All arithmetic is done in integer hundredths (cents for amounts, basis
// points for percentages) so "0.10 + 0.20 == 0.30" holds exactly — the same
// fixed-point discipline the backend applies (decimal.Decimal64p2).

export interface IShareReconciliation {
  readonly ok: boolean;
  /** Explanatory, user-facing message when `ok` is false. */
  readonly error?: string;
}

/**
 * Live reconciliation of custom shares against the expense total.
 *
 * - `equally`: always ok — there are no share inputs; the client calculates
 *   exact allocations before submitting the bill.
 * - `exact-amount`: every share must be entered and sum exactly to the total.
 * - `percentage`: every percentage must be entered and sum exactly to 100%.
 *
 * @param totalHundredths the expense total in hundredths (cents), if entered.
 * @param shares raw share inputs, one per participant (payer included).
 */
export function reconcileShares(
  mode: SplitMode,
  totalHundredths: bigint | undefined,
  shares: readonly (string | null | undefined)[],
): IShareReconciliation {
  if (mode === 'equally') {
    return { ok: true };
  }

  const parsed = shares.map(parseDecimal);
  if (parsed.some((v) => v === undefined)) {
    return {
      ok: false,
      error:
        mode === 'percentage'
          ? 'Enter a percentage for every participant.'
          : 'Enter a share for every participant.',
    };
  }
  const entered = (parsed as bigint[]).reduce(
    (sum, value) => sum + value,
    BigInt('0'),
  );

  if (mode === 'percentage') {
    if (entered === BigInt('10000')) {
      return { ok: true };
    }
    return {
      ok: false,
      error: `Percentages sum to ${formatPercentValue(entered)}% — they must sum to exactly 100%.`,
    };
  }

  // exact-amount
  if (totalHundredths === undefined) {
    return { ok: false, error: 'Enter the expense total first.' };
  }
  if (entered === totalHundredths) {
    return { ok: true };
  }
  const delta: bigint = entered - totalHundredths;
  const direction =
    delta < BigInt('0')
      ? `${formatHundredths(-delta)} short of`
      : `${formatHundredths(delta)} over`;
  return {
    ok: false,
    error: `Shares sum to ${formatHundredths(entered)} — ${direction} the ${formatHundredths(totalHundredths)} total.`,
  };
}
