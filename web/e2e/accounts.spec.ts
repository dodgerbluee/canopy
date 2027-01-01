import { expect, test, type Page } from '@playwright/test';
import AxeBuilder from '@axe-core/playwright';

const PASSWORD = 'auth-e2e-passphrase';
const HELPER_PASSWORD = 'helper-e2e-passphrase';
const SHOTS = '../.artifacts/agents/HOUSE01/accounts';

async function clean(page: Page, name: string): Promise<void> {
  expect((await new AxeBuilder({ page }).analyze()).violations).toEqual([]);
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  await page.screenshot({ path: `${SHOTS}/${name}.png`, fullPage: true });
}
const menu = (page: Page) =>
  page.getByRole('button', { name: /^Account menu for/ }).filter({ visible: true });
async function signOut(page: Page): Promise<void> {
  await menu(page).click();
  await page.getByRole('menuitem', { name: 'Sign out' }).click();
  await expect(page).toHaveURL(/\/login/);
}
async function signIn(page: Page, password: string): Promise<void> {
  await page.getByLabel('Username', { exact: true }).fill('helper');
  await page.getByLabel('Password', { exact: true }).fill(password);
  await page.getByRole('button', { name: 'Sign in', exact: true }).click();
  await expect(page.getByRole('heading', { name: 'Your garden today' })).toBeVisible();
}

