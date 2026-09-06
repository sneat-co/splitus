// Main entry point for splitus.app
import { bootstrapApplication } from '@angular/platform-browser';
import { provideRouter } from '@angular/router';
import {
  getStandardSneatProviders,
  provideAppInfo,
  provideRolesByType,
} from '@sneat/app';
import { authRoutes } from '@sneat/auth-ui';
import { provideContactus } from '@sneat/extension-contactus';
import { provideCalendarius } from '@sneat/extension-calendarius';
import { provideContactusMemberListActions } from '@sneat/extension-contactus-ui';
import { provideSplitus } from '@sneat/extension-splitus';
import { SPLITUS_SETTLEMENT_URL_BUILDER } from '@sneat/extension-splitus-ui';
import { RandomIdService } from '@sneat/random';
import { SpaceService } from '@sneat/space-services';
import { App } from './app/app';
import { appRoutes } from './app/app.routes';
import { createDebtusSettlementUrlBuilder } from './app/debtus-settlement-url';
import {
  splitusAppEnvironmentConfig,
  splitusExternalOrigins,
} from './environments/environment';
import { registerIonicons } from './register-ionicons';

bootstrapApplication(App, {
  providers: [
    ...getStandardSneatProviders(splitusAppEnvironmentConfig),
    RandomIdService,
    SpaceService,
    // Bind the Splitus bill contract token to its concrete
    // implementation. The app is the composition root and may wire runtime.
    ...provideSplitus(),
    ...provideCalendarius(),
    // The create-split participant picker sources the space's contactus
    // people (CONTACTUS_SPACE_SERVICE), so the contactus services must be
    // wired at the composition root (same as debtus-app).
    ...provideContactus(),
    provideContactusMemberListActions({
      legacyInvite: false,
      schedule: false,
    }),
    {
      provide: SPLITUS_SETTLEMENT_URL_BUILDER,
      useValue: createDebtusSettlementUrlBuilder(splitusExternalOrigins.debtus),
    },
    provideAppInfo({ appId: 'splitus', appTitle: 'Splitus.app' }),
    provideRouter([...appRoutes, ...authRoutes]),
    provideRolesByType(undefined),
  ],
}).catch((err) => console.error(err));

registerIonicons();
