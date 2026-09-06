import { Component, inject } from '@angular/core';
import { FormControl, ReactiveFormsModule } from '@angular/forms';
import { Router } from '@angular/router';
import {
  IonButton,
  IonCard,
  IonCardHeader,
  IonCardTitle,
  IonContent,
  IonHeader,
  IonInput,
  IonItem,
  IonNote,
  IonSelect,
  IonSelectOption,
  IonTitle,
  IonToolbar,
} from '@ionic/angular';
import { SplitusCurrencyCode } from '@sneat/extension-splitus-contract';
import { newRandomId } from '@sneat/random';
import { DraftSplitStore } from '../../services/draft-split-store.service';
import {
  formatHundredths,
  parseDecimal,
  positiveExactDecimalValidator,
} from '../../services/exact-decimal';
import { SPLITUS_START_CONTINUATION_URL } from '../../services/splitus-start-continuation-url';

// Unguarded entry point: capture the bill basics (title/amount/currency)
// without requiring sign-in or a space. Saves a local draft and sends the
// user to the host-provided continuation URL. Standalone Splitus.app defaults
// to '/' and lets its AuthGuard/space-list flow continue the journey. Hosts
// whose root is public can provide an authenticated entry point instead. The
// canonical journey requirements are maintained in the Backstage SpecScore
// Splitus features.
@Component({
  selector: 'sneat-splitus-start-split-page',
  templateUrl: './start-split-page.component.html',
  imports: [
    ReactiveFormsModule,
    IonHeader,
    IonToolbar,
    IonTitle,
    IonContent,
    IonCard,
    IonCardHeader,
    IonCardTitle,
    IonItem,
    IonInput,
    IonSelect,
    IonSelectOption,
    IonNote,
    IonButton,
  ],
})
export class StartSplitPageComponent {
  private readonly draftSplitStore = inject(DraftSplitStore);
  private readonly router = inject(Router);
  private readonly continuationUrl =
    inject(SPLITUS_START_CONTINUATION_URL, { optional: true }) ?? '/';

  protected readonly title = new FormControl<string>('', {
    nonNullable: true,
  });
  protected readonly currency = new FormControl<SplitusCurrencyCode>('EUR', {
    nonNullable: true,
  });
  protected readonly amount = new FormControl<string>('', {
    nonNullable: true,
    validators: [positiveExactDecimalValidator],
  });

  protected readonly currencies: readonly SplitusCurrencyCode[] = [
    'EUR',
    'GBP',
    'USD',
  ];

  protected onContinue(): void {
    this.amount.markAsTouched();
    const amount = parseDecimal(this.amount.value);
    if (this.amount.invalid || amount === undefined) {
      return;
    }
    this.draftSplitStore.save({
      billID: newRandomId({ len: 20 }),
      title: this.title.value.trim(),
      amount: formatHundredths(amount),
      currencyCode: this.currency.value,
    });
    this.router.navigateByUrl(this.continuationUrl);
  }
}
