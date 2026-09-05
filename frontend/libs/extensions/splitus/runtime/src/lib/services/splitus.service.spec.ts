import { TestBed } from '@angular/core/testing';
import { SneatApiService } from '@sneat/api';
import {
  ICreateSplitusBillV1Request,
  SPLITUS_BILL_CONTRACT_VERSION,
} from '@sneat/extension-splitus-contract';
import { of } from 'rxjs';
import { SplitusService } from './splitus.service';

const request: ICreateSplitusBillV1Request = {
  contractVersion: SPLITUS_BILL_CONTRACT_VERSION,
  spaceID: 'space1',
  billID: 'bill1',
  recorderUserID: 'user1',
  title: 'Electricity',
  billKind: 'utility',
  currency: 'EUR',
  actualAmount: '90.00',
  paidAllocations: [
    { allocationID: 'paid-1', contactID: 'alex', amount: '90.00' },
  ],
  owedAllocations: [
    { allocationID: 'owed-1', contactID: 'alex', amount: '30.00' },
    { allocationID: 'owed-2', contactID: 'bea', amount: '30.00' },
    { allocationID: 'owed-3', contactID: 'cam', amount: '30.00' },
  ],
  utility: {
    utilityKind: 'electricity',
    providerName: 'Real Energy',
    period: { startDate: '2026-08-01', endDate: '2026-08-31' },
  },
};

function billResponse() {
  return {
    contractVersion: SPLITUS_BILL_CONTRACT_VERSION,
    bill: {
      ...request,
      revision: '1',
      posting: {
        status: 'pending',
        operationKey: 'op1',
        inputDigest: 'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa',
      },
      createdAt: '2026-09-05T12:00:00Z',
      updatedAt: '2026-09-05T12:00:00Z',
    },
  } as const;
}

describe('SplitusService', () => {
  let post: ReturnType<typeof vi.fn>;
  let service: SplitusService;

  beforeEach(() => {
    post = vi.fn();
    TestBed.configureTestingModule({
      providers: [
        SplitusService,
        { provide: SneatApiService, useValue: { post } },
      ],
    });
    service = TestBed.inject(SplitusService);
  });

  it('creates a bill through the public Splitus bill endpoint', () => {
    post.mockReturnValue(of(billResponse()));
    service.createBill(request).subscribe();
    expect(post).toHaveBeenCalledWith('v0/api4splitus/bills/create', request);
  });

  it('gets a bill through the public Splitus bill endpoint', () => {
    post.mockReturnValue(of(billResponse()));
    const getRequest = {
      contractVersion: SPLITUS_BILL_CONTRACT_VERSION,
      spaceID: 'space1',
      billID: 'bill1',
    } as const;
    service.getBill(getRequest).subscribe();
    expect(post).toHaveBeenCalledWith('v0/api4splitus/bills/get', getRequest);
  });

  it('lists bills and binds response validation to the requested page size', () => {
    post.mockReturnValue(
      of({
        contractVersion: SPLITUS_BILL_CONTRACT_VERSION,
        pageSize: 25,
        items: [],
      }),
    );
    const listRequest = {
      contractVersion: SPLITUS_BILL_CONTRACT_VERSION,
      spaceID: 'space1',
      pageSize: 25,
    } as const;
    service.listBills(listRequest).subscribe();
    expect(post).toHaveBeenCalledWith('v0/api4splitus/bills/list', listRequest);
  });

  it('rejects a numeric amount returned by the API', () => {
    post.mockReturnValue(
      of({
        ...billResponse(),
        bill: { ...billResponse().bill, actualAmount: 90 },
      }),
    );
    let receivedError: unknown;
    service.createBill(request).subscribe({ error: (error) => (receivedError = error) });
    expect(receivedError).toBeInstanceOf(TypeError);
  });
});
