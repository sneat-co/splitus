import { BehaviorSubject, EMPTY, Subject, catchError, of } from 'rxjs';
import { refreshWhileVisible } from './visible-refresh';

describe('visible bill refresh', () => {
  beforeEach(() => vi.useFakeTimers());
  afterEach(() => vi.useRealTimers());

  it('loads immediately, refreshes visible pages, and stops after teardown', () => {
    const visible = new BehaviorSubject(true);
    const load = vi.fn(() => of('bill'));
    const subscription = refreshWhileVisible(visible, load).subscribe();
    vi.advanceTimersByTime(0);
    expect(load).toHaveBeenCalledTimes(1);
    vi.advanceTimersByTime(10000);
    expect(load).toHaveBeenCalledTimes(3);
    subscription.unsubscribe();
    vi.advanceTimersByTime(10000);
    expect(load).toHaveBeenCalledTimes(3);
  });

  it('pauses hidden/cached pages and refreshes immediately on return', () => {
    const visible = new BehaviorSubject(false);
    const load = vi.fn(() => of('bill'));
    const subscription = refreshWhileVisible(visible, load).subscribe();
    vi.advanceTimersByTime(10000);
    expect(load).not.toHaveBeenCalled();
    visible.next(true);
    vi.advanceTimersByTime(0);
    expect(load).toHaveBeenCalledTimes(1);
    visible.next(true);
    vi.advanceTimersByTime(0);
    expect(load).toHaveBeenCalledTimes(1);
    visible.next(false);
    vi.advanceTimersByTime(10000);
    expect(load).toHaveBeenCalledTimes(1);
    visible.next(true);
    vi.advanceTimersByTime(0);
    expect(load).toHaveBeenCalledTimes(2);
    subscription.unsubscribe();
  });

  it('does not overlap slow requests and cancels them when hidden', () => {
    const visible = new BehaviorSubject(true);
    const response = new Subject<string>();
    const load = vi.fn(() => response);
    const subscription = refreshWhileVisible(visible, load).subscribe();
    vi.advanceTimersByTime(15000);
    expect(load).toHaveBeenCalledTimes(1);
    expect(response.observed).toBe(true);
    visible.next(false);
    expect(response.observed).toBe(false);
    subscription.unsubscribe();
  });

  it('continues after a handled transient read failure', () => {
    const visible = new BehaviorSubject(true);
    const firstResponse = new Subject<string>();
    const received: string[] = [];
    const load = vi
      .fn()
      .mockReturnValueOnce(firstResponse.pipe(catchError(() => EMPTY)))
      .mockReturnValue(of('updated bill'));
    const subscription = refreshWhileVisible(visible, load).subscribe((value) =>
      received.push(value as string),
    );
    vi.advanceTimersByTime(0);
    firstResponse.error(new Error('offline'));
    vi.advanceTimersByTime(5000);
    expect(received).toEqual(['updated bill']);
    subscription.unsubscribe();
  });
});
