import { InjectionToken } from '@angular/core';

/** URL opened after an unauthenticated bill draft is saved. */
export const SPLITUS_START_CONTINUATION_URL = new InjectionToken<string>(
  'SPLITUS_START_CONTINUATION_URL',
);
