import type { SuggestionFieldsFragment } from '@canopy/contracts';
import type { UiIconName } from '../../ui/icon';
import {
  dueNote,
  isCheck,
  missingFactsOf,
  factLabel,
  ruleLabel,
  type AgendaItem,
} from '../care/care-view';
import {
  WATER,
  answered,
  openFindings,
  signalIcon,
  type Outlook,
  type PhotoCheck,
  type Signal,
  type Watch,
} from '../garden/watch-data';

/** One thing the owner can do now. Every source of advice becomes this shape,
 * so Today is a single list in order of urgency. */
export interface Job {
  key: string;
  tone: 'act' | 'watch' | 'calm';
  icon: UiIconName;
  title: string;
  why: string;
  /** How to do it, or what else is known about it. */
  tips: string[];
  plantId: string | null;
  plantName: string | null;
  kind: 'water' | 'care' | 'photo' | 'notice' | 'idea' | 'setup';
  outlook?: Outlook;
  care?: AgendaItem;
  photo?: PhotoCheck;
  idea?: SuggestionFieldsFragment;
  setup?: { label: string; tab: string };
}

/** Whether evidence the brief cites is what this warning is about. */
function sameThing(key: string, s: Signal): boolean {
  if (key === s.key) return true;
  if (!s.kind.startsWith('SOIL')) return false;
  return key === `soil:${s.sensorId}` || s.plantIds.some((p) => key === `water:${p}`);
}

export interface JobInput {
  watch: Watch | null;
  due: AgendaItem[];
  ideas: SuggestionFieldsFragment[];
  plantName: (id: string) => string;
  today: string;
  /** Plants logged from this screen whose outlook has not caught up yet. */
  watered: ReadonlySet<string>;
  /** Notices already read today. */
  seen: ReadonlySet<string>;
}

