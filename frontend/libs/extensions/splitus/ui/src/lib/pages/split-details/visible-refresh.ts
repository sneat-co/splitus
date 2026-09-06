import {
  EMPTY,
  Observable,
  distinctUntilChanged,
  exhaustMap,
  switchMap,
  timer,
} from 'rxjs';

/** Refresh immediately on visibility, then without overlapping slow requests. */
export function refreshWhileVisible<T>(
  visible: Observable<boolean>,
  load: () => Observable<T>,
  intervalMs = 5000,
): Observable<T> {
  return visible.pipe(
    distinctUntilChanged(),
    switchMap((active) =>
      active ? timer(0, intervalMs).pipe(exhaustMap(load)) : EMPTY,
    ),
  );
}
