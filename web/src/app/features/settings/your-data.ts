import {
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
  computed,
  inject,
  signal,
  viewChild,
} from '@angular/core';
import { DatePipe } from '@angular/common';
import { FormsModule } from '@angular/forms';
import { Router } from '@angular/router';
import { ExportJobDocument, RequestExportDocument } from '@canopy/contracts';
import { AccountsClient, askForPassword } from '../../core/auth/accounts';
import { SessionService } from '../../core/auth/session';
import { GraphQLClient } from '../../core/graphql/client';
import { UiEntryDialog } from '../../ui/entry-dialog';
import { UiReveal } from '../../ui/reveal';
import { UiSetting } from '../../ui/setting';
import { UiToasts } from '../../ui/toast';
import { resultData } from '../calendar/calendar-data';
import { message, throwProblems } from '../garden/watch-data';

const POLL_MS = 2000;

/** Taking the garden's records with you, and leaving. */
@Component({
  selector: 'your-data',
  imports: [DatePipe, FormsModule, UiEntryDialog, UiReveal, UiSetting],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `<section class="settings-section" aria-labelledby="data-h">
      <div class="section-head"><h2 id="data-h">Your data</h2></div>
      @if (admin()) {
        <ui-setting
          title="Export the garden"
          detail="Every plant, note, purchase and photo in one .tar file, as JSON, CSV and images. It is yours to keep or use elsewhere; Canopy cannot load it back in."
        >
          @if (ready(); as r) {
            <p detail role="status">
              Your export is ready{{
                r.expiresAt ? ' until ' + (r.expiresAt | date: 'MMM d, h:mm a') : ''
              }}.
            </p>
          } @else if (exporting()) {
            <p detail role="status">
              Preparing your export. A garden with many photos takes a few minutes.
            </p>
          }
          @if (ready(); as r) {
            <a class="btn btn-primary" [href]="'/api/exports/' + r.id + '/download'" download>
              Download export
            </a>
          } @else {
            <button type="button" class="btn" [disabled]="exporting()" (click)="exportGarden()">
              {{ exporting() ? 'Preparing…' : 'Export garden' }}
            </button>
          }
        </ui-setting>
      } @else {
        <ui-setting
          title="Export the garden"
          detail="An admin of this garden can export it. The file also holds how AI and sensors are set up."
        />
      }
      @if (error()) {
        <p class="field-error" role="alert">{{ error() }}</p>
      }
      <ui-setting title="Delete your account" [detail]="leaving()">
        @if (!me()?.primary && me()?.hasPassword) {
          <button type="button" class="btn btn-danger" (click)="ask()">Delete account</button>
        }
      </ui-setting>
    </section>

    <ui-entry-dialog
      #entry
      [open]="asking()"
      title="Delete your account?"
      description="This cannot be undone. You are signed out everywhere. What you recorded stays in the garden."
      size="compact"
      [busy]="busy()"
      (dismissed)="close()"
    >
      <form class="form" (ngSubmit)="remove()">
        <label for="delete-password"
          >Current password<input
            id="delete-password"
            class="input"
            type="password"
            name="currentPassword"
            autocomplete="current-password"
            required
            [(ngModel)]="password"
            [disabled]="busy()"
        /></label>
        @if (formError()) {
          <p class="field-error" role="alert">{{ formError() }}</p>
        }
        <div class="form-actions">
          <button type="button" class="btn" [disabled]="busy()" (click)="entry.requestClose()">
            Cancel
          </button>
          <button type="submit" class="btn btn-danger" [disabled]="busy()">
            {{ busy() ? 'Deleting…' : 'Delete account' }}
          </button>
        </div>
      </form>
    </ui-entry-dialog>`,
})
export class YourData {
  private readonly gql = inject(GraphQLClient);
  private readonly api = inject(AccountsClient);
  private readonly session = inject(SessionService);
  private readonly router = inject(Router);
  private readonly toasts = inject(UiToasts);
  private readonly abort = new AbortController();
  private readonly entry = viewChild<UiEntryDialog>('entry');
  readonly exporting = signal(false);
  readonly ready = signal<{ id: string; expiresAt: string | null } | null>(null);
  readonly error = signal('');
  readonly formError = signal('');
  readonly asking = signal(false);
  readonly busy = signal(false);
  password = '';
  protected readonly me = computed(() => this.session.info()?.user);
  protected readonly admin = computed(() => this.me()?.role === 'ADMIN');
  protected readonly leaving = computed(() => {
    const me = this.me();
    if (me?.primary)
      return 'Yours is the first account and holds the garden, so it cannot be deleted.';
    if (me && !me.hasPassword) return 'Deleting it takes a password. ' + askForPassword(me);
    return 'Removes your sign-in, name and photo. What you recorded stays in the garden.';
  });

  constructor() {
    inject(DestroyRef).onDestroy(() => {
      this.abort.abort();
      this.password = '';
    });
  }
  async exportGarden(): Promise<void> {
    if (this.exporting()) return;
    this.exporting.set(true);
    this.error.set('');
    const { signal } = this.abort;
    try {
      const r = resultData(await this.gql.mutate(RequestExportDocument, {}, signal)).requestExport;
      throwProblems(r.problems);
      const id = r.exportJob?.id;
      if (!id) throw new Error('The export did not start. Try again.');
      while (!signal.aborted) {
        const job = resultData(await this.gql.query(ExportJobDocument, { id }, signal)).exportJob;
        if (job?.state === 'READY') {
          this.ready.set({ id, expiresAt: job.expiresAt });
          return;
        }
        if (job?.state !== 'QUEUED' && job?.state !== 'RUNNING')
          throw new Error('The export did not finish. Try again, or check the server logs.');
        await new Promise((done) => setTimeout(done, POLL_MS));
      }
    } catch (e) {
      if (!signal.aborted) this.error.set(message(e, 'The garden could not be exported.'));
    } finally {
      this.exporting.set(false);
    }
  }
  ask(): void {
    this.password = '';
    this.formError.set('');
    this.asking.set(true);
  }
  close(): void {
    this.asking.set(false);
    this.password = '';
  }
  async remove(): Promise<void> {
    if (this.busy()) return;
    if (!this.password) {
      this.formError.set('Enter your current password.');
      return;
    }
    this.busy.set(true);
    this.formError.set('');
    try {
      await this.api.request('me', 'DELETE', { currentPassword: this.password });
      this.entry()?.markPristine();
      this.close();
      await this.session.logout();
      this.toasts.ok('Your account was deleted.');
      await this.router.navigateByUrl('/login');
    } catch (e) {
      this.formError.set((e as Error).message);
    } finally {
      this.busy.set(false);
    }
  }
}
