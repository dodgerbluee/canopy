import { Injectable, inject } from '@angular/core';
import { SessionService } from './session';

/** What someone may do in the garden. Looking after the whole installation
 * is separate: see GardenUser.instanceAdmin. */
export type GardenRole = 'ADMIN' | 'MEMBER';
export const ROLE_NAMES: Record<GardenRole, string> = { ADMIN: 'Admin', MEMBER: 'User' };

export interface GardenPerson {
  id: string;
  username: string;
  displayName: string;
  role: GardenRole;
  avatar: string;
  instanceAdmin: boolean;
  primary: boolean;
  disabled: boolean;
}
/** Someone's connection to a sign-in provider. */
export interface ProviderConnection {
  providerId: string;
  provider: string;
  enabled: boolean;
  /** Null when it is from before this was recorded. */
  connectedAt: string | null;
  lastUsedAt: string | null;
}
export interface GardenUser extends GardenPerson {
  /** Optional, for people to read. Nobody signs in with it. */
  email: string;
  hasPassword: boolean;
  connections: ProviderConnection[];
  createdAt: string;
  lastLoginAt: string | null;
}
/** An account with only single sign-on has nothing to confirm a change with. */
export function askForPassword(user: GardenUser): string {
  return user.instanceAdmin
    ? 'Ask another instance admin to set a password for you, or run admin owner recover on the server.'
    : 'Ask an instance admin to set a password for you.';
}
export interface Invite {
  id: string;
  role: GardenRole;
  createdBy: string;
  expiresAt: string;
}
export interface InviteOffer {
  gardenName: string;
  role: GardenRole;
  invitedBy: string;
}
/** An account here that has the provider's username, waiting for its password. */
export interface ConnectOffer {
  username: string;
  provider: string;
}
export interface LogEntry {
  time: string;
  level: string;
  message: string;
  detail: string;
}
export interface SignInOptions {
  setupRequired: boolean;
  claimExisting?: boolean;
  /** One button each, in this order. */
  providers: OfferedProvider[];
}
export interface OfferedProvider {
  id: string;
  /** Its name in the link that starts signing in. */
  identifier: string;
  name: string;
}
export interface OIDCProviders {
  /** The same for every provider. */
  callbackUrl: string;
  providers: OIDCProvider[];
}
export interface OIDCProvider {
  id: string;
  displayName: string;
  issuer: string;
  clientId: string;
  /** False when the saved one cannot be read any more. */
  hasSecret: boolean;
  /** Separated by commas. */
  scopes: string;
  enabled: boolean;
  autoJoin: boolean;
  revision: number;
  /** How many people are connected, and how many of them have no other way in. */
  connected: number;
  stranded: number;
}
/** Works is null when only the address could be checked. */
export interface ProviderCheck {
  works: boolean | null;
  reason: string;
}
export interface UserDraft {
  username: string;
  displayName: string;
  email: string;
  role: GardenRole;
  disabled: boolean;
  password: string;
  instanceAdmin: boolean;
  /** Your own, when needsConfirming in admin/users.ts says so. */
  currentPassword: string;
}
export interface SetupDraft {
  username: string;
  displayName?: string;
  password: string;
  workspaceName: string;
  timezone: string;
  currency: string;
}

@Injectable({ providedIn: 'root' })
export class AccountsClient {
  private readonly session = inject(SessionService);
  async request<T>(path: string, method = 'GET', body?: unknown): Promise<T> {
    let response: Response;
    try {
      response = await fetch('/api/auth/' + path, {
        method,
        credentials: 'same-origin',
        headers: {
          'Content-Type': body instanceof Blob ? body.type : 'application/json',
          ...(this.session.info()?.csrfToken
            ? { 'X-CSRF-Token': this.session.info()!.csrfToken }
            : {}),
        },
        ...(body === undefined ? {} : { body: body instanceof Blob ? body : JSON.stringify(body) }),
      });
    } catch {
      throw new Error('Could not reach Canopy. Check your connection and try again.');
    }
    const data = await response.json().catch(() => null);
    if (!response.ok) {
      if (
        response.status === 401 &&
        this.session.state() === 'authed' &&
        data?.problems?.some(
          (p: { code?: string }) => p.code === 'UNAUTHENTICATED' || p.code === 'SESSION_EXPIRED',
        )
      )
        this.session.markExpired();
      throw new Error(
        data?.problems?.[0]?.message || 'This request could not be completed. Try again.',
      );
    }
    return data as T;
  }
}
