#!/usr/bin/env node
/** A simulated home: Home Assistant with four WH51 probes, and an
 * OpenAI-compatible model that answers from the evidence it is sent.
 * Used by `make demo` and the garden-watch e2e. Nothing here is real data. */
import { createServer } from 'node:http';

const PORT = Number(process.env.PORT ?? 8097);
const TOKEN = process.env.FAKE_HA_TOKEN ?? 'demo-home-assistant-token';
const MODEL = 'simulated-qwen4';
const HOUR = 3600_000;
/** FAKE_DELAY_MS imitates a slow home model. */
const DELAY = Number(process.env.FAKE_DELAY_MS ?? 400);

/** A drying curve with a watering every `period` days. */
const PROBES = {
  1: { name: 'Fig bed', volts: '1.5', high: 58, drop: 5.2, period: 8, offset: 6.6 },
  2: { name: 'Lemon pot', volts: '1.4', high: 54, drop: 9.5, period: 4, offset: 3.4 },
  3: { name: 'Berry row', volts: '1.1', high: 62, drop: 3.1, period: 9, offset: 2.2 },
  4: { name: 'Fern shelf', volts: '1.6', high: 78, drop: 1.2, period: 7, offset: 0.8 },
};
const START = Date.now();
function moisture(p, at) {
  const daysAgo = (START - at) / (24 * HOUR);
  const since = (((p.offset - daysAgo) % p.period) + p.period) % p.period;
  const wobble = Math.sin(at / HOUR) * 0.4;
  return Math.max(8, p.high - since * p.drop + wobble).toFixed(0);
}
const id = (n) => `sensor.gw2000a_soil_moisture_${n}`;
const state = (n, at) => ({
  entity_id: id(n),
  state: moisture(PROBES[n], at),
  attributes: {
    friendly_name: PROBES[n].name,
    device_class: 'moisture',
    unit_of_measurement: '%',
  },
  last_changed: new Date(at).toISOString(),
  last_updated: new Date(at).toISOString(),
});

function homeAssistant(req, res, url) {
  if (req.headers.authorization !== `Bearer ${TOKEN}`) return send(res, 401, {});
  if (url.pathname === '/api/states')
    return send(res, 200, [
      ...Object.keys(PROBES).map((n) => state(n, Date.now())),
      ...Object.entries(PROBES).map(([n, p]) => ({
        entity_id: `sensor.gw2000a_soil_battery_${n}`,
        state: p.volts,
        attributes: { friendly_name: `Soil battery ${n}`, device_class: 'voltage', unit_of_measurement: 'V' },
        last_updated: new Date().toISOString(),
      })),
      { entity_id: 'light.porch', state: 'off', attributes: { friendly_name: 'Porch' } },
    ]);
  if (url.pathname.startsWith('/api/history/period/')) {
    const from = Date.parse(decodeURIComponent(url.pathname.split('/').pop()));
    const wanted = (url.searchParams.get('filter_entity_id') ?? '').split(',');
    return send(
      res,
      200,
      Object.keys(PROBES)
        .filter((n) => wanted.includes(id(n)))
        .map((n) => {
          const rows = [];
          for (let at = from; at < Date.now(); at += HOUR) rows.push(state(n, at));
          return rows;
        }),
    );
  }
  return send(res, 404, {});
}

/** Reads evidence keys out of the prompt, so every citation is a real one. */
function reply(system, prompt, images) {
  if (system.includes('testing an AI connection')) return { status: 'ok', ...(images ? { color: 'red' } : {}) };
  if (images || system.includes("plant journal"))
    return {
      verdict: 'WATCH',
      headline: 'Simulated: pale older leaves near the base',
      observations: ['Two lower leaves look lighter than the rest', 'New growth at the tip is firm'],
      changes: images > 1 ? ['The canopy looks fuller than in the earlier photo'] : [],
      lookouts: [{ text: 'Normal ageing of older leaves', confidence: 'MEDIUM' }],
      nextStep: 'Check the soil at finger depth before the next watering.',
    };
  const keys = [...new Set([...prompt.matchAll(/"key":"([^"]+)"/g)].map((m) => m[1]))];
  const pick = (re) => keys.find((k) => re.test(k));
  const soil = pick(/^soil_dry:/) ?? pick(/^(soil|water):/) ?? pick(/^(soil|water)/) ?? keys[0];
  const weather = pick(/^(heat|frost|rain|dry|wind|weather)/) ?? keys[0];
  if (system.includes('companion'))
    return {
      answer:
        'Simulated answer: start with the plant whose probe reads driest, and water it slowly at the base early in the day.',
      sources: [soil].filter(Boolean),
      plantIds: [],
    };
  return {
    headline: 'Simulated brief: water the driest bed first',
    summary:
      'The probes disagree today, so one watering plan does not fit every plant. The rest of the garden can wait.',
    lookouts: [
      {
        title: 'The driest bed is near its limit',
        why: 'Its probe has fallen steadily since the last watering.',
        action: 'Water slowly at the base this morning, then watch the probe rise.',
        severity: 'WATCH',
        signals: [soil],
        plantIds: [],
      },
    ].filter((l) => l.signals[0]),
    trends: [
      { text: 'Pots are drying faster than the beds.', signals: [soil] },
      { text: 'The past week lost more water than it gained.', signals: [weather] },
    ].filter((t) => t.signals[0]),
  };
}

function send(res, code, body) {
  res.writeHead(code, { 'content-type': 'application/json' });
  res.end(JSON.stringify(body));
}
createServer((req, res) => {
  const url = new URL(req.url, 'http://fake');
  if (url.pathname === '/healthz') return send(res, 200, {});
  if (url.pathname.startsWith('/api/')) return homeAssistant(req, res, url);
  if (url.pathname.endsWith('/models')) return send(res, 200, { data: [{ id: MODEL }] });
  if (!url.pathname.endsWith('/chat/completions')) return send(res, 404, {});
  let raw = '';
  req.on('data', (c) => (raw += c));
  req.on('end', () => {
    const messages = JSON.parse(raw).messages ?? [];
    const parts = messages.flatMap((m) =>
      typeof m.content === 'string'
        ? [{ role: m.role, type: 'text', text: m.content }]
        : m.content.map((p) => ({ role: m.role, ...p })),
    );
    const text = (role) => parts.filter((p) => p.role === role && p.text).map((p) => p.text).join('\n');
    const images = parts.filter((p) => p.type === 'image_url').length;
    // Thinks out loud first, as Qwen servers do without a reasoning parser.
    const content = '<think>Weighing {the evidence} first.</think>\n' + JSON.stringify(reply(text('system'), text('user'), images));
    setTimeout(
      () => send(res, 200, { model: MODEL, choices: [{ message: { role: 'assistant', content }, finish_reason: 'stop' }] }),
      DELAY,
    );
  });
}).listen(PORT, () => console.log(`simulated home on :${PORT}`));
