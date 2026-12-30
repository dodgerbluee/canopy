import {
  ChangeDetectionStrategy,
  Component,
  ElementRef,
  Injector,
  afterNextRender,
  computed,
  inject,
  signal,
  viewChild,
} from '@angular/core';
import { DatePipe } from '@angular/common';
import { FormsModule } from '@angular/forms';
import {
  AccountsClient,
  ROLE_NAMES,
  type GardenPerson,
  type GardenRole,
  type Invite,
} from '../../core/auth/accounts';
import { SessionService } from '../../core/auth/session';
import { refocus } from '../../ui/a11y';
import { UiAvatar } from '../../ui/avatar';
import { UiConfirm } from '../../ui/confirm';
import { UiEntryDialog } from '../../ui/entry-dialog';
import { UiIcon } from '../../ui/icon';
import { UiSetting } from '../../ui/setting';
import { UiToasts } from '../../ui/toast';

/** Who is in the garden and what they may do. Everyone can look; the garden's
 * admins invite, change roles and remove. */
@Component({
  selector: 'people-settings',
  imports: [DatePipe, FormsModule, UiAvatar, UiConfirm, UiEntryDialog, UiIcon, UiSetting],
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './people.html',
})
export class PeopleSettings {
  private readonly api = inject(AccountsClient);
  private readonly session = inject(SessionService);
  private readonly toasts = inject(UiToasts);
  private readonly injector = inject(Injector);
  private readonly heading = viewChild<ElementRef<HTMLElement>>('heading');
  private readonly linkField = viewChild<ElementRef<HTMLInputElement>>('field');
  private readonly inviteDialog = viewChild<UiEntryDialog>('inviteDialog');
  protected readonly roles = ROLE_NAMES;
  protected readonly roleChoices: { value: GardenRole; detail: string }[] = [
    {
      value: 'MEMBER',
      detail: 'Sees and updates everything in the garden: plants, photos, care, plans, purchases.',
    },
    {
      value: 'ADMIN',
      detail: 'Also invites people, renames the garden and sets up soil sensors, AI and agents.',
    },
  ];
  readonly people = signal<GardenPerson[] | null>(null);
  readonly invites = signal<Invite[]>([]);
  readonly error = signal('');
  readonly formError = signal('');
  readonly busy = signal(false);
  readonly inviting = signal(false);
  readonly link = signal('');
  readonly stepping = signal(false);
  readonly removing = signal<GardenPerson | null>(null);
  readonly revoking = signal<Invite | null>(null);
  role: GardenRole = 'MEMBER';
  protected readonly me = computed(() => this.session.info()?.user);
  protected readonly admin = computed(() => this.me()?.role === 'ADMIN');

  constructor() {
    void this.load();
  }
  /** The server decides; this only hides controls that it would refuse. */
  protected editable(p: GardenPerson): boolean {
    return this.admin() && (!p.instanceAdmin || !!this.me()?.instanceAdmin);
  }
  async load(): Promise<void> {
    this.error.set('');
    try {
      const d = await this.api.request<{ people: GardenPerson[]; invites: Invite[] }>('garden');
      this.people.set(d.people);
      this.invites.set(d.invites);
    } catch (e) {
      this.error.set((e as Error).message);
    }
  }
  /** Runs one change, then shows what the server now has, refused or not. */
  private async change(work: () => Promise<unknown>, done: string, close: () => void) {
    if (this.busy()) return;
    this.busy.set(true);
    this.formError.set('');
    try {
      await work();
      close();
      this.toasts.ok(done);
      await this.load();
      afterNextRender(() => refocus(this.heading()?.nativeElement), { injector: this.injector });
    } catch (e) {
      this.formError.set((e as Error).message);
      if (!this.removing() && !this.revoking() && !this.stepping()) {
        this.toasts.error((e as Error).message);
        await this.load();
      }
    } finally {
      this.busy.set(false);
    }
  }
  /** The list keeps showing what the server has until it has agreed. */
  protected pick(p: GardenPerson, field: HTMLSelectElement): void {
    const role = field.value as GardenRole;
    field.value = p.role;
    if (p.id === this.me()?.id && role === 'MEMBER') {
      this.formError.set('');
      this.stepping.set(true);
    } else void this.setRole(p, role);
  }
  stepDown(): Promise<void> {
    const me = this.people()!.find((p) => p.id === this.me()?.id)!;
    return this.setRole(me, 'MEMBER');
  }
  setRole(p: GardenPerson, role: GardenRole): Promise<void> {
    return this.change(
      async () => {
        await this.api.request('garden/people/' + p.id, 'PUT', { role });
        if (p.id === this.me()?.id) await this.session.refresh();
      },
      `${p.displayName} is now ${role === 'ADMIN' ? 'an admin' : 'a user'}.`,
      () => this.stepping.set(false),
    );
  }
  remove(): Promise<void> {
    const p = this.removing()!;
    return this.change(
      () => this.api.request('garden/people/' + p.id, 'DELETE'),
      `${p.displayName} was removed.`,
      () => this.removing.set(null),
    );
  }
  revoke(): Promise<void> {
    return this.change(
      () => this.api.request('garden/invites/' + this.revoking()!.id, 'DELETE'),
      'Invite canceled.',
      () => this.revoking.set(null),
    );
  }
  invite(): void {
    this.role = 'MEMBER';
    this.link.set('');
    this.formError.set('');
    this.inviting.set(true);
  }
  async createLink(): Promise<void> {
    this.busy.set(true);
    this.formError.set('');
    try {
      const { token } = await this.api.request<{ token: string }>('garden/invites', 'POST', {
        role: this.role,
      });
      this.inviteDialog()?.markPristine();
      this.link.set(`${location.origin}/invite#${token}`);
      afterNextRender(() => this.linkField()?.nativeElement.select(), { injector: this.injector });
      void this.load();
    } catch (e) {
      this.formError.set((e as Error).message);
    } finally {
      this.busy.set(false);
    }
  }
  async copyLink(field: HTMLInputElement): Promise<void> {
    try {
      await navigator.clipboard.writeText(this.link());
      this.toasts.ok('Link copied.');
    } catch {
      // Plain HTTP has no clipboard access; select it so a key press can copy.
      field.select();
      this.toasts.error('Copy did not work here. The link is selected: copy it yourself.');
    }
  }
}