/** One installation from empty to three people, each with what their role allows. */
test('setup → invite → roles → admin → what a user may not do', async ({ page, browser }) => {
  const options = await page.request.get('/api/auth/options');
  expect(
    (await options.json()).setupRequired,
    'This suite requires a disposable EMPTY installation.',
  ).toBe(true);
  await page.goto('/');
  await expect(page).toHaveURL(/\/setup$/);
  await expect(page.getByRole('heading', { name: 'Create your account' })).toBeVisible();
  await clean(page, 'setup');
  await page.getByLabel('Username', { exact: true }).fill('gardenadmin');
  await page.getByLabel('Password', { exact: true }).fill(PASSWORD);
  await page.getByLabel('Confirm password', { exact: true }).fill(PASSWORD);
  await page.locator('.garden-preferences summary').click();
  await page.getByLabel('Timezone', { exact: true }).fill('America/Chicago');
  await page.getByRole('button', { name: 'Create account' }).click();
  await expect(page.getByRole('heading', { name: 'Your garden today' })).toBeVisible();

  // ── a picture and a name, seen in the menu at once ───────────────────────
  await menu(page).click();
  await page.getByRole('menuitem', { name: 'Settings' }).click();
  await page.getByRole('link', { name: 'Account', exact: true }).click();
  await page.getByRole('button', { name: 'Edit profile' }).click();
  const profile = page.getByRole('dialog', { name: 'Edit profile' });
  await profile.getByLabel('Email (optional)').fill('robin@example.com');
  await profile.getByRole('button', { name: 'Save profile' }).click();
  await expect(profile.getByRole('alert')).toContainText('current password');
  await profile.getByLabel('Current password').fill(PASSWORD);
  await profile.getByRole('button', { name: 'Save profile' }).click();
  await expect(menu(page)).toHaveAccessibleName('Account menu for gardenadmin');
  await page.locator('avatar-picker input[type=file]').setInputFiles('e2e/fixtures/receipt.png');
  await page.getByRole('button', { name: 'Use this photo' }).click();
  await expect(menu(page).locator('img')).toHaveAttribute('src', /\/api\/auth\/avatars\//);
  await expect(page.getByText('robin@example.com')).toBeVisible();
  await clean(page, 'account');

  // ── which release this is, linked to its notes ───────────────────────────
  await menu(page).click();
  const version = page.getByRole('menuitem').last();
  await expect(version).toHaveAccessibleName(/^Version (dev|\d+\.\d+\.\d+.*), release notes$/);
  await expect(version).toHaveAttribute('href', /\/dodgerbluee\/canopy\/releases$/);
  await page.keyboard.press('End');
  await expect(version).toBeFocused();
  await page.keyboard.press('ArrowUp');
  await expect(page.getByRole('menuitem', { name: 'Canopy on GitHub' })).toBeFocused();
  await page.keyboard.press('Escape');

  // ── everything recorded here can be taken away ───────────────────────────
  await page.getByRole('link', { name: 'Your data', exact: true }).click();
  await expect(page.getByText('holds the garden')).toBeVisible();
  await page.getByRole('button', { name: 'Export garden' }).click();
  const download = page.waitForEvent('download');
  await page.getByRole('link', { name: 'Download export' }).click({ timeout: 60_000 });
  expect((await download).suggestedFilename()).toMatch(/^canopy-export-.*\.tar$/);
  await clean(page, 'your-data');

  // ── an invite, opened by someone else in their own browser ───────────────
  await page.getByRole('link', { name: 'People', exact: true }).click();
  await page.getByRole('button', { name: 'Invite someone' }).click();
  const invite = page.getByRole('dialog', { name: 'Invite someone' });
  await clean(page, 'invite-dialog');
  await invite.getByRole('button', { name: 'Create link' }).click();
  const link = await invite.getByLabel('Invite link').inputValue();
  await invite.getByRole('button', { name: 'Done' }).click();

  const theirs = await browser.newContext({ viewport: { width: 390, height: 844 } });
  const helper = await theirs.newPage();
  await helper.goto(link);
  await expect(helper.getByRole('heading', { name: 'You’re invited' })).toBeVisible();
  await expect(helper.getByText('gardenadmin invited you')).toBeVisible();
  await clean(helper, 'invite-page-phone');
  await helper.getByLabel('Username').fill('helper');
  await helper.getByLabel('Password').fill(HELPER_PASSWORD);
  await helper.getByRole('button', { name: 'Join the garden' }).click();
  await expect(helper.getByRole('heading', { name: 'Your garden today' })).toBeVisible();
  const late = await (await browser.newContext()).newPage();
  await late.goto(link);
  await expect(late.getByRole('alert')).toBeVisible();
  await expect(late.getByLabel('Username')).toHaveCount(0);

  // ── a user sees people, but cannot change them or reach Admin ────────────
  await helper.goto('/settings/people');
  await expect(helper.getByText('gardenadmin').first()).toBeVisible();
  await expect(helper.getByRole('button', { name: 'Invite someone' })).toHaveCount(0);
  await clean(helper, 'people-as-user-phone');
  await helper.goto('/admin/users');
  await expect(helper).toHaveURL(/\/settings\/garden$/);
  for (const path of ['users', 'oidc/providers', 'logs'])
    expect((await helper.request.get('/api/auth/' + path)).status(), path).toBe(403);

  // ── the garden's admin role gives setup, and still not Admin ─────────────
  await page.reload();
  await page.getByLabel('Role of helper').selectOption('ADMIN');
  await page.getByRole('button', { name: 'Make admin' }).click();
  await expect(page.getByText('helper is now an admin.')).toBeVisible();
  await clean(page, 'people');
  // Other access means signing in again, then an old address still leads on.
  await helper.goto('/');
  await expect(helper).toHaveURL(/\/login/);
  await signIn(helper, HELPER_PASSWORD);
  await helper.goto('/settings/ai');
  await expect(helper).toHaveURL(/\/settings\/integrations$/);
  await expect(helper.getByRole('button', { name: 'Add connection' })).toBeVisible();
  await menu(helper).click();
  await expect(helper.getByRole('menuitem', { name: 'Admin' })).toHaveCount(0);

  // ── Admin: users, sign-in, logs ──────────────────────────────────────────
  await menu(page).click();
  await page.getByRole('menuitem', { name: 'Admin' }).click();
  await expect(page.getByRole('heading', { level: 1, name: 'Admin' })).toBeVisible();
  await clean(page, 'admin-users');
  await page.getByRole('button', { name: /^gardenadmin/ }).click();
  const self = page.getByRole('dialog', { name: 'gardenadmin' });
  await self.getByLabel('Instance admin').uncheck();
  await self.getByRole('button', { name: 'Save user' }).click();
  await expect(self.getByRole('alert')).toBeVisible();
  await clean(page, 'admin-user-refused');
  await self.getByRole('button', { name: 'Cancel', exact: true }).click();
  await page.getByRole('button', { name: 'Discard changes', exact: true }).click();

  await page.getByRole('button', { name: /^helper/ }).click();
  const edit = page.getByRole('dialog', { name: 'helper' });
  await edit.getByLabel('New password').fill('reset-by-the-admin');
  await edit.getByLabel('Your current password').fill('not-my-password');
  await edit.getByRole('button', { name: 'Save user' }).click();
  await expect(edit.getByRole('alert')).toContainText('not right');
  await clean(page, 'admin-user-confirm');
  await edit.getByLabel('Your current password').fill(PASSWORD);
  await edit.getByRole('button', { name: 'Save user' }).click();
  await expect(edit).toBeHidden();
  await helper.goto('/');
  await expect(helper).toHaveURL(/\/login/);

  await page.getByRole('link', { name: 'Sign-in', exact: true }).click();
  await page.getByRole('button', { name: 'Add provider' }).click();
  const provider = page.getByRole('dialog', { name: 'Add provider' });
  await expect(provider.getByRole('code')).toHaveText(/\/api\/auth\/oidc\/callback$/);
  await expect(provider.getByLabel('Client secret')).toHaveAttribute('type', 'password');
  await clean(page, 'admin-provider');
  await provider.getByLabel('Address', { exact: true }).fill('http://auth.example.com');
  await provider.getByRole('button', { name: 'Test', exact: true }).click();
  await expect(provider.getByText('Enter the issuer address')).toContainText('https://');
  await clean(page, 'admin-provider-problem');
  await provider.getByRole('button', { name: 'Cancel', exact: true }).click();
  await page.getByRole('button', { name: 'Discard changes', exact: true }).click();
  // Turned off, so this also works where the address is not HTTPS.
  for (const name of ['Home login', 'Work']) {
    await page.getByRole('button', { name: 'Add provider' }).click();
    await provider.getByLabel('Address', { exact: true }).fill('https://auth.example.com/');
    await provider.getByLabel('Client ID').fill(name);
    await provider.getByLabel('Client secret').fill('made-up');
    await provider.getByLabel('Name on the button').fill(name);
    await provider.getByLabel('Your current password').fill(PASSWORD);
    await provider.getByLabel('On', { exact: false }).last().uncheck();
    await provider.getByRole('button', { name: 'Add provider' }).click();
    await expect(page.getByRole('button', { name: 'Edit ' + name })).toBeVisible();
  }
  await clean(page, 'admin-sign-in');
  await page.getByRole('button', { name: 'Remove Home login' }).click();
  const removing = page.getByRole('dialog', { name: 'Remove Home login?' });
  await expect(removing.getByText('Nobody is connected to it.')).toBeVisible();
  await removing.getByRole('button', { name: 'Remove provider' }).click();
  await expect(page.getByRole('button', { name: 'Edit Home login' })).toHaveCount(0);
  await expect(page.getByRole('button', { name: 'Edit Work' })).toBeVisible();
  await page.getByRole('link', { name: 'Logs', exact: true }).click();
  await expect(page.getByRole('list', { name: /Log messages/ })).toBeVisible();
  await clean(page, 'admin-logs');

  // ── the new password works, and changing it asks for the old one ─────────
  await signIn(helper, 'reset-by-the-admin');
  await helper.goto('/settings/account');
  await helper.getByRole('button', { name: 'Change password', exact: true }).click();
  const password = helper.getByRole('dialog', { name: 'Change your password' });
  await password.getByLabel('Current password', { exact: true }).fill('incorrect-password');
  await password.getByLabel('New password', { exact: true }).fill('updated-passphrase');
  await password.getByLabel('Confirm password', { exact: true }).fill('updated-passphrase');
  await password.getByRole('button', { name: 'Change password', exact: true }).click();
  await expect(password.getByRole('alert')).toBeVisible();
  await password.getByLabel('Current password', { exact: true }).fill('reset-by-the-admin');
  await password.getByRole('button', { name: 'Change password', exact: true }).click();
  await expect(password).toBeHidden();

  // ── removed people are out, and nothing they did is lost ─────────────────
  await page.goto('/settings/people');
  await page.getByRole('button', { name: 'Remove helper' }).click();
  await page
    .getByRole('dialog', { name: 'Remove helper?' })
    .getByRole('button', { name: 'Remove person', exact: true })
    .click();
  await expect(page.getByText('helper was removed.')).toBeVisible();
  await helper.goto('/');
  await expect(helper).toHaveURL(/\/login/);
  await signOut(page);
});
