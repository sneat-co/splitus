import {
  Component,
  DestroyRef,
  Input,
  computed,
  inject,
  signal,
} from '@angular/core';
import { takeUntilDestroyed, toSignal } from '@angular/core/rxjs-interop';
import { FormControl, ReactiveFormsModule } from '@angular/forms';
import {
  IonButton,
  IonCard,
  IonCardContent,
  IonCardHeader,
  IonCardTitle,
  IonCheckbox,
  IonInput,
  IonItem,
  IonLabel,
  IonNote,
  IonSegment,
  IonSegmentButton,
  IonSelect,
  IonSelectOption,
  IonSpinner,
} from '@ionic/angular';
import { ErrorLogger, IErrorLogger, IIdAndBrief } from '@sneat/core';
import {
  FINANCIAL_OCCURRENCE_SERVICE,
  IFinancialAgreementChargeFact,
} from '@sneat/extension-calendarius-contract';
import {
  CONTACTUS_SPACE_SERVICE,
  IContactBrief,
  contactTitle,
} from '@sneat/extension-contactus-contract';
import {
  ICreateSplitusBillV1Request,
  ISplitusBillAllocationV1,
  SPLITUS_BILL_CONTRACT_VERSION,
  SPLITUS_BILL_SERVICE_V1,
  SplitusBillKind,
  SplitusCurrencyCode,
  SplitusUtilityKind,
} from '@sneat/extension-splitus-contract';
import { newRandomId } from '@sneat/random';
import { ISpaceContext } from '@sneat/space-models';
import { SpaceNavService } from '@sneat/space-services';
import { Subscription } from 'rxjs';
import { DraftSplitStore } from '../../services/draft-split-store.service';
import { positiveExactDecimalValidator } from '../../services/exact-decimal';
import {
  SplitMode,
  formatHundredths,
  parseDecimal,
  reconcileShares,
} from './split-shares';

interface IParticipantChoice {
  readonly id: string;
  readonly title: string;
}

type IShareRow = IParticipantChoice;

function extractServerMessage(err: unknown): string | undefined {
  if (typeof err !== 'object' || !err) {
    return typeof err === 'string' && err.trim() ? err.trim() : undefined;
  }
  const e = err as { error?: unknown; message?: unknown };
  if (typeof e.error === 'string' && e.error.trim()) {
    return e.error.trim();
  }
  if (typeof e.error === 'object' && e.error) {
    const message = (e.error as { message?: unknown }).message;
    if (typeof message === 'string' && message.trim()) {
      return message.trim();
    }
  }
  return typeof e.message === 'string' && e.message.trim()
    ? e.message.trim()
    : undefined;
}

function distribute(total: bigint, weights: readonly bigint[]): bigint[] {
  const weightTotal = weights.reduce((sum, value) => sum + value, 0n);
  if (weightTotal <= 0n) {
    return [];
  }
  const amounts = weights.map((weight) => (total * weight) / weightTotal);
  let remainder = total - amounts.reduce((sum, value) => sum + value, 0n);
  for (let index = 0; remainder > 0n; index = (index + 1) % amounts.length) {
    amounts[index] += 1n;
    remainder -= 1n;
  }
  return amounts;
}

@Component({
  selector: 'sneat-splitus-new-split-form',
  templateUrl: './new-split-form.component.html',
  imports: [
    ReactiveFormsModule,
    IonCard,
    IonCardHeader,
    IonCardTitle,
    IonCardContent,
    IonItem,
    IonLabel,
    IonNote,
    IonSelect,
    IonSelectOption,
    IonInput,
    IonCheckbox,
    IonSegment,
    IonSegmentButton,
    IonButton,
    IonSpinner,
  ],
})
export class NewSplitFormComponent {
  private readonly errorLogger = inject<IErrorLogger>(ErrorLogger);
  private readonly splitusService = inject(SPLITUS_BILL_SERVICE_V1);
  private readonly contactusSpaceService = inject(CONTACTUS_SPACE_SERVICE);
  protected readonly financialOccurrenceService = inject(
    FINANCIAL_OCCURRENCE_SERVICE,
    { optional: true },
  );
  private readonly spaceNavService = inject(SpaceNavService);
  private readonly destroyRef = inject(DestroyRef);
  private readonly draftSplitStore = inject(DraftSplitStore);

  protected readonly $resumedFromDraft = signal(false);
  private readonly $billID = signal(newRandomId({ len: 20 }));
  private draftChecked = false;

  protected readonly $space = signal<ISpaceContext | undefined>(undefined);
  @Input({ required: true }) public set space(value: ISpaceContext | undefined) {
    this.$space.set(value);
    this.watchContacts(value?.id);
    this.loadFinancialAgreementCharges(value?.id);
    this.tryResumeDraft();
  }

