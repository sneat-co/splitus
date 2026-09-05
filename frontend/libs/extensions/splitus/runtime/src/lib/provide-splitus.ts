import { Provider } from '@angular/core';
import { SPLITUS_BILL_SERVICE_V1 } from '@sneat/extension-splitus-contract';
import { SplitusService } from './services';

// Registers the concrete SplitusService and binds it to the public bill contract
// token. Wired in at app
// bootstrap (consumers do not import this factory directly).
export function provideSplitus(): Provider[] {
  return [
    SplitusService,
    { provide: SPLITUS_BILL_SERVICE_V1, useExisting: SplitusService },
  ];
}
