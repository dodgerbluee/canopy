import { TestBed } from '@angular/core/testing';
import type { GardenUser } from './accounts';
import { SessionService } from './session';

/** People for specs. Never imported by the app itself. */
export const MEMBER: GardenUser = {
  id: 'member',
  username: 'helper',
  displayName: 'Helper',
  email: '',
  role: 'MEMBER',
  instanceAdmin: false,
  disabled: false,
  primary: false,
  hasPassword: true,
  oidcLinked: false,
  avatar: '',
  createdAt: '2026-11-01T12:00:00Z',
  lastLoginAt: null,
};
export const OWNER: GardenUser = {
  ...MEMBER,
  id: 'owner',
  username: 'owner',
  displayName: 'Robin',
  role: 'ADMIN',
  instanceAdmin: true,
  primary: true,
  lastLoginAt: '2026-12-01T12:00:00Z',
};
export function signInAs(user: GardenUser): void {
  const session = TestBed.inject(SessionService);
  session.state.set('authed');
  session.info.set({
    workspaceId: 'w1',
    expiresAt: '2027-01-02T00:00:00Z',
    csrfToken: 'c',
    user,
  });
}
