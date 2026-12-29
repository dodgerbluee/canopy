#!/usr/bin/env node
/** Fills an empty demo garden through the public API: plants, photos, care,
 * four simulated WH51 probes and a simulated model. Safe to run twice. */
import { readFile } from 'node:fs/promises';
import { randomUUID } from 'node:crypto';

const BASE = process.env.DEMO_URL ?? 'http://localhost:4310';
const HOME = process.env.DEMO_HOME ?? 'http://127.0.0.1:8097';
const PASSWORD = process.env.DEMO_PASSWORD ?? 'demo-garden';
const photos = new URL('../../web/public/assets/photos/', import.meta.url);

const login = await fetch(`${BASE}/api/auth/login`, {
  method: 'POST',
  headers: { 'content-type': 'application/json', origin: BASE },
  body: JSON.stringify({ password: PASSWORD }),
});
if (!login.ok) throw new Error(`demo sign-in failed (${login.status})`);
const cookie = login.headers.getSetCookie().map((c) => c.split(';')[0]).join('; ');
const session = await (await fetch(`${BASE}/api/auth/session`, { headers: { cookie } })).json();
const headers = { cookie, origin: BASE, 'x-csrf-token': session.csrfToken };

async function gql(query, variables = {}) {
  const res = await fetch(`${BASE}/api/graphql`, {
    method: 'POST',
    headers: { ...headers, 'content-type': 'application/json' },
    body: JSON.stringify({ query, variables }),
  });
  const body = await res.json();
  if (body.errors?.length) throw new Error(body.errors.map((e) => e.message).join('; '));
  const first = Object.values(body.data)[0];
  if (first?.problems?.length) throw new Error(first.problems.map((p) => p.message).join('; '));
  return body.data;
}
const P = 'problems { code message }';

if ((await gql('{ plants(first: 1) { items { id } } }')).plants.items.length) {
  console.log('demo garden already has plants; nothing added');
  process.exit(0);
}
const g = (await gql(`{ gardenKnowledge(year: ${new Date().getFullYear()}) { settings { revision } } }`)).gardenKnowledge;
await gql(`mutation($i: SaveGardenKnowledgeSettingsInput!) { saveGardenKnowledgeSettings(input: $i) { ${P} } }`, {
  i: { country: 'US', region: 'Texas', place: 'Austin (demo)', latitude: '30.267', longitude: '-97.743', timezone: 'America/Chicago', enabled: false, expectedRevision: g.settings.revision },
});
const place = async (name, situation) =>
  (await gql(`mutation($i: CreateLocationInput!) { createLocation(input: $i) { location { id } ${P} } }`, { i: { name, situation } })).createLocation.location.id;
const yard = await place('South bed', 'OUTDOOR');
const patio = await place('Patio', 'COVERED');
const shelf = await place('Kitchen shelf', 'INDOOR');

const plants = [
  { name: 'Alma Fig', category: 'FIG', at: yard, placement: 'GROUND', photos: ['monstera2.jpg', 'monstera.jpg'], waterings: [7] },
  { name: 'Meyer Lemon', category: 'CITRUS', at: patio, placement: 'CONTAINER', photos: ['pilea.jpg'], waterings: [4, 8, 12, 15, 18, 21, 25, 28, 36, 43, 51, 58] },
  { name: 'Triple Crown Blackberry', category: 'BLACKBERRY', at: yard, placement: 'GROUND', photos: ['pothos.jpg'], waterings: [2] },
  { name: 'Boston Fern', category: 'OTHER', at: shelf, placement: 'CONTAINER', photos: ['fern.jpg'], waterings: [1, 8] },
];
for (const p of plants) {
  p.id = (
    await gql(`mutation($i: CreatePlantInput!) { createPlant(input: $i) { plant { id } ${P} } }`, {
      i: { name: p.name, category: p.category, type: 'INDIVIDUAL', initialContext: { locationId: p.at, placement: p.placement } },
    })
  ).createPlant.plant.id;
  for (const days of p.waterings)
    await gql(`mutation($i: RecordActivityInput!) { recordActivity(input: $i) { ${P} } }`, {
      i: { plantId: p.id, kind: 'WATER', occurredAt: new Date(Date.now() - days * 86_400_000).toISOString() },
    });
}

