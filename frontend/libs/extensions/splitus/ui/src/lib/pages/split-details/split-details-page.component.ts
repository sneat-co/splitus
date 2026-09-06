import { DOCUMENT } from '@angular/common';
import { Component, inject, signal } from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import {
  IonBackButton,
  IonBadge,
  IonButton,
  IonButtons,
  IonCard,
  IonCardContent,
  IonCardHeader,
  IonCardTitle,
  IonContent,
  IonHeader,
  IonItem,
  IonLabel,
  IonList,
  IonNote,
  IonSpinner,
  IonTitle,
  IonToolbar,
} from '@ionic/angular';
import { IIdAndBrief } from '@sneat/core';
import {
  CONTACTUS_SPACE_SERVICE,
  IContactBrief,
  contactTitle,
} from '@sneat/extension-contactus-contract';
import {
  ISplitusBillV1,
  ISplitusDebtusSettlementTargetV1,
  SPLITUS_BILL_CONTRACT_VERSION,
  SPLITUS_BILL_SERVICE_V1,
} from '@sneat/extension-splitus-contract';
import {
  SpaceComponentBaseParams,
  SpacePageBaseComponent,
} from '@sneat/space-components';
import { SpaceServiceModule } from '@sneat/space-services';
import { ClassName } from '@sneat/ui';
import {
  BehaviorSubject,
  EMPTY,
  catchError,
  combineLatest,
  fromEvent,
  map,
  startWith,
  switchMap,
} from 'rxjs';
import { refreshWhileVisible } from './visible-refresh';
import { SPLITUS_SETTLEMENT_URL_BUILDER } from '../../services';
import { statusColor } from '../split-status-view';

@Component({
  selector: 'sneat-splitus-split-details-page',
  templateUrl: './split-details-page.component.html',
  imports: [
    IonHeader,
    IonToolbar,
    IonButtons,
    IonBackButton,
    IonTitle,
    IonContent,
    IonCard,
    IonCardHeader,
    IonCardTitle,
    IonCardContent,
    IonList,
    IonItem,
    IonLabel,
    IonNote,
    IonBadge,
    IonButton,
    IonSpinner,
    SpaceServiceModule,
  ],
  providers: [
    { provide: ClassName, useValue: 'SplitDetailsPageComponent' },
    SpaceComponentBaseParams,
  ],
})
export class SplitDetailsPageComponent extends SpacePageBaseComponent {
  private readonly splitusService = inject(SPLITUS_BILL_SERVICE_V1);
  private readonly contactusService = inject(CONTACTUS_SPACE_SERVICE);
  private readonly settlementUrlBuilder = inject(
    SPLITUS_SETTLEMENT_URL_BUILDER,
    { optional: true },
  );

  private readonly document = inject(DOCUMENT);
  private readonly pageVisible = new BehaviorSubject(true);

  protected readonly $loading = signal(true);
  protected readonly $error = signal<string | undefined>(undefined);
  protected readonly $bill = signal<ISplitusBillV1 | undefined>(undefined);
  private readonly $contacts = signal<readonly IIdAndBrief<IContactBrief>[]>(
    [],
  );
  protected readonly statusColor = statusColor;

  constructor() {
    super();
    this.$defaultBackUrlSpacePath.set('bills');

    this.spaceIDChanged$
      .pipe(
        switchMap((spaceID) =>
          this.contactusService.watchContactBriefs(spaceID ?? ''),
        ),
        takeUntilDestroyed(),
      )
      .subscribe({
        next: (contacts) => this.$contacts.set(contacts),
        error: (error) =>
          this.errorLogger.logError(error, 'Failed to load Contactus labels', {
            show: false,
          }),
      });

    combineLatest([this.spaceIDChanged$, this.route.paramMap])
      .pipe(
        switchMap(([spaceID, params]) => {
          const billID = params.get('billID') ?? '';
          this.$bill.set(undefined);
          this.$loading.set(true);
          this.$error.set(undefined);
          const visible = combineLatest([
            this.pageVisible,
            fromEvent(this.document, 'visibilitychange').pipe(
              startWith(undefined),
              map(() => this.document.visibilityState !== 'hidden'),
            ),
          ]).pipe(map(([page, document]) => page && document));
          return refreshWhileVisible(visible, () =>
            this.splitusService
              .getBill({
                contractVersion: SPLITUS_BILL_CONTRACT_VERSION,
                spaceID: spaceID ?? '',
                billID,
              })
              .pipe(
                catchError((error) => {
                  this.$error.set(
                    'Failed to refresh bill. Retrying while this page is open.',
                  );
                  this.$loading.set(false);
                  this.errorLogger.logError(
                    error,
                    'Failed to load Splitus bill',
                    { show: false },
                  );
                  return EMPTY;
                }),
              ),
          );
        }),
        takeUntilDestroyed(),
      )
      .subscribe({
        next: (response) => {
          this.$bill.set(response.bill);
          this.$error.set(undefined);
          this.$loading.set(false);
        },
        error: (error) => {
          this.$error.set('Failed to load bill');
          this.$loading.set(false);
          this.errorLogger.logError(error, 'Failed to load Splitus bill', {
            show: false,
          });
        },
      });
  }

  public ionViewWillEnter(): void {
    this.pageVisible.next(true);
  }

  public ionViewWillLeave(): void {
    this.pageVisible.next(false);
  }

  protected contactTitle(contactID: string): string {
    const contact = this.$contacts().find((item) => item.id === contactID);
    return contactTitle(contact, {
      includeBriefShortTitle: true,
      fallbackToID: false,
      fallback: 'Unnamed contact',
    });
  }

  protected settleUrl(
    target: ISplitusDebtusSettlementTargetV1,
  ): string | undefined {
    const spaceType = this.$spaceType();
    return spaceType && this.settlementUrlBuilder?.({ ...target, spaceType });
  }
}
