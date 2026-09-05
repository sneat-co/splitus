import { CUSTOM_ELEMENTS_SCHEMA } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { Router } from '@angular/router';
import { DraftSplitStore } from '../../services/draft-split-store.service';
import { StartSplitPageComponent } from './start-split-page.component';

describe('StartSplitPageComponent', () => {
  let fixture: ComponentFixture<StartSplitPageComponent>;
  let component: StartSplitPageComponent;

  const save = vi.fn();
  const navigateByUrl = vi.fn();

  const setup = () => {
    save.mockReset();
    navigateByUrl.mockReset().mockResolvedValue(true);

    TestBed.configureTestingModule({
      imports: [StartSplitPageComponent],
      schemas: [CUSTOM_ELEMENTS_SCHEMA],
      providers: [
        { provide: DraftSplitStore, useValue: { save } },
        { provide: Router, useValue: { navigateByUrl } },
      ],
    }).overrideComponent(StartSplitPageComponent, {
      set: {
        imports: [],
        providers: [],
        schemas: [CUSTOM_ELEMENTS_SCHEMA],
      },
    });

    fixture = TestBed.createComponent(StartSplitPageComponent);
    component = fixture.componentInstance;
  };

  /* eslint-disable @typescript-eslint/no-explicit-any */
  const c = () => component as any;
  /* eslint-enable @typescript-eslint/no-explicit-any */

  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('should create', () => {
    setup();
    expect(component).toBeTruthy();
  });

  it('blocks continue with no amount entered', () => {
    setup();
    c().onContinue();
    expect(save).not.toHaveBeenCalled();
    expect(navigateByUrl).not.toHaveBeenCalled();
    expect(c().amount.touched).toBe(true);
  });

  it('saves the draft and navigates home when the form is valid', () => {
    setup();
    c().title.setValue('Dinner');
    c().currency.setValue('USD');
    c().amount.setValue('42');
    c().onContinue();
    expect(save).toHaveBeenCalledWith({
      billID: expect.any(String),
      title: 'Dinner',
      amount: '42.00',
      currencyCode: 'USD',
    });
    expect(navigateByUrl).toHaveBeenCalledWith('/');
  });

  it('trims a blank title to an empty string, not left as whitespace', () => {
    setup();
    c().title.setValue('   ');
    c().amount.setValue('10');
    c().onContinue();
    expect(save).toHaveBeenCalledWith(
      expect.objectContaining({ billID: expect.any(String), title: '' }),
    );
  });

  it('defaults currency to EUR', () => {
    setup();
    expect(c().currency.value).toBe('EUR');
  });
});