  private financialAgreementChargesSubscription?: Subscription;
  protected readonly $financialAgreementCharges = signal<
    readonly IFinancialAgreementChargeFact[] | undefined
  >(undefined);
  protected readonly $financialAgreementChargesError = signal<
    string | undefined
  >(undefined);
  protected readonly $financialAgreementChargesIncomplete = signal(false);
  protected readonly selectedFinancialAgreementCharge =
    new FormControl<IFinancialAgreementChargeFact | null>(null);

  private loadFinancialAgreementCharges(spaceID: string | undefined): void {
    this.financialAgreementChargesSubscription?.unsubscribe();
    this.$financialAgreementCharges.set(undefined);
    this.$financialAgreementChargesError.set(undefined);
    this.$financialAgreementChargesIncomplete.set(false);
    this.selectedFinancialAgreementCharge.setValue(null);
    if (!spaceID || !this.financialOccurrenceService) {
      return;
    }
    const now = new Date();
    const fromMonthISO = `${now.getFullYear()}-${String(now.getMonth() + 1).padStart(2, '0')}`;
    this.financialAgreementChargesSubscription = this.financialOccurrenceService
      .listFinancialAgreementCharges({
        reportingSpaceID: spaceID,
        fromMonthISO,
        months: 3,
        pageSize: 256,
      })
      .pipe(takeUntilDestroyed(this.destroyRef))
      .subscribe({
        next: (response) => {
          this.$financialAgreementCharges.set(
            response.charges.filter(
              (charge) =>
                charge.status === 'available' &&
                charge.direction === 'expense' &&
                charge.invoiceReconciliationEligible &&
                charge.amountMinor !== undefined &&
                !!charge.occurrenceID,
            ),
          );
          this.$financialAgreementChargesIncomplete.set(response.hasMore);
        },
        error: (err) => {
          this.$financialAgreementChargesError.set(
            'Known commitments could not be loaded. You can still record this bill manually.',
          );
          this.errorLogger.logError(
            err,
            'Failed to load Calendarius financial agreement charges',
            { show: false },
          );
        },
      });
  }

  protected onFinancialAgreementChargeSelected(event: Event): void {
    const charge = (
      event as CustomEvent<{ value?: IFinancialAgreementChargeFact | null }>
    ).detail?.value;
    this.selectedFinancialAgreementCharge.setValue(charge ?? null);
    if (!charge) {
      return;
    }
    this.billKind.setValue('utility');
    if (!this.title.value.trim()) {
      this.title.setValue(charge.title);
    }
    this.currency.setValue(charge.currency);
    this.periodStart.setValue(charge.economicPeriod.startDate);
    this.periodEnd.setValue(charge.economicPeriod.endDate);
  }

  protected financialAgreementChargeLabel(
    charge: IFinancialAgreementChargeFact,
  ): string {
    const period =
      charge.economicPeriod.startDate === charge.economicPeriod.endDate
        ? charge.economicPeriod.startDate
        : `${charge.economicPeriod.startDate} – ${charge.economicPeriod.endDate}`;
    return `${charge.title} · ${period} · ${charge.currency} ${formatHundredths(
      BigInt(charge.amountMinor ?? 0),
    )}`;
  }

  protected readonly $currentUserID = signal<string | undefined>(undefined);
  @Input() public set currentUserID(value: string | undefined) {
    this.$currentUserID.set(value);
  }

  private tryResumeDraft(): void {
    if (this.draftChecked) {
      return;
    }
    this.draftChecked = true;
    const draft = this.draftSplitStore.read();
    if (!draft) {
      return;
    }
    this.$billID.set(draft.billID);
    this.title.setValue(draft.title);
    this.currency.setValue(draft.currencyCode);
    this.amount.setValue(draft.amount);
    this.$resumedFromDraft.set(true);
  }

  protected dismissDraftBanner(): void {
    this.$resumedFromDraft.set(false);
    this.draftSplitStore.clear();
  }

  private contactsSubscription?: Subscription;
  private watchedSpaceID?: string;
  protected readonly $contacts = signal<
    IIdAndBrief<IContactBrief>[] | undefined
  >(undefined);
  protected readonly $contactsError = signal<string | undefined>(undefined);

