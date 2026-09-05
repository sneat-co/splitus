import { CUSTOM_ELEMENTS_SCHEMA } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ActivatedRoute, convertToParamMap } from '@angular/router';
import { NavController } from '@ionic/angular';
import { SneatUserService } from '@sneat/auth-core';
import { APP_INFO, ErrorLogger, LOGGER_FACTORY } from '@sneat/core';
import {
  SPLITUS_BILL_CONTRACT_VERSION,
  SPLITUS_BILL_SERVICE_V1,
} from '@sneat/extension-splitus-contract';
import { SpaceNavService, SpaceService } from '@sneat/space-services';
import { NEVER, of } from 'rxjs';
import { DraftSplitStore } from '../../services/draft-split-store.service';
import { SplitusHomePageComponent } from './splitus-home-page.component';

describe('SplitusHomePageComponent', () => {
  let fixture: ComponentFixture<SplitusHomePageComponent>;
  const listBills = vi.fn();
  const navigateForwardToSpacePage = vi.fn();
  const hasPending = vi.fn();

  function setup(pending: boolean): void {
    listBills.mockReset().mockReturnValue(
      of({
        contractVersion: SPLITUS_BILL_CONTRACT_VERSION,
        pageSize: 50,
        items: [],
      }),
    );
    navigateForwardToSpacePage.mockReset().mockResolvedValue(true);
    hasPending.mockReset().mockReturnValue(pending);
    TestBed.configureTestingModule({
      imports: [SplitusHomePageComponent],
      schemas: [CUSTOM_ELEMENTS_SCHEMA],
      providers: [
        {
          provide: ActivatedRoute,
          useValue: {
            paramMap: of(
              convertToParamMap({ spaceType: 'group', spaceID: 'space1' }),
            ),
          },
        },
        { provide: ErrorLogger, useValue: { logError: vi.fn() } },
        {
          provide: LOGGER_FACTORY,
          useValue: {
            getLogger: () => ({
              debug: vi.fn(), info: vi.fn(), warn: vi.fn(), error: vi.fn(),
            }),
          },
        },
        { provide: APP_INFO, useValue: { appId: 'splitus', appTitle: 'Splitus.app' } },
        { provide: SneatUserService, useValue: { userChanged: NEVER, currentUserID: 'user1' } },
        { provide: SpaceNavService, useValue: { navigateForwardToSpacePage } },
        { provide: SpaceService, useValue: { watchSpace: () => NEVER } },
        { provide: NavController, useValue: {} },
        { provide: SPLITUS_BILL_SERVICE_V1, useValue: { listBills } },
        { provide: DraftSplitStore, useValue: { hasPending } },
      ],
    }).overrideComponent(SplitusHomePageComponent, {
      set: { imports: [], schemas: [CUSTOM_ELEMENTS_SCHEMA] },
    });
    fixture = TestBed.createComponent(SplitusHomePageComponent);
    fixture.detectChanges();
    TestBed.flushEffects();
  }

  it('resumes an unauthenticated draft at the bill form', () => {
    setup(true);
    expect(navigateForwardToSpacePage).toHaveBeenCalledWith(
      expect.objectContaining({ id: 'space1', type: 'group' }),
      'new-bill',
    );
    expect(listBills).not.toHaveBeenCalled();
  });

  it('loads real bills for the current Space', () => {
    setup(false);
    expect(listBills).toHaveBeenCalledWith({
      contractVersion: SPLITUS_BILL_CONTRACT_VERSION,
      spaceID: 'space1',
      pageSize: 50,
    });
  });
});
