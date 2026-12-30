import { careDay } from './care-day';
import AxeBuilder from '@axe-core/playwright';
import { expect, test, type Locator } from '@playwright/test';

/** T28 acceptance journey: the Today dashboard composes due work, journal
 * lines and conditions from ONE bounded read. Seed a plan through the API,
 * complete a real occurrence, and watch the plant's journal tab show the
 * atomically created activity. Also pins the initial-load budget: the
 * dashboard is one composition, not a query scatter. Runs after the
 * empty-state specs because it creates plants (see playwright.e2e.config.ts). */

const PASSPHRASE = process.env.E2E_PASSPHRASE ?? 'e2e-dev-passphrase';

const iso = (d: Date) => d.toISOString().slice(0, 10);
const TODAY = new Date();
const day = (offset: number) => iso(new Date(TODAY.getTime() + offset * 86_400_000));
const WEEKDAYS = ['SUNDAY', 'MONDAY', 'TUESDAY', 'WEDNESDAY', 'THURSDAY', 'FRIDAY', 'SATURDAY'];
const TODAY_WD = WEEKDAYS[TODAY.getUTCDay()];

async function signIn(page: import('@playwright/test').Page): Promise<void> {
  await page.goto('/');
  await page.getByLabel('Password').fill(PASSPHRASE);
  await page.getByRole('button', { name: 'Sign in' }).click();
  await expect(page.getByRole('heading', { level: 1, name: 'Your garden today' })).toBeVisible();
}

/** Seed source → published profile (daily water ACTION + daily inspect
 * CHECK) → plant → plan, all through the real API on the signed-in session.
 * Returns the plant id for the journal-tab leg. */
async function seedPlan(page: import('@playwright/test').Page): Promise<string> {
  return page.evaluate(
    async ([weekday, reviewedOn]) => {
      const csrf = (await (await fetch('/api/auth/session')).json()).csrfToken as string;
      const gql = async (query: string, variables: unknown) => {
        const res = await fetch('/api/graphql', {
          method: 'POST',
          credentials: 'same-origin',
          headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': csrf },
          body: JSON.stringify({ query, variables }),
        });
        const json = (await res.json()) as {
          data?: Record<string, any>;
          errors?: unknown[];
        };
        if (json.errors?.length) throw new Error(JSON.stringify(json.errors));
        return json.data!;
      };
      const probs = (v: any) => {
        const p = (v.problems ?? []) as { code: string; message: string }[];
        if (p.length) throw new Error(JSON.stringify(p));
      };

      const src = await gql(
        `mutation ($input: CreateSourceInput!) {
          createSource(input: $input) { source { currentVersion { id } } problems { code message } }
        }`,
        {
          input: {
            kind: 'OWNER_NOTE',
            title: 'E2E today notes',
            citation: 'E2E Owner Note, 2026',
            summary: 'Journey-local care guidance.',
            retrievedOn: reviewedOn,
          },
        },
      );
      probs(src.createSource);
      const versionId = src.createSource.source.currentVersion.id as string;

      const draft = await gql(
        `mutation ($input: CreateCareProfileDraftInput!) {
          createCareProfileDraft(input: $input) { profile { id revision } problems { code field message } }
        }`,
        {
          input: {
            category: 'OTHER',
            species: 'E2E Today Fern',
            environment: { situations: ['INDOOR'], hemispheres: ['NORTHERN'] },
            rules: [
              {
                ruleKey: 'water',
                kind: 'ACTION',
                activityKind: 'WATER',
                recurrence: { weeklyDays: { weekdays: [weekday] } },
                guidanceText: 'Keep evenly moist, never soggy.',
                sourceVersionIds: [versionId],
              },
              {
                ruleKey: 'inspect',
                kind: 'CHECK',
                recurrence: { weeklyDays: { weekdays: [weekday] } },
                guidanceText: 'Check frond undersides for scale.',
                sourceVersionIds: [versionId],
              },
            ],
          },
        },
      );
      probs(draft.createCareProfileDraft);
      const profile = draft.createCareProfileDraft.profile as {
        id: string;
        revision: number;
      };

      const pub = await gql(
        `mutation ($input: PublishCareProfileInput!) {
          publishCareProfile(input: $input) { profile { currentVersion { id } } problems { code field message } }
        }`,
        {
          input: {
            profileId: profile.id,
            expectedRevision: profile.revision,
            reviewerLabel: 'E2E Reviewer',
            reviewedOn,
          },
        },
      );
      probs(pub.publishCareProfile);

      const plant = await gql(
        `mutation ($input: CreatePlantInput!) {
          createPlant(input: $input) { plant { id } problems { code message } }
        }`,
        {
          input: {
            name: 'Today journey fern',
            type: 'INDIVIDUAL',
            category: 'OTHER',
          },
        },
      );
      probs(plant.createPlant);
      const plantId = plant.createPlant.plant.id as string;

      const plan = await gql(
        `mutation ($input: CreateCarePlanInput!) {
          createCarePlan(input: $input) { plan { id } problems { code field message } }
        }`,
        {
          input: {
            plantId,
            profileVersionId: pub.publishCareProfile.profile.currentVersion.id,
            timezone: 'UTC',
          },
        },
      );
      probs(plan.createCarePlan);
      return plantId;
    },
    [TODAY_WD, iso(TODAY)],
  );
}