  private watchContacts(spaceID: string | undefined): void {
    if (spaceID === this.watchedSpaceID) {
      return;
    }
    this.watchedSpaceID = spaceID;
    this.contactsSubscription?.unsubscribe();
    this.$contacts.set(undefined);
    this.$contactsError.set(undefined);
    if (!spaceID) {
      return;
    }
    this.contactsSubscription = this.contactusSpaceService
      .watchContactBriefs(spaceID)
      .pipe(takeUntilDestroyed(this.destroyRef))
      .subscribe({
        next: (contacts) => this.$contacts.set(contacts),
        error: (err) => {
          this.$contactsError.set('Failed to load contacts.');
          this.errorLogger.logError(err, 'Failed to load space contacts', {
            show: false,
          });
        },
      });
  }

  protected readonly $payer = computed<IParticipantChoice | undefined>(() => {
    const userID = this.$currentUserID();
    const contact = this.$contacts()?.find((item) => item.brief?.userID === userID);
    return contact
      ? {
          id: contact.id,
          title: contactTitle(contact, {
            includeBriefShortTitle: true,
            fallbackToID: false,
            fallback: 'Your contact',
          }),
        }
      : undefined;
  });

  protected readonly $participantChoices = computed<
    readonly IParticipantChoice[] | undefined
  >(() => {
    const payerID = this.$payer()?.id;
    return this.$contacts()
      ?.filter((contact) => contact.id !== payerID)
      .map((contact) => ({
        id: contact.id,
        title: contactTitle(contact, {
          includeBriefShortTitle: true,
          fallbackToID: false,
          fallback: 'Unnamed contact',
        }),
      }));
  });

  protected readonly $selectedContactIDs = signal<readonly string[]>([]);

  protected onParticipantToggle(contactID: string, checked: boolean): void {
    this.$selectedContactIDs.update((ids) => {
      const without = ids.filter((id) => id !== contactID);
      return checked ? [...without, contactID] : without;
    });
  }

  protected onParticipantChecked(contactID: string, event: Event): void {
    const checked = !!(event as CustomEvent<{ checked?: boolean }>).detail?.checked;
    this.onParticipantToggle(contactID, checked);
  }

  protected readonly title = new FormControl('', { nonNullable: true });
  protected readonly currency = new FormControl<SplitusCurrencyCode>('EUR', {
    nonNullable: true,
  });
  protected readonly amount = new FormControl('', {
    nonNullable: true,
    validators: [positiveExactDecimalValidator],
  });
  protected readonly billKind = new FormControl<SplitusBillKind>('general', {
    nonNullable: true,
  });
  private readonly billKindSubscription = this.billKind.valueChanges
    .pipe(takeUntilDestroyed(this.destroyRef))
    .subscribe((kind) => {
      if (kind !== 'utility') {
        this.selectedFinancialAgreementCharge.setValue(null);
      }
    });
  protected readonly utilityKind = new FormControl<SplitusUtilityKind>(
    'electricity',
    { nonNullable: true },
  );
  protected readonly providerName = new FormControl('', { nonNullable: true });
  protected readonly periodStart = new FormControl('', { nonNullable: true });
  protected readonly periodEnd = new FormControl('', { nonNullable: true });
  private readonly $amount = toSignal(this.amount.valueChanges, {
    initialValue: this.amount.value,
  });
  protected readonly $billKind = toSignal(this.billKind.valueChanges, {
    initialValue: this.billKind.value,
  });
  private readonly $periodStart = toSignal(this.periodStart.valueChanges, {
    initialValue: this.periodStart.value,
  });
  private readonly $periodEnd = toSignal(this.periodEnd.valueChanges, {
    initialValue: this.periodEnd.value,
  });

  protected readonly currencies: readonly SplitusCurrencyCode[] = [
    'EUR',
    'GBP',
    'USD',
  ];
  protected readonly utilityKinds: readonly {
    value: SplitusUtilityKind;
    title: string;
  }[] = [
    { value: 'electricity', title: 'Electricity' },
    { value: 'gas', title: 'Gas' },
    { value: 'water', title: 'Water' },
    { value: 'internet', title: 'Internet' },
    { value: 'other', title: 'Other' },
  ];

  protected readonly $splitMode = signal<SplitMode>('equally');

  protected onSplitModeChange(event: Event): void {
    const value = (event as CustomEvent<{ value?: SplitMode }>).detail?.value;
    if (value === 'equally' || value === 'exact-amount' || value === 'percentage') {
      this.$splitMode.set(value);
    }
  }

  protected readonly $shareValues = signal<Readonly<Record<string, string>>>({});

  protected shareValue(contactID: string): string {
    return this.$shareValues()[contactID] ?? '';
  }

  protected onShareInput(contactID: string, event: Event): void {
    const value = (event as CustomEvent<{ value?: string | null }>).detail?.value;
    this.$shareValues.update((values) => ({
      ...values,
      [contactID]: value ?? '',
    }));
  }

