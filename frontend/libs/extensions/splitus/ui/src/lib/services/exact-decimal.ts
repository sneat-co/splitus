import {
  AbstractControl,
  ValidationErrors,
  ValidatorFn,
} from '@angular/forms';

const DECIMAL_PATTERN = /^(?:0|[1-9]\d*)(?:\.(\d{1,2}))?$/;
const ZERO = BigInt('0');
const HUNDRED = BigInt('100');

/** Parses a non-negative decimal string into exact integer hundredths. */
export function parseDecimal(
  raw: string | null | undefined,
): bigint | undefined {
  const value = raw?.trim();
  if (!value) {
    return undefined;
  }
  const match = DECIMAL_PATTERN.exec(value);
  if (!match) {
    return undefined;
  }
  const [whole = '', fraction = ''] = value.split('.');
  return BigInt(whole) * HUNDRED + BigInt(fraction.padEnd(2, '0') || '0');
}

/** Formats exact integer hundredths as a two-decimal wire string. */
export function formatHundredths(value: bigint): string {
  const sign = value < ZERO ? '-' : '';
  const absolute = value < ZERO ? -value : value;
  const whole = absolute / HUNDRED;
  const fraction = (absolute % HUNDRED).toString().padStart(2, '0');
  return `${sign}${whole.toString()}.${fraction}`;
}

/** Formats basis points as a trimmed percent value. */
export function formatPercentValue(value: bigint): string {
  const formatted = formatHundredths(value);
  if (formatted.endsWith('.00')) {
    return formatted.slice(0, -3);
  }
  return formatted.endsWith('0') ? formatted.slice(0, -1) : formatted;
}

export const positiveExactDecimalValidator: ValidatorFn = (
  control: AbstractControl<string | null>,
): ValidationErrors | null => {
  const value = parseDecimal(control.value);
  return value !== undefined && value > ZERO ? null : { exactDecimal: true };
};
