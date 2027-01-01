import { ChangeDetectionStrategy, Component, input, output } from '@angular/core';
import { DatePipe } from '@angular/common';
import type { ProviderConnection } from './accounts';

/** The sign-in providers someone is connected to, one row each. On phones a row
 * stacks, with the column names beside the values. The roles keep it a table for
 * screen readers then, too. */
@Component({
  selector: 'connections-table',
  imports: [DatePipe],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `<table role="table" [attr.aria-label]="label()">
    <thead role="rowgroup">
      <tr role="row">
        <th role="columnheader" scope="col">Provider</th>
        <th role="columnheader" scope="col">Connected</th>
        <th role="columnheader" scope="col">Last used</th>
        @if (action()) {
          <td role="cell"></td>
        }
      </tr>
    </thead>
    <tbody role="rowgroup">
      @for (c of connections(); track c.providerId) {
        <tr role="row">
          <th role="rowheader" scope="row">
            <span class="name"
              >{{ c.provider }}
              @if (!c.enabled) {
                <span class="badge">Off</span>
              }
            </span>
          </th>
          <td role="cell" data-label="Connected">
            {{ c.connectedAt ? (c.connectedAt | date: 'MMM d, y') : 'Before this was recorded' }}
          </td>
          <td role="cell" data-label="Last used">
            {{ c.lastUsedAt ? (c.lastUsedAt | date: 'MMM d, y, h:mm a') : 'Not yet' }}
          </td>
          @if (action()) {
            <td role="cell" class="action">
              <button
                type="button"
                class="btn"
                [attr.aria-label]="'Disconnect ' + c.provider"
                [disabled]="disabled()"
                (click)="disconnect.emit(c)"
              >
                Disconnect
              </button>
            </td>
          }
        </tr>
      }
    </tbody>
  </table>`,
  styles: `
    :host {
      display: block;
    }
    table {
      width: 100%;
      border-collapse: collapse;
      font-size: var(--fs-small);
      line-height: var(--lh-small);
      text-align: left;
    }
    tr {
      border-bottom: 1px solid var(--border-decorative);
    }
    :is(th, td) {
      padding: var(--sp-2) var(--sp-4) var(--sp-2) 0;
      overflow-wrap: anywhere;
    }
    thead th {
      color: var(--text-muted);
      font-size: var(--fs-caption);
      font-weight: 400;
    }
    tbody th {
      font-weight: 650;
    }
    .name {
      display: flex;
      flex-wrap: wrap;
      align-items: center;
      gap: 2px var(--sp-2);
    }
    .action {
      width: 1%;
      padding-right: 0;
      text-align: right;
    }
    @media (max-width: 600px) {
      thead {
        display: none;
      }
      :is(table, tbody, tr, th, td) {
        display: block;
      }
      tr {
        padding: var(--sp-3) 0;
      }
      :is(th, td) {
        padding: 2px 0;
      }
      td[data-label] {
        display: flex;
        justify-content: space-between;
        gap: var(--sp-4);
        text-align: right;
      }
      td[data-label]::before {
        content: attr(data-label);
        flex: none;
        color: var(--text-muted);
      }
      .action {
        width: auto;
        padding-top: var(--sp-2);
        text-align: left;
      }
    }
  `,
})
export class ConnectionsTable {
  readonly connections = input.required<ProviderConnection[]>();
  readonly label = input('Single sign-on');
  /** Whether each row has its Disconnect button, and whether that works. */
  readonly action = input(true);
  readonly disabled = input(false);
  readonly disconnect = output<ProviderConnection>();
}
