import { Component, inject, signal } from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import {
  IonBackButton,
  IonBadge,
  IonButton,
  IonButtons,
  IonCard,
  IonCardContent,
  IonContent,
  IonHeader,
  IonIcon,
  IonItem,
  IonLabel,
  IonList,
  IonNote,
  IonSpinner,
  IonToolbar,
} from '@ionic/angular';
import {
  ISplitusBillListItemV1,
  SPLITUS_BILL_CONTRACT_VERSION,
  SPLITUS_BILL_SERVICE_V1,
} from '@sneat/extension-splitus-contract';
import {
  SpaceComponentBaseParams,
  SpacePageTitleComponent,
  SpacePageBaseComponent,
} from '@sneat/space-components';
import { SpaceServiceModule } from '@sneat/space-services';
import { ClassName } from '@sneat/ui';
import { EMPTY, switchMap } from 'rxjs';
import { DraftSplitStore } from '../../services/draft-split-store.service';
import { statusColor } from '../split-status-view';

// Bills home for the current Space. Every row comes from the Splitus backend;
// an empty response is rendered as an honest empty state.
@Component({
  selector: 'sneat-splitus-home-page',
  templateUrl: './splitus-home-page.component.html',
  imports: [
    SpacePageTitleComponent,
    SpaceServiceModule,
    IonHeader,
    IonToolbar,
    IonButtons,
    IonBackButton,
    IonContent,
    IonCard,
    IonCardContent,
    IonButton,
    IonIcon,
    IonList,
    IonItem,
    IonLabel,
    IonNote,
    IonBadge,
    IonSpinner,
  ],
  providers: [
    {
      provide: ClassName,
      useValue: 'SplitusHomePageComponent',
    },
    SpaceComponentBaseParams,
  ],
})
export class SplitusHomePageComponent extends SpacePageBaseComponent {
  private readonly splitusService = inject(SPLITUS_BILL_SERVICE_V1);
  private readonly draftSplitStore = inject(DraftSplitStore);

  protected readonly $loading = signal(true);
  protected readonly $error = signal<string | undefined>(undefined);
  protected readonly $bills = signal<readonly ISplitusBillListItemV1[]>([]);

  protected readonly statusColor = statusColor;

  constructor() {
    super();
    this.spaceIDChanged$
      .pipe(
        switchMap((spaceID) => {
          if (spaceID && this.draftSplitStore.hasPending()) {
            // A bill was started before sign-in (see StartSplitPageComponent)
            // — skip the bills list and go straight to finishing it.
            this.spaceNav.navigateForwardToSpacePage(this.space, 'new-bill');
            return EMPTY;
          }
          this.$loading.set(true);
          this.$error.set(undefined);
          return this.splitusService.listBills({
            contractVersion: SPLITUS_BILL_CONTRACT_VERSION,
            spaceID: spaceID ?? '',
            pageSize: 50,
          });
        }),
        takeUntilDestroyed(),
      )
      .subscribe({
        next: (response) => {
          this.$bills.set(response.items);
          this.$loading.set(false);
        },
        error: (err) => {
          this.$error.set('Failed to load bills');
          this.$loading.set(false);
          this.errorLogger.logError(err, 'Failed to load Splitus bills');
        },
      });
  }

  protected goNewBill(): void {
    this.spaceNav.navigateForwardToSpacePage(this.space, 'new-bill');
  }

  protected openBill(billID: string): void {
    this.spaceNav.navigateForwardToSpacePage(this.space, `bill/${billID}`);
  }
}
