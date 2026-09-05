import { Injectable } from '@angular/core';
import { SplitusCurrencyCode } from '@sneat/extension-splitus-contract';

/**
 * A single in-progress "start a split" draft — captured before the user has
 * a space or is even signed in (see StartSplitPageComponent), resumed into
 * NewSplitFormComponent once they are. The canonical journey requirements are
 * maintained in the Backstage SpecScore Splitus features.
 */
export interface IDraftSplit {
  readonly billID: string;
  readonly title: string;
  readonly amount: string;
  readonly currencyCode: SplitusCurrencyCode;
  readonly createdAt: number; // epoch ms
}

export const DRAFT_SPLIT_STORAGE_KEY = 'sneat.splitus.draftSplit';

const MAX_AGE_MS = 24 * 60 * 60 * 1000; // 24h
const CURRENCY_CODES: readonly SplitusCurrencyCode[] = ['EUR', 'GBP', 'USD'];

function isDraftSplit(value: unknown): value is IDraftSplit {
  if (typeof value !== 'object' || value === null) {
    return false;
  }
  const v = value as Record<string, unknown>;
  return (
    typeof v['billID'] === 'string' &&
    v['billID'].length > 0 &&
    typeof v['title'] === 'string' &&
    typeof v['amount'] === 'string' &&
    CURRENCY_CODES.includes(v['currencyCode'] as SplitusCurrencyCode) &&
    typeof v['createdAt'] === 'number'
  );
}

@Injectable({ providedIn: 'root' })
export class DraftSplitStore {
  save(draft: Omit<IDraftSplit, 'createdAt'>): void {
    const full: IDraftSplit = { ...draft, createdAt: Date.now() };
    try {
      localStorage.setItem(DRAFT_SPLIT_STORAGE_KEY, JSON.stringify(full));
    } catch {
      // Storage unavailable (private mode, quota) — fail open, never block
      // navigation over a lost draft.
    }
  }

  read(): IDraftSplit | undefined {
    let raw: string | null;
    try {
      raw = localStorage.getItem(DRAFT_SPLIT_STORAGE_KEY);
    } catch {
      return undefined;
    }
    if (!raw) {
      return undefined;
    }
    let parsed: unknown;
    try {
      parsed = JSON.parse(raw);
    } catch {
      return undefined;
    }
    if (!isDraftSplit(parsed) || Date.now() - parsed.createdAt > MAX_AGE_MS) {
      return undefined;
    }
    return parsed;
  }

  hasPending(): boolean {
    return this.read() !== undefined;
  }

  clear(): void {
    try {
      localStorage.removeItem(DRAFT_SPLIT_STORAGE_KEY);
    } catch {
      // ignore
    }
  }
}