  protected readonly $shareRows = computed<readonly IShareRow[]>(() => {
    const payer = this.$payer();
    if (!payer) {
      return [];
    }
    const choices = this.$participantChoices() ?? [];
    const selected = this.$selectedContactIDs();
    return [payer, ...choices.filter((choice) => selected.includes(choice.id))];
  });

  protected readonly $reconciliation = computed(() =>
    reconcileShares(
      this.$splitMode(),
      parseDecimal(this.$amount()),
      this.$shareRows().map((row) => this.$shareValues()[row.id]),
    ),
  );

  private readonly $utilityValid = computed(() => {
    if (this.$billKind() !== 'utility') {
      return true;
    }
    const periodStart = this.$periodStart();
    const periodEnd = this.$periodEnd();
    return !!periodStart && !!periodEnd && periodEnd >= periodStart;
  });

  protected readonly $canSubmit = computed(() => {
    const total = parseDecimal(this.$amount());
    return (
      !!this.$currentUserID() &&
      !!this.$payer() &&
      total !== undefined &&
      total > 0n &&
      this.$selectedContactIDs().length > 0 &&
      this.$reconciliation().ok &&
      this.$utilityValid()
    );
  });

  protected readonly $submitting = signal(false);
  protected readonly $submitError = signal<string | undefined>(undefined);

  private owedAllocations(total: bigint): readonly ISplitusBillAllocationV1[] {
    const rows = this.$shareRows();
    const mode = this.$splitMode();
    let amounts: bigint[];
    if (mode === 'exact-amount') {
      amounts = rows.map(
        (row) => parseDecimal(this.$shareValues()[row.id]) ?? 0n,
      );
    } else if (mode === 'percentage') {
      amounts = distribute(
        total,
        rows.map((row) => parseDecimal(this.$shareValues()[row.id]) ?? 0n),
      );
    } else {
      amounts = distribute(total, rows.map(() => 1n));
    }
    const billID = this.$billID();
    return rows.map((row, index) => ({
      allocationID: `owed-${billID}-${index + 1}`,
      contactID: row.id,
      amount: formatHundredths(amounts[index]),
    }));
  }

  protected submit(): void {
    this.amount.markAsTouched();
    if (this.$submitting() || !this.$canSubmit()) {
      return;
    }
    const space = this.$space();
    const userID = this.$currentUserID();
    const payer = this.$payer();
    const total = parseDecimal(this.$amount());
    if (!space?.id || !userID || !payer || total === undefined) {
      return;
    }
    const billID = this.$billID();
    const billKind = this.billKind.value;
    const source = this.selectedFinancialAgreementCharge.value;
    const expectedMinor = source?.amountMinor;
    const request: ICreateSplitusBillV1Request = {
      contractVersion: SPLITUS_BILL_CONTRACT_VERSION,
      spaceID: space.id,
      billID,
      recorderUserID: userID,
      title: this.title.value.trim() || undefined,
      billKind,
      currency: this.currency.value,
      actualAmount: formatHundredths(total),
      paidAllocations: [
        {
          allocationID: `paid-${billID}-1`,
          contactID: payer.id,
          amount: formatHundredths(total),
        },
      ],
      owedAllocations: this.owedAllocations(total),
      utility:
        billKind === 'utility'
          ? {
              utilityKind: this.utilityKind.value,
              providerName: this.providerName.value.trim() || undefined,
              period: {
                startDate: this.periodStart.value,
                endDate: this.periodEnd.value,
              },
            }
          : undefined,
      recurringOccurrence:
        source?.occurrenceID && expectedMinor !== undefined
          ? {
              happeningID: source.happeningID,
              occurrenceID: source.occurrenceID,
              chargeID: source.chargeID,
              expectedAmount: formatHundredths(BigInt(expectedMinor)),
            }
          : undefined,
    };

    this.$submitting.set(true);
    this.$submitError.set(undefined);
    this.splitusService.createBill(request).subscribe({
      next: (response) => {
        this.draftSplitStore.clear();
        this.spaceNavService.navigateForwardToSpacePage(
          space,
          `bill/${response.bill.billID}`,
          { replaceUrl: true },
        );
      },
      error: (err) => {
        this.$submitting.set(false);
        const serverMessage = extractServerMessage(err);
        this.$submitError.set(
          serverMessage
            ? `Failed to create bill: ${serverMessage}`
            : 'Failed to create bill. Please try again.',
        );
        this.errorLogger.logError(err, 'Failed to create Splitus bill', {
          show: false,
        });
      },
    });
  }
}
