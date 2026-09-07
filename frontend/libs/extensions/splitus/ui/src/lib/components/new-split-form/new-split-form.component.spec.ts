import { CUSTOM_ELEMENTS_SCHEMA } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ErrorLogger, IIdAndBrief } from '@sneat/core';
import {
  FINANCIAL_OCCURRENCE_SERVICE,
  IFinancialAgreementChargeFact,
} from '@sneat/extension-calendarius-contract';
import {
  CONTACTUS_SPACE_SERVICE,
  IContactBrief,
} from '@sneat/extension-contactus-contract';
import {
  SPLITUS_BILL_CONTRACT_VERSION,
  SPLITUS_BILL_SERVICE_V1,
} from '@sneat/extension-splitus-contract';
import { ISpaceContext } from '@sneat/space-models';
import { SpaceNavService } from '@sneat/space-services';
import { of } from 'rxjs';
import { DraftSplitStore } from '../../services/draft-split-store.service';
import { NewSplitFormComponent } from './new-split-form.component';

const space: ISpaceContext = { id: 'space1', type: 'group' };
const brief = (
  id: string,
  title: string,
  userID?: string,
): IIdAndBrief<IContactBrief> => ({
  id,
  brief: { type: 'person', title, userID },
});
const contacts = [
  brief('alex', 'Alex', 'user-alex'),
  brief('bea', 'Bea'),
  brief('cam', 'Cam'),
];

