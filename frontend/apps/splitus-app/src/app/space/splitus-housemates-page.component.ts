import {
  ChangeDetectionStrategy,
  Component,
  computed,
  inject,
  signal,
} from '@angular/core';
import { RouterLink } from '@angular/router';
import { IonBackButton } from '@ionic/angular/ion-back-button';
import { IonButton } from '@ionic/angular/ion-button';
import { IonButtons } from '@ionic/angular/ion-buttons';
import { IonContent } from '@ionic/angular/ion-content';
import { IonHeader } from '@ionic/angular/ion-header';
import { IonIcon } from '@ionic/angular/ion-icon';
import { IonMenuButton } from '@ionic/angular/ion-menu-button';
import { IonNote } from '@ionic/angular/ion-note';
import { IonTitle } from '@ionic/angular/ion-title';
import { IonToolbar } from '@ionic/angular/ion-toolbar';
import {
  CONTACTUS_SPACE_SERVICE,
  IContactWithBrief,
  RoleSpaceMember,
} from '@sneat/extension-contactus-contract';
import { MembersListComponent } from '@sneat/extension-contactus-ui';
import { SpaceBaseComponent } from '@sneat/space-components';
import { ClassName } from '@sneat/ui';
import {
  catchError,
  concat,
  defer,
  map,
  Observable,
  of,
  switchMap,
} from 'rxjs';
import { spaceMemberCopy } from './space-member-copy';

export function selectSpaceMembers(
  contacts: readonly IContactWithBrief[],
): readonly IContactWithBrief[] {
  return contacts.filter((contact) =>
    contact.brief?.roles?.includes(RoleSpaceMember),
  );
}

export interface SpaceMembersLoadState {
  readonly members?: readonly IContactWithBrief[];
  readonly error?: string;
}

export function watchSpaceMembers(
  spaceIDs: Observable<string | undefined>,
  watchContactBriefs: (
    spaceID: string,
  ) => Observable<readonly IContactWithBrief[]>,
): Observable<SpaceMembersLoadState> {
  return spaceIDs.pipe(
    switchMap((spaceID) =>
      concat(
        of({}),
        spaceID
          ? defer(() => watchContactBriefs(spaceID)).pipe(
              map((contacts) => ({
                members: selectSpaceMembers(contacts),
              })),
              catchError((error: unknown) =>
                of({
                  error:
                    error instanceof Error
                      ? error.message
                      : 'We could not load the members.',
                }),
              ),
            )
          : of({ members: [] }),
      ),
    ),
  );
}

@Component({
  selector: 'splitus-housemates-page',
  changeDetection: ChangeDetectionStrategy.OnPush,
  providers: [
    { provide: ClassName, useValue: 'SplitusHousematesPageComponent' },
  ],
  imports: [
    RouterLink,
    IonHeader,
    IonToolbar,
    IonButtons,
    IonBackButton,
    IonMenuButton,
    IonTitle,
    IonContent,
    IonButton,
    IonIcon,
    IonNote,
    MembersListComponent,
  ],
  template: `
    <ion-header>
      <ion-toolbar color="light">
        <ion-buttons slot="start">
          <ion-back-button [defaultHref]="spacePageUrl('bills')" />
        </ion-buttons>
        <ion-title>{{ $memberCopy().title }}</ion-title>
        <ion-buttons slot="end">
          <ion-menu-button />
        </ion-buttons>
      </ion-toolbar>
    </ion-header>
    <ion-content class="ion-padding">
      <ion-buttons>
        <ion-button
          color="primary"
          fill="solid"
          [routerLink]="spacePageUrl('invite/member')"
        >
          <ion-icon name="person-add-outline" slot="start" />
          {{ $memberCopy().inviteAction }}
        </ion-button>
        <ion-button fill="outline" [routerLink]="spacePageUrl('new-member')">
          <ion-icon name="add-outline" slot="start" />
          Add member
        </ion-button>
      </ion-buttons>
      @if ($error(); as error) {
        <ion-note color="danger">{{ error }}</ion-note>
      } @else if ($members(); as members) {
        <sneat-members-list [$space]="$space()" [$members]="members" />
      } @else {
        <ion-note color="medium">Loading members…</ion-note>
      }
    </ion-content>
  `,
})
export class SplitusHousematesPageComponent extends SpaceBaseComponent {
  private readonly contactusSpace = inject(CONTACTUS_SPACE_SERVICE);
  protected readonly $members = signal<
    readonly IContactWithBrief[] | undefined
  >(undefined);
  protected readonly $error = signal<string | undefined>(undefined);
  protected readonly $memberCopy = computed(() =>
    spaceMemberCopy(this.$space()),
  );

  constructor() {
    super();
    watchSpaceMembers(this.spaceIDChanged$, (spaceID) =>
      this.contactusSpace.watchContactBriefs(spaceID),
    )
      .pipe(this.takeUntilDestroyed())
      .subscribe((state) => {
        this.$members.set(state.members);
        this.$error.set(state.error);
      });
  }
}