/** Bring one job to the front, wherever it is in the list. */
async function pick(page: import('@playwright/test').Page, title: string): Promise<Locator> {
  const next = page.locator('.next');
  await expect(next).toBeVisible();
  if (!(await next.getByRole('heading', { name: title }).isVisible())) {
    const more = page.getByRole('button', { name: /^Show \d+ more$/ });
    if (await more.isVisible()) await more.click();
    await page.locator('.then').getByRole('button', { name: title }).click();
  }
  await expect(next.getByRole('heading', { name: title })).toBeVisible();
  return next;
}

test('today journey: one job at a time, coherent with the journal', async ({ page }) => {
  await signIn(page);
  const plantId = await seedPlan(page);

  await page.goto('/');
  // ── an amount is optional for water; this one is measured ─────────────────
  const recordCare = page.getByRole('dialog', { name: 'Record care', exact: true });
  const snoozeCare = page.getByRole('dialog', { name: 'Snooze care', exact: true });
  const water = await pick(page, 'Water: Today journey fern');
  await water.getByRole('button', { name: 'Log an amount' }).click();
  await recordCare.getByLabel('Quantity').fill('500');
  await recordCare.getByLabel('Unit').selectOption('ML');
  await recordCare.getByRole('button', { name: 'Confirm' }).click();
  await expect(page.getByText('Completed — logged to the journey.')).toBeVisible();
  await expect(page.locator('.next, .then').getByText('Water: Today journey fern')).toHaveCount(0);

  // ── snooze moves the check to Coming up and keeps the original date on it ─
  const inspect = await pick(page, 'Inspect: Today journey fern');
  await inspect.getByRole('button', { name: 'Snooze' }).click();
  await snoozeCare.getByLabel('Snooze until').fill(day(1));
  await snoozeCare.getByRole('button', { name: 'Confirm' }).click();
  await expect(page.getByText('the original date stays on the card')).toBeVisible();
  await expect(
    page.locator('.coming li', {
      hasText: `Snoozed to ${careDay(day(1))} · originally ${careDay(day(0))}`,
    }),
  ).toBeVisible();

  // ── the plant's journal tab shows the atomically created activity ────────
  await page.goto(`/plants/${plantId}`);
  await page.getByRole('tab', { name: 'Journal' }).click();
  await expect(page.locator('li.card', { hasText: 'Watered' }).first()).toBeVisible();

  // ── a setup step can be skipped for good ─────────────────────────────────
  await page.goto('/');
  const setup = await pick(page, 'Tell Canopy where your garden is');
  await setup.getByRole('button', { name: 'Skip this' }).click();
  await page.reload();
  await expect(page.getByRole('heading', { level: 1, name: 'Your garden today' })).toBeVisible();
  await expect(page.getByText('Tell Canopy where your garden is')).toHaveCount(0);

  await new AxeBuilder({ page }).analyze().then((r) => expect(r.violations).toEqual([]));
});

test('initial dashboard load stays within the composition budget', async ({ page }) => {
  const posts: string[] = [];
  page.on('request', (r) => {
    if (r.method() === 'POST' && new URL(r.url()).pathname === '/api/graphql')
      posts.push((r.postDataJSON() as { query: string }).query.split('(')[0]!.slice(0, 40));
  });
  await page.goto('/');
  await page.getByLabel('Password').fill(PASSPHRASE);
  await page.getByRole('button', { name: 'Sign in' }).click();
  await expect(page.getByRole('heading', { level: 1, name: 'Your garden today' })).toBeVisible();
  await page.waitForLoadState('networkidle');
  // session + todayOverview + plant names + suggestions + engine capabilities + garden
  // watch + upcoming plantings: any further query is scatter.
  expect(posts.length, posts.join(' | ')).toBeLessThanOrEqual(7);
});