describe('NewSplitFormComponent', () => {
  let fixture: ComponentFixture<NewSplitFormComponent>;
  let component: NewSplitFormComponent;
  const createBill = vi.fn();
  const navigateForwardToSpacePage = vi.fn();

  function setup(
    contactValues = contacts,
    charges: readonly IFinancialAgreementChargeFact[] = [],
  ): void {
    createBill.mockReset().mockReturnValue(of({ bill: { billID: 'bill1' } }));
    navigateForwardToSpacePage.mockReset().mockResolvedValue(true);
    TestBed.configureTestingModule({
      imports: [NewSplitFormComponent],
      schemas: [CUSTOM_ELEMENTS_SCHEMA],
      providers: [
        { provide: ErrorLogger, useValue: { logError: vi.fn() } },
        { provide: SPLITUS_BILL_SERVICE_V1, useValue: { createBill } },
        {
          provide: FINANCIAL_OCCURRENCE_SERVICE,
          useValue: {
            listFinancialAgreementCharges: () =>
              of({
                charges,
                coverages: [],
                hasMore: false,
                snapshotConsistent: true,
                snapshotDigest: 'test-snapshot',
              }),
          },
        },
        {
          provide: CONTACTUS_SPACE_SERVICE,
          useValue: { watchContactBriefs: () => of(contactValues) },
        },
        { provide: SpaceNavService, useValue: { navigateForwardToSpacePage } },
        {
          provide: DraftSplitStore,
          useValue: { read: () => undefined, clear: vi.fn() },
        },
      ],
    }).overrideComponent(NewSplitFormComponent, {
      set: { imports: [], providers: [], schemas: [CUSTOM_ELEMENTS_SCHEMA] },
    });
    fixture = TestBed.createComponent(NewSplitFormComponent);
    component = fixture.componentInstance;
    fixture.componentRef.setInput('space', space);
    fixture.componentRef.setInput('currentUserID', 'user-alex');
  }

  // Protected members remain an implementation detail of the template.
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  const form = () => component as any;

  it('requires the authenticated user to have a real Contactus identity', () => {
    setup([brief('bea', 'Bea'), brief('cam', 'Cam')]);
    form().amount.setValue('90');
    form().onParticipantToggle('bea', true);
    expect(form().$canSubmit()).toBe(false);
  });

  it('uses structured Contactus names for allocation choices', () => {
    setup([
      brief('alex', 'Alex', 'user-alex'),
      {
        id: 'bea',
        brief: { type: 'person', names: { firstName: 'Bea', lastName: 'Doe' } },
      },
    ]);
    fixture.detectChanges();

    expect(form().$participantChoices()).toEqual([
      { id: 'bea', title: 'Bea Doe' },
    ]);
  });

  it('creates explicit exact paid and owed allocations for three housemates', () => {
    setup();
    form().amount.setValue('100.00');
    form().onParticipantToggle('bea', true);
    form().onParticipantToggle('cam', true);
    form().submit();

    const request = createBill.mock.calls[0][0];
    expect(request).toMatchObject({
      contractVersion: SPLITUS_BILL_CONTRACT_VERSION,
      spaceID: 'space1',
      recorderUserID: 'user-alex',
      billKind: 'general',
      currency: 'EUR',
      actualAmount: '100.00',
      paidAllocations: [
        expect.objectContaining({ contactID: 'alex', amount: '100.00' }),
      ],
    });
    expect(request.owedAllocations).toEqual([
      expect.objectContaining({ contactID: 'alex', amount: '33.34' }),
      expect.objectContaining({ contactID: 'bea', amount: '33.33' }),
      expect.objectContaining({ contactID: 'cam', amount: '33.33' }),
    ]);
  });

  it('records real utility metadata and its billing period', () => {
    setup();
    form().amount.setValue('90');
    form().billKind.setValue('utility');
    form().utilityKind.setValue('electricity');
    form().providerName.setValue('Electric Ireland');
    form().periodStart.setValue('2026-08-01');
    form().periodEnd.setValue('2026-08-31');
    form().onParticipantToggle('bea', true);
    form().onParticipantToggle('cam', true);
    form().submit();

    expect(createBill).toHaveBeenCalledWith(
      expect.objectContaining({
        billKind: 'utility',
        utility: {
          utilityKind: 'electricity',
          providerName: 'Electric Ireland',
          period: { startDate: '2026-08-01', endDate: '2026-08-31' },
        },
      }),
    );
  });

  it('links an owner-issued agreement charge and captures expected versus actual', () => {
    const charge: IFinancialAgreementChargeFact = {
      ownerSpaceID: 'space1',
      reportingSpaceID: 'space1',
      agreementID: 'electricity-agreement',
      enrollmentID: 'space1-enrollment',
      happeningID: 'electricity-plan',
      occurrenceID: 'owner-issued-opaque-occurrence',
      title: 'Electricity',
      regular: true,
      agreementRevision: 2,
      termsRevision: 1,
      chargeID: 'owner-issued-charge',
      direction: 'expense',
      amountMinor: 10000,
      currency: 'EUR',
      economicPeriod: { startDate: '2026-09-01', endDate: '2026-09-30' },
      temporalBasis: 'contract_period_cost',
      billingTiming: 'unknown',
      ownerTimezone: 'Europe/Dublin',
      invoiceReconciliationEligible: true,
      acceptedPrice: {
        priceID: 'monthly-price',
        priceRevision: 3,
        currency: 'EUR',
        amountMinor: 10000,
        quantity: 1,
        term: { unit: 'month', length: 1 },
      },
      contactAttributions: [],
      assetAttributions: [],
      status: 'available',
      diagnostics: [],
    };
    setup(contacts, [charge]);
    form().billKind.setValue('utility');
    form().onFinancialAgreementChargeSelected({ detail: { value: charge } });
    form().amount.setValue('120.00');
    form().onParticipantToggle('bea', true);
    form().submit();

    expect(createBill).toHaveBeenCalledWith(
      expect.objectContaining({
        currency: 'EUR',
        actualAmount: '120.00',
        utility: expect.objectContaining({
          period: { startDate: '2026-09-01', endDate: '2026-09-30' },
        }),
        recurringOccurrence: {
          happeningID: 'electricity-plan',
          occurrenceID: 'owner-issued-opaque-occurrence',
          chargeID: 'owner-issued-charge',
          expectedAmount: '100.00',
        },
      }),
    );
  });

  it('clears a selected agreement charge when the bill type moves away from utility', () => {
    const charge: IFinancialAgreementChargeFact = {
      ownerSpaceID: 'space1',
      reportingSpaceID: 'space1',
      agreementID: 'electricity-agreement',
      enrollmentID: 'space1-enrollment',
      happeningID: 'electricity-plan',
      occurrenceID: 'owner-issued-opaque-occurrence',
      title: 'Electricity',
      regular: true,
      agreementRevision: 2,
      termsRevision: 1,
      chargeID: 'owner-issued-charge',
      direction: 'expense',
      amountMinor: 10000,
      currency: 'EUR',
      economicPeriod: { startDate: '2026-09-01', endDate: '2026-09-30' },
      temporalBasis: 'contract_period_cost',
      billingTiming: 'unknown',
      ownerTimezone: 'Europe/Dublin',
      invoiceReconciliationEligible: true,
      acceptedPrice: {
        priceID: 'monthly-price',
        priceRevision: 3,
        currency: 'EUR',
        amountMinor: 10000,
        quantity: 1,
        term: { unit: 'month', length: 1 },
      },
      contactAttributions: [],
      assetAttributions: [],
      status: 'available',
      diagnostics: [],
    };
    setup(contacts, [charge]);
    form().billKind.setValue('utility');
    form().onFinancialAgreementChargeSelected({ detail: { value: charge } });
    expect(form().selectedFinancialAgreementCharge.value).toEqual(charge);

    form().billKind.setValue('general');
    expect(form().selectedFinancialAgreementCharge.value).toBeNull();

    form().amount.setValue('120.00');
    form().onParticipantToggle('bea', true);
    form().submit();

    const request = createBill.mock.calls[0][0];
    expect(request.billKind).toBe('general');
    expect(request.utility).toBeUndefined();
    expect(request.recurringOccurrence).toBeUndefined();
  });

  it('reacts when utility dates are entered after the housemates are selected', () => {
    setup();
    form().amount.setValue('90');
    form().billKind.setValue('utility');
    form().onParticipantToggle('bea', true);

    expect(form().$canSubmit()).toBe(false);

    form().periodStart.setValue('2026-08-01');
    form().periodEnd.setValue('2026-08-31');

    expect(form().$canSubmit()).toBe(true);
  });
});
