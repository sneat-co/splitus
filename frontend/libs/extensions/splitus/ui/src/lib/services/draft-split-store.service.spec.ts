import { TestBed } from '@angular/core/testing';
import {
  DRAFT_SPLIT_STORAGE_KEY,
  DraftSplitStore,
} from './draft-split-store.service';

describe('DraftSplitStore', () => {
  let store: DraftSplitStore;

  beforeEach(() => {
    localStorage.clear();
    TestBed.configureTestingModule({});
    store = TestBed.inject(DraftSplitStore);
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  it('returns undefined when nothing is stored', () => {
    expect(store.read()).toBeUndefined();
    expect(store.hasPending()).toBe(false);
  });

  it('saves and reads back a draft', () => {
    store.save({
      billID: 'bill-dinner',
      title: 'Dinner',
      amount: '42.00',
      currencyCode: 'EUR',
    });
    const draft = store.read();
    expect(draft?.billID).toBe('bill-dinner');
    expect(draft?.title).toBe('Dinner');
    expect(draft?.amount).toBe('42.00');
    expect(draft?.currencyCode).toBe('EUR');
    expect(store.hasPending()).toBe(true);
  });

  it('clears the draft', () => {
    store.save({
      billID: 'bill-dinner',
      title: 'Dinner',
      amount: '42.00',
      currencyCode: 'EUR',
    });
    store.clear();
    expect(store.read()).toBeUndefined();
    expect(store.hasPending()).toBe(false);
  });

  it('discards a draft older than 24h', () => {
    vi.useFakeTimers();
    vi.setSystemTime(new Date('2026-01-01T00:00:00Z'));
    store.save({
      billID: 'bill-dinner',
      title: 'Dinner',
      amount: '42.00',
      currencyCode: 'EUR',
    });
    vi.setSystemTime(new Date('2026-01-02T00:00:01Z')); // 24h + 1s later
    expect(store.read()).toBeUndefined();
  });

  it('keeps a draft that is just under 24h old', () => {
    vi.useFakeTimers();
    vi.setSystemTime(new Date('2026-01-01T00:00:00Z'));
    store.save({
      billID: 'bill-dinner',
      title: 'Dinner',
      amount: '42.00',
      currencyCode: 'EUR',
    });
    vi.setSystemTime(new Date('2026-01-01T23:59:59Z'));
    expect(store.read()).toBeDefined();
  });

  it('treats corrupt JSON as no draft', () => {
    localStorage.setItem(DRAFT_SPLIT_STORAGE_KEY, '{not json');
    expect(store.read()).toBeUndefined();
  });

  it('treats a malformed object as no draft', () => {
    localStorage.setItem(
      DRAFT_SPLIT_STORAGE_KEY,
      JSON.stringify({ foo: 'bar' }),
    );
    expect(store.read()).toBeUndefined();
  });

  it('rejects a draft with an unsupported currency', () => {
    localStorage.setItem(
      DRAFT_SPLIT_STORAGE_KEY,
      JSON.stringify({
        billID: 'bill-dinner',
        title: 'Dinner',
        amount: '42.00',
        currencyCode: 'BTC',
        createdAt: Date.now(),
      }),
    );
    expect(store.read()).toBeUndefined();
  });
});