// A reviewed care routine, so Today shows scheduled work beside measured advice.
const today = new Date().toISOString().slice(0, 10);
const weekday = ['SUNDAY', 'MONDAY', 'TUESDAY', 'WEDNESDAY', 'THURSDAY', 'FRIDAY', 'SATURDAY'][new Date().getDay()];
const note = (
  await gql(`mutation($i: CreateSourceInput!) { createSource(input: $i) { source { currentVersion { id } } ${P} } }`, {
    i: { kind: 'OWNER_NOTE', title: 'Demo lemon notes', citation: 'Demo owner note', summary: 'Weekly checks for a potted lemon.', retrievedOn: today },
  })
).createSource.source.currentVersion.id;
const draft = (
  await gql(`mutation($i: CreateCareProfileDraftInput!) { createCareProfileDraft(input: $i) { profile { id revision } ${P} } }`, {
    i: {
      category: 'CITRUS',
      environment: { situations: ['COVERED'], hemispheres: ['NORTHERN'] },
      rules: [
        { ruleKey: 'inspect', kind: 'CHECK', recurrence: { weeklyDays: { weekdays: [weekday] } }, guidanceText: 'Look under the leaves for scale and mites.', sourceVersionIds: [note] },
      ],
    },
  })
).createCareProfileDraft.profile;
const profileVersionId = (
  await gql(`mutation($i: PublishCareProfileInput!) { publishCareProfile(input: $i) { profile { currentVersion { id } } ${P} } }`, {
    i: { profileId: draft.id, expectedRevision: draft.revision, reviewerLabel: 'Demo gardener', reviewedOn: today },
  })
).publishCareProfile.profile.currentVersion.id;
await gql(`mutation($i: CreateCarePlanInput!) { createCarePlan(input: $i) { ${P} } }`, {
  i: { plantId: plants[1].id, profileVersionId, timezone: 'America/Chicago' },
});

// The model first, so photo checks can start as soon as photos land.
const ai = randomUUID();
await gql(`mutation($i: SaveAIConnectionInput!) { saveAIConnection(input: $i) { ${P} } }`, {
  i: { id: ai, name: 'Simulated Qwen4', protocol: 'OPENAI_COMPATIBLE', endpoint: `${HOME}/v1`, model: 'simulated-qwen4', deploymentLocal: true, supportsVision: true, externalConsent: false, reasoningEffort: '', tokenLimitField: 'MAX_TOKENS', expectedRevision: 0 },
});
await gql(`mutation($i: [AIFeatureBindingInput!]!) { saveAIFeatureBindings(input: $i) { ${P} } }`, {
  i: ['GARDEN', 'VISION'].map((feature) => ({ feature, mode: 'CONNECTION', connectionId: ai, expectedRevision: 0 })),
});

const found = (
  await gql(`mutation($i: SaveHomeAssistantInput!) { saveHomeAssistant(input: $i) { sensors { entityId } ${P} } }`, {
    i: { baseUrl: HOME, token: process.env.FAKE_HA_TOKEN ?? 'demo-home-assistant-token', enabled: true, expectedRevision: 0 },
  })
).saveHomeAssistant.sensors;
await gql(`mutation($ids: [String!]!) { addSoilSensors(entityIds: $ids) { ${P} } }`, { ids: found.map((s) => s.entityId) });
const sensors = (await gql('{ gardenWatch { sensors { id name dryBelow wetAbove revision } } }')).gardenWatch.sensors;
for (const [name, plant] of [['Fig bed', 0], ['Lemon pot', 1], ['Berry row', 2], ['Fern shelf', 3]]) {
  const s = sensors.find((x) => x.name === name);
  await gql(`mutation($i: SaveSoilSensorInput!) { saveSoilSensor(input: $i) { ${P} } }`, {
    i: { id: s.id, name, plantId: plants[plant].id, dryBelow: s.dryBelow, wetAbove: s.wetAbove, expectedRevision: s.revision },
  });
}

for (const p of plants)
  for (const [i, file] of p.photos.entries()) {
    const bytes = await readFile(new URL(file, photos));
    const asset = (
      await gql(`mutation($i: ReserveUploadInput!) { reserveUpload(input: $i) { asset { id } ${P} } }`, { i: { purpose: 'PHOTO', filename: file, claimedBytes: bytes.length } })
    ).reserveUpload.asset.id;
    const put = await fetch(`${BASE}/api/uploads/${asset}`, { method: 'PUT', headers: { ...headers, 'content-type': 'application/octet-stream' }, body: bytes });
    if (!put.ok) throw new Error(`upload failed (${put.status})`);
    const { sha256 } = await put.json();
    for (let n = 0; ; n++) {
      // Finalizing again is safe and reports how far processing has come.
      const { state } = (await gql(`mutation($i: FinalizeUploadInput!) { finalizeUpload(input: $i) { asset { state } ${P} } }`, { i: { assetId: asset, sha256 } })).finalizeUpload.asset;
      if (state === 'READY') break;
      if (state === 'FAILED' || n > 60) throw new Error(`photo ${file} was not processed`);
      await new Promise((r) => setTimeout(r, 1000));
    }
    await gql(`mutation($i: AttachPhotoInput!) { attachPhoto(input: $i) { ${P} } }`, {
      i: { plantId: p.id, assetId: asset, dateSource: 'USER', takenAt: new Date(Date.now() - (p.photos.length - 1 - i) * 20 * 86_400_000).toISOString(), viewpoint: 'WHOLE', isCover: i === p.photos.length - 1 },
    });
  }
console.log('demo garden ready');
