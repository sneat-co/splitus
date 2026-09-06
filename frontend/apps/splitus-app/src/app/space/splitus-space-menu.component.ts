import {
  ChangeDetectionStrategy,
  Component,
  computed,
  inject,
} from '@angular/core';
import { RouterLink } from '@angular/router';
import { IonIcon } from '@ionic/angular/ion-icon';
import { IonItem } from '@ionic/angular/ion-item';
import { IonLabel } from '@ionic/angular/ion-label';
import { IonList } from '@ionic/angular/ion-list';
import { MenuController } from '@ionic/angular/menu-controller';
import { AuthMenuItemComponent } from '@sneat/auth-ui';
import {
  SpaceBaseComponent,
  SpaceComponentBaseParams,
  SpaceSelectorComponent,
} from '@sneat/space-components';
import { ClassName } from '@sneat/ui';
import { spaceMemberCopy } from './space-member-copy';

@Component({
  selector: 'splitus-space-menu',
  changeDetection: ChangeDetectionStrategy.OnPush,
  providers: [
    { provide: ClassName, useValue: 'SplitusSpaceMenuComponent' },
    SpaceComponentBaseParams,
  ],
  imports: [
    RouterLink,
    IonList,
    IonItem,
    IonIcon,
    IonLabel,
    SpaceSelectorComponent,
    AuthMenuItemComponent,
  ],
  template: `
    <ion-list>
      <ion-item class="sneat-pane-header">
        <sneat-space-selector
          [closeMenuOnSelection]="true"
          justify="space-between"
        />
      </ion-item>
      <ion-item
        button
        [routerLink]="spacePageUrl('bills')"
        routerDirection="root"
        (click)="closeMenu()"
      >
        <ion-icon name="receipt-outline" slot="start" />
        <ion-label>Bills</ion-label>
      </ion-item>
      <ion-item
        button
        [routerLink]="spacePageUrl('members')"
        routerDirection="root"
        (click)="closeMenu()"
      >
        <ion-icon name="people-outline" slot="start" />
        <ion-label>{{ $memberCopy().title }}</ion-label>
      </ion-item>
      <ion-item
        button
        lines="none"
        [routerLink]="spacePageUrl('invite/member')"
        routerDirection="forward"
        (click)="closeMenu()"
      >
        <ion-icon name="person-add-outline" slot="start" />
        <ion-label>{{ $memberCopy().inviteAction }}</ion-label>
      </ion-item>
      <sneat-auth-menu-item />
    </ion-list>
  `,
})
export class SplitusSpaceMenuComponent extends SpaceBaseComponent {
  private readonly menuController = inject(MenuController);
  protected readonly $memberCopy = computed(() =>
    spaceMemberCopy(this.$space()),
  );

  protected closeMenu(): void {
    this.menuController
      .close()
      .catch(this.errorLogger.logErrorHandler('Failed to close Splitus menu'));
  }
}
