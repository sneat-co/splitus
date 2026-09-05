import { Component } from '@angular/core';
import {
  IonBackButton,
  IonButtons,
  IonContent,
  IonHeader,
  IonTitle,
  IonToolbar,
} from '@ionic/angular';
import {
  SpaceComponentBaseParams,
  SpacePageBaseComponent,
} from '@sneat/space-components';
import { SpaceServiceModule } from '@sneat/space-services';
import { ClassName } from '@sneat/ui';
import { NewSplitFormComponent } from '../../components';

// Create-bill page. The form redirects to the persisted bill on success.
@Component({
  selector: 'sneat-splitus-new-split-page',
  templateUrl: './new-split-page.component.html',
  imports: [
    IonHeader,
    IonToolbar,
    IonButtons,
    IonBackButton,
    IonTitle,
    IonContent,
    SpaceServiceModule,
    NewSplitFormComponent,
  ],
  providers: [
    { provide: ClassName, useValue: 'NewSplitPageComponent' },
    SpaceComponentBaseParams,
  ],
})
export class NewSplitPageComponent extends SpacePageBaseComponent {
  constructor() {
    super();
    this.$defaultBackUrlSpacePath.set('bills');
  }
}