export function buildJobs(i: JobInput): Job[] {
  const w = i.watch;
  const jobs: Job[] = [];
  const outlooks = new Map((w?.watering ?? []).map((o) => [o.plantId, o]));

  // Scheduled care that is due. A watering outlook for the same plant joins it.
  const planned = new Set<string>();
  for (const o of i.due.filter((d) => d.currentDueDate <= i.today)) {
    const water = o.activityKind === 'WATER' ? outlooks.get(o.plantId) : undefined;
    const missing = missingFactsOf(o).map(factLabel);
    if (water) planned.add(o.plantId);
    jobs.push({
      key: `care:${o.id}`,
      kind: 'care',
      tone: o.currentDueDate < i.today || water?.state === 'WATER' ? 'act' : 'watch',
      icon: o.activityKind === 'WATER' ? 'drop' : isCheck(o) ? 'search' : 'check',
      title: `${ruleLabel(o.ruleKey)}: ${i.plantName(o.plantId)}`,
      why: o.reason?.text ?? '',
      tips: [
        ...(o.currentDueDate < i.today || o.snoozedUntil ? [dueNote(o)] : []),
        ...(water && water.state !== 'UNKNOWN'
          ? [`${WATER[water.state].label}. ${water.reason}`]
          : []),
        ...(missing.length ? [`Needs context: ${missing.join(', ')}.`] : []),
      ],
      plantId: o.plantId,
      plantName: i.plantName(o.plantId),
      care: o,
    });
  }

  if (w) {
    const thirsty = w.watering.filter(
      (o) =>
        (o.state === 'WATER' || o.state === 'CHECK') &&
        !planned.has(o.plantId) &&
        !i.watered.has(o.plantId),
    );
    for (const o of thirsty)
      jobs.push({
        key: `water:${o.plantId}`,
        kind: 'water',
        tone: o.state === 'WATER' ? 'act' : 'watch',
        icon: 'drop',
        title: o.state === 'WATER' ? `Water ${o.plantName}` : `Check the soil of ${o.plantName}`,
        why: o.reason,
        tips: [],
        plantId: o.plantId,
        plantName: o.plantName,
        outlook: o,
      });

    for (const id of new Set(w.photoChecks.map((c) => c.plantId)))
      for (const c of openFindings(w.photoChecks, id)) {
        if (c.state !== 'READY' || (c.verdict !== 'ACT' && c.verdict !== 'WATCH')) continue;
        // A mild finding joins the job already waiting at that plant. It gets
        // its own turn once that is done.
        const visit = jobs.find(
          (j) => j.plantId === id && j.kind !== 'photo' && !i.seen.has(j.key),
        );
        if (visit && c.verdict === 'WATCH') {
          visit.tips.push(`While you are there: ${c.headline ?? 'look at the latest change'}.`);
          continue;
        }
        jobs.push({
          key: `photo:${c.id}`,
          kind: 'photo',
          tone: c.verdict === 'ACT' ? 'act' : 'watch',
          icon: 'camera',
          title: `Look at ${c.plantName}`,
          why: `${c.headline ?? 'The latest photo shows a change'}.`.replace(/\.\.$/, '.'),
          tips: c.nextStep ? [c.nextStep] : [],
          plantId: c.plantId,
          plantName: c.plantName,
          photo: c,
        });
      }

    // Measured warnings, unless a watering job above already says it.
    const covered = new Set([...thirsty.map((o) => o.plantId), ...planned, ...i.watered]);
    const signals = w.signals.filter(
      (s) =>
        s.kind !== 'PHOTO' &&
        s.kind !== 'TREND' &&
        s.severity !== 'INFO' &&
        !(
          s.kind.startsWith('SOIL') &&
          s.plantIds.length > 0 &&
          s.plantIds.every((p) => covered.has(p))
        ),
    );
    for (const s of signals)
      jobs.push({
        key: `signal:${s.key}`,
        kind: 'notice',
        tone: s.severity === 'ACT' ? 'act' : 'watch',
        icon: signalIcon(s.kind),
        title: s.title,
        why: s.detail,
        tips: [],
        plantId: s.plantIds.length === 1 ? s.plantIds[0] : null,
        plantName:
          s.plantIds.length === 1 ? (outlooks.get(s.plantIds[0])?.plantName ?? null) : null,
      });

    // The brief says how to handle a job, and adds what nothing measured said.
    const brief = w.brief && w.brief.day === w.today ? w.brief : null;
    for (const l of brief?.lookouts ?? []) {
      if (answered(w, l)) continue;
      const about = jobs.filter((j) => {
        const s = j.key.startsWith('signal:') && signals.find((x) => `signal:${x.key}` === j.key);
        if (s) return l.signalKeys.some((k) => sameThing(k, s));
        if (j.photo) return l.signalKeys.some((k) => k.endsWith(j.photo!.id));
        const probe = (j.outlook ?? (j.plantId ? outlooks.get(j.plantId) : undefined))?.sensorId;
        const wet = j.kind === 'water' || j.care?.activityKind === 'WATER';
        return (
          wet &&
          l.signalKeys.some(
            (k) =>
              k === `water:${j.plantId}` ||
              (!!probe && (k === `soil:${probe}` || k === `soil_dry:${probe}`)),
          )
        );
      });
      if (about.length) {
        for (const j of about) if (l.action && !j.tips.includes(l.action)) j.tips.push(l.action);
        continue;
      }
      jobs.push({
        key: `brief:${l.title}`,
        kind: 'notice',
        tone: l.severity === 'ACT' ? 'act' : l.severity === 'WATCH' ? 'watch' : 'calm',
        icon: 'sparkles',
        title: l.title,
        why: l.why,
        tips: l.action ? [l.action] : [],
        plantId: l.plantIds.length === 1 ? l.plantIds[0] : null,
        plantName:
          l.plantIds.length === 1 ? (outlooks.get(l.plantIds[0])?.plantName ?? null) : null,
      });
    }
  }

  for (const s of i.ideas)
    jobs.push({
      key: `idea:${s.id}`,
      kind: 'idea',
      tone: s.severity === 'HIGH' ? 'act' : 'calm',
      icon: 'sparkles',
      title: `Your AI has an idea for ${i.plantName(s.plantId)}`,
      why: s.observation ?? s.action ?? '',
      tips: [],
      plantId: s.plantId,
      plantName: i.plantName(s.plantId),
      idea: s,
    });

  if (w) {
    const setup = (key: string, title: string, why: string, label: string, tab: string) =>
      jobs.push({
        key: `setup:${key}`,
        kind: 'setup',
        tone: 'calm',
        icon: 'settings',
        title,
        why,
        tips: [],
        plantId: null,
        plantName: null,
        setup: { label, tab },
      });
    if (w.weatherState === 'NOT_CONFIGURED')
      setup(
        'location',
        'Tell Canopy where your garden is',
        'It then watches for frost, heat and rain, and works out when to water.',
        'Set garden location',
        'garden',
      );
    if (w.settings.briefUnavailableReason)
      setup(
        'ai',
        'Connect your AI',
        'It writes a short brief each morning, checks new photos and answers questions.',
        'Connect a model',
        'ai',
      );
    if (!w.sensors.length)
      setup(
        'sensors',
        'Connect your soil sensors',
        'Watering advice then comes from measurements instead of estimates.',
        'Connect soil sensors',
        'sensors',
      );
  }

  const order = { act: 0, watch: 1, calm: 2 };
  const kinds = { notice: 0, water: 1, care: 2, photo: 3, idea: 4, setup: 5 };
  return jobs
    .filter((j) => !i.seen.has(j.key))
    .sort((a, b) => order[a.tone] - order[b.tone] || kinds[a.kind] - kinds[b.kind]);
}
