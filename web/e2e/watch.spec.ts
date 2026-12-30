import { expect, test } from '@playwright/test';

/** AIW01: from nothing connected to a measured, AI-reviewed garden, through
 * the real UI, API and worker against a simulated Home Assistant and model. */
const PASSPHRASE = process.env.E2E_PASSPHRASE ?? 'e2e-dev-passphrase';
const HOME = process.env.E2E_HOME_URL ?? 'http://host.docker.internal:8096';

test('connects WH51 probes and a model, then reads and acts on both', async ({ page }) => {
  test.setTimeout(120_000);
  await page.goto('/');
  await page.getByLabel('Password').fill(PASSPHRASE);
  await page.getByRole('button', { name: 'Sign in' }).click();
  await expect(page.getByRole('heading', { level: 1, name: 'Your garden today' })).toBeVisible();

  const plantId = await page.evaluate(async () => {
    const csrf = (await (await fetch('/api/auth/session')).json()).csrfToken as string;
    const res = await fetch('/api/graphql', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': csrf },
      body: JSON.stringify({
        query:
          'mutation($i: CreatePlantInput!) { createPlant(input: $i) { plant { id } problems { message } } }',
        variables: { i: { name: 'Watch journey lemon', type: 'INDIVIDUAL', category: 'CITRUS' } },
      }),
    });
    return (await res.json()).data.createPlant.plant.id as string;
  });

  // ── a model, found rather than typed ─────────────────────────────────────
  await page.goto('/settings/ai');
  await page.getByRole('button', { name: 'Add connection', exact: true }).click();
  const ai = page.getByRole('dialog', { name: 'Add AI connection' });
  await ai.getByLabel('API base URL').fill(`${HOME}/v1`);
  await ai.getByLabel('This service runs inside my deployment').check();
  await ai.getByLabel('This model accepts images').check();
  await ai.getByRole('button', { name: 'Find models' }).click();
  await expect(ai.getByLabel('Model identifier')).toHaveValue('simulated-qwen4');
  await ai.getByRole('button', { name: 'Save connection' }).click();
  await expect(ai).toBeHidden();
  await page.getByRole('button', { name: /^Test / }).click();
  await expect(
    page.getByRole('status').filter({ hasText: 'The model read a test image correctly' }),
  ).toBeVisible();
  // Saving the first connection was enough: both features already use it.
  await page.getByRole('button', { name: 'Choose connections' }).click();
  const choose = page.getByRole('dialog', { name: 'Choose AI connections' });
  for (const feature of ['Garden brief, questions & research', 'Photo checks & comparison'])
    await expect(choose.getByLabel(feature).locator('option:checked')).toHaveText(
      /simulated-qwen4/,
    );
  await choose.getByRole('button', { name: 'Cancel', exact: true }).click();
  await expect(choose).toBeHidden();

  // ── Home Assistant: a bad token is explained, a good one finds probes ────
  await page.getByRole('link', { name: 'Soil sensors' }).click();
  await page.getByRole('button', { name: 'Connect Home Assistant' }).click();
  const ha = page.getByRole('dialog', { name: 'Connect Home Assistant' });
  await ha.getByLabel('Home Assistant address').fill(HOME);
  await ha.getByLabel('Long-lived access token').fill('wrong-token');
  await ha.getByRole('button', { name: 'Connect and find sensors' }).click();
  await expect(ha.getByRole('alert')).toBeVisible();
  await ha.getByLabel('Long-lived access token').fill('demo-home-assistant-token');
  await ha.getByRole('button', { name: 'Connect and find sensors' }).click();
  const found = page.getByRole('dialog', { name: 'Sensors in Home Assistant' });
  await expect(found.getByLabel('Lemon pot')).toBeChecked();
  await expect(found.getByText('Porch')).toHaveCount(0);
  await found.getByRole('button', { name: 'Add 4 sensors' }).click();
  await page.getByRole('button', { name: 'Place Lemon pot' }).click();
  const place = page.getByRole('dialog', { name: 'Place this sensor' });
  await place.getByLabel('Where is it?').selectOption({ label: 'Watch journey lemon' });
  await place.getByRole('button', { name: 'Save sensor' }).click();
  await expect(place).toBeHidden();

  // ── measured advice, then one tap records the watering ───────────────────
  await page.goto(`/plants/${plantId}`);
  await expect(page.getByText('below the 30% dry line')).toBeVisible();
  await page.getByRole('button', { name: 'Mark watered' }).click();
  await expect(page.getByText('Logged to its journal')).toBeVisible();
  // The probe has not caught up, and Canopy knows it.
  await page.reload();
  await expect(page.getByText('Just watered')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Mark watered' })).toHaveCount(0);
  await page.getByText('Water need: average').or(page.getByText('Water need: medium')).click();
  await page.getByLabel('Water need').selectOption({ label: 'High: likes steady moisture' });
  await page.getByRole('button', { name: 'Save needs' }).click();
  await expect(page.getByText('The outlook above now uses it')).toBeVisible();

  // ── the brief comes from the worker and cites this garden's evidence ─────
  await page.goto('/watch');
  await expect(page.getByRole('heading', { level: 1, name: 'Garden' })).toBeVisible();
  await expect(page.getByRole('button', { name: /Lemon pot/ })).toBeVisible();
  const write = page.getByRole('button', { name: /Write (today’s|a fresh) brief/ });
  if (await write.isVisible()) await write.click();
  await expect(page.getByRole('heading', { name: 'Simulated brief' })).toBeVisible({
    timeout: 60_000,
  });
  await page.getByText('Based on').first().click();

  // ── chat keeps the conversation and shows its sources ────────────────────
  await page.getByRole('button', { name: 'Ask Canopy' }).click();
  const chat = page.getByRole('dialog', { name: 'Ask Canopy' });
  await chat.getByRole('button', { name: 'Which soil will dry out first?' }).click();
  await expect(chat.getByText('Simulated answer')).toBeVisible();
  await expect(chat.getByText('Based on 1 source')).toBeVisible();
  await chat.getByLabel('Ask a follow-up').fill('And tomorrow?');
  await chat.getByLabel('Ask a follow-up').press('Enter');
  await expect(chat.getByText('Simulated answer')).toHaveCount(2);

  // ── leaving and coming back keeps the talk ────────
  await page.keyboard.press('Escape');
  await expect(chat).toBeHidden();
  await page.getByRole('button', { name: 'Ask Canopy' }).click();
  await expect(chat.getByText('Simulated answer')).toHaveCount(2);
});
