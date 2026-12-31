import {
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
  computed,
  inject,
  signal,
  viewChild,
} from '@angular/core';
import { FormsModule } from '@angular/forms';
import {
  AddSoilSensorsDocument,
  DiscoverSoilSensorsDocument,
  GardenWatchDocument,
  LocationsDocument,
  RemoveSensorSourceDocument,
  RemoveSoilSensorDocument,
  RestoreSoilChannelDocument,
  RotateSensorTokenDocument,
  SaveHomeAssistantDocument,
  SaveSoilSensorDocument,
  SensorSourcesDocument,
  type DiscoverSoilSensorsMutation,
  type LocationsQuery,
  type PlantFieldsFragment,
  type SaveSoilSensorInput,
  type SensorSourceKind,
  type SensorSourcesQuery,
} from '@canopy/contracts';
import { GraphQLClient } from '../../core/graphql/client';
import { copyText } from '../../ui/copy';
import { UiConfirm } from '../../ui/confirm';
import { UiEntryDialog } from '../../ui/entry-dialog';
import { UiSetting } from '../../ui/setting';
import { UiToasts } from '../../ui/toast';
import { loadGardenPlants } from '../assistant/plants';
import { resultData } from '../calendar/calendar-data';
import { GardenTimePipe } from '../garden/garden-time';
import { message, throwProblems, type Sensor } from '../garden/watch-data';
import { UiReveal } from '../../ui/reveal';

type Source = SensorSourcesQuery['sensorSources'][number];
type Candidate = DiscoverSoilSensorsMutation['discoverSoilSensors']['sensors'][number];

/** Soil probes: Home Assistant first, a direct Ecowitt gateway as the fallback. */
@Component({
  selector: 'sensor-settings',
  imports: [UiReveal, FormsModule, GardenTimePipe, UiConfirm, UiEntryDialog, UiSetting],
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './sensor-settings.html',
})
export class SensorSettings {
  private readonly gql = inject(GraphQLClient);
  private readonly toasts = inject(UiToasts);
  private readonly abort = new AbortController();
  private readonly haDialog = viewChild<UiEntryDialog>('haDialog');
  private readonly placeDialog = viewChild<UiEntryDialog>('placeDialog');

  readonly sources = signal<Source[] | null>(null);
  readonly timezone = signal<string | null>(null);
  readonly sensors = signal<Sensor[]>([]);
  readonly plants = signal<PlantFieldsFragment[]>([]);
  readonly locations = signal<LocationsQuery['locations']>([]);
  readonly error = signal('');
  readonly formError = signal('');
  readonly busy = signal(false);

  readonly haOpen = signal(false);
  readonly found = signal<Candidate[] | null>(null);
  readonly picked = signal<ReadonlySet<string>>(new Set());
  readonly placing = signal<Sensor | null>(null);
  readonly removing = signal<Sensor | null>(null);
  readonly disconnecting = signal<SensorSourceKind | null>(null);
  readonly replacing = signal<SensorSourceKind | null>(null);
  readonly token = signal<{ kind: SensorSourceKind; value: string } | null>(null);

  readonly ha = computed(() => this.sources()?.find((s) => s.kind === 'HOME_ASSISTANT') ?? null);
  readonly gateway = computed(() => this.sources()?.find((s) => s.kind === 'ECOWITT') ?? null);

  haUrl = '';
  haToken = '';
  haPin = '';
  place: SaveSoilSensorInput = this.blankPlace();
  /** One picker for both kinds of place: "plant:<id>", "location:<id>" or "". */
  target = '';

  constructor() {
    inject(DestroyRef).onDestroy(() => {
      this.abort.abort();
      this.haToken = '';
    });
    void this.load();
  }
  private blankPlace(): SaveSoilSensorInput {
    return {
      id: '',
      name: '',
      plantId: null,
      locationId: null,
      dryBelow: 25,
      wetAbove: 65,
      expectedRevision: 0,
    };
  }
  async load(): Promise<void> {
    this.error.set('');
    try {
      const [sources, watch] = await Promise.all([
        this.gql.query(SensorSourcesDocument, {}, this.abort.signal).then(resultData),
        this.gql.query(GardenWatchDocument, {}, this.abort.signal).then(resultData),
      ]);
      if (this.abort.signal.aborted) return;
      this.sources.set(sources.sensorSources);
      this.sensors.set(watch.gardenWatch.sensors);
      this.timezone.set(watch.gardenWatch.timezone);
    } catch (e) {
      if (!this.abort.signal.aborted)
        this.error.set(message(e, 'Soil sensors could not be loaded.'));
    }
  }

  // ---- Home Assistant ----
  connect(): void {
    this.haUrl = this.ha()?.baseUrl ?? '';
    this.haToken = '';
    this.haPin = this.ha()?.certificateFingerprint ?? '';
    this.formError.set('');
    this.found.set(null);
    this.haOpen.set(true);
  }
  async discover(): Promise<void> {
    this.connect();
    await this.run(async () => {
      const r = resultData(
        await this.gql.mutate(DiscoverSoilSensorsDocument, {}, this.abort.signal),
      );
      throwProblems(r.discoverSoilSensors.problems);
      this.offer(r.discoverSoilSensors.sensors);
    }, 'Home Assistant could not be searched.');
  }
  async saveHA(): Promise<void> {
    await this.run(async () => {
      const token = this.haToken.trim();
      const r = resultData(
        await this.gql.mutate(
          SaveHomeAssistantDocument,
          {
            input: {
              baseUrl: this.haUrl.trim(),
              ...(token ? { token } : {}),
              ...(this.haPin.trim() && this.haUrl.trim().startsWith('https://')
                ? { certificateFingerprint: this.haPin.trim() }
                : {}),
              enabled: true,
              expectedRevision: this.ha()?.revision ?? 0,
            },
          },
          this.abort.signal,
        ),
      );
      throwProblems(r.saveHomeAssistant.problems);
      this.haToken = '';
      this.offer(r.saveHomeAssistant.sensors);
      await this.load();
    }, 'Home Assistant could not be connected.');
  }
  private offer(sensors: Candidate[]): void {
    this.found.set(sensors);
    this.picked.set(
      new Set(sensors.filter((s) => !s.added && s.likelySoil).map((s) => s.entityId)),
    );
    this.haDialog()?.markPristine();
  }
  toggle(id: string): void {
    this.picked.update((s) => {
      const next = new Set(s);
      if (!next.delete(id)) next.add(id);
      return next;
    });
  }
  async add(): Promise<void> {
    const entityIds = [...this.picked()];
    if (!entityIds.length) return;
    await this.run(async () => {
      const r = resultData(
        await this.gql.mutate(AddSoilSensorsDocument, { entityIds }, this.abort.signal),
      );
      throwProblems(r.addSoilSensors.problems);
      this.closeHA();
      this.toasts.ok(
        `${entityIds.length === 1 ? 'Sensor' : entityIds.length + ' sensors'} added. Now tell Canopy which plant each one sits beside.`,
      );
      await this.load();
    }, 'The sensors could not be added.');
  }
  closeHA(): void {
    this.haOpen.set(false);
    this.haToken = '';
    this.found.set(null);
  }

  // ---- Placement ----
  async edit(s: Sensor): Promise<void> {
    this.formError.set('');
    this.place = {
      id: s.id,
      name: s.name,
      plantId: s.plantId,
      locationId: s.locationId,
      dryBelow: s.dryBelow,
      wetAbove: s.wetAbove,
      expectedRevision: s.revision,
    };
    this.target = s.plantId ? `plant:${s.plantId}` : s.locationId ? `location:${s.locationId}` : '';
    this.placing.set(s);
    if (this.plants().length) return;
    try {
      const [plants, locations] = await Promise.all([
        loadGardenPlants(this.gql, this.abort.signal),
        this.gql.query(LocationsDocument, {}, this.abort.signal).then(resultData),
      ]);
      if (this.abort.signal.aborted) return;
      this.plants.set(plants);
      this.locations.set(locations.locations);
    } catch {
      if (!this.abort.signal.aborted)
        this.formError.set('Your plants could not be loaded. Close this and try again.');
    }
  }
  async savePlace(): Promise<void> {
    const [kind, id] = this.target.split(':');
    await this.run(async () => {
      const input: SaveSoilSensorInput = {
        ...this.place,
        name: this.place.name.trim(),
        dryBelow: Number(this.place.dryBelow),
        wetAbove: Number(this.place.wetAbove),
        plantId: kind === 'plant' ? id : null,
        locationId: kind === 'location' ? id : null,
      };
      const r = resultData(
        await this.gql.mutate(SaveSoilSensorDocument, { input }, this.abort.signal),
      );
      throwProblems(r.saveSoilSensor.problems);
      this.placeDialog()?.markPristine();
      this.placing.set(null);
      this.toasts.ok(`${input.name} saved.`);
      await this.load();
    }, 'The sensor could not be saved.');
  }
  async remove(): Promise<void> {
    const s = this.removing();
    if (!s) return;
    await this.run(async () => {
      const r = resultData(
        await this.gql.mutate(RemoveSoilSensorDocument, { id: s.id }, this.abort.signal),
      );
      throwProblems(r.removeSoilSensor.problems);
      this.removing.set(null);
      await this.load();
    }, 'The sensor could not be removed.');
  }
  protected channel(id: string): string {
    return `Channel ${id.replace(/^soilmoisture/, '')}`;
  }
  async restore(channel: string): Promise<void> {
    await this.run(async () => {
      const r = resultData(
        await this.gql.mutate(RestoreSoilChannelDocument, { channel }, this.abort.signal),
      );
      throwProblems(r.restoreSoilChannel.problems);
      this.toasts.ok(`${this.channel(channel)} returns with the gateway’s next upload.`);
      await this.load();
    }, 'The channel could not be brought back.');
  }
  async disconnect(): Promise<void> {
    const kind = this.disconnecting();
    if (!kind) return;
    await this.run(async () => {
      const r = resultData(
        await this.gql.mutate(RemoveSensorSourceDocument, { kind }, this.abort.signal),
      );
      throwProblems(r.removeSensorSource.problems);
      this.disconnecting.set(null);
      this.token.set(null);
      await this.load();
    }, 'The connection could not be removed.');
  }

  // ---- Tokens ----
  /** The old one stops working at once, so replacing it is asked about first. */
  protected askToken(kind: SensorSourceKind, replaces?: boolean): void {
    this.formError.set('');
    if (replaces) this.replacing.set(kind);
    else void this.createToken(kind);
  }
  async createToken(kind: SensorSourceKind): Promise<void> {
    await this.run(async () => {
      const r = resultData(
        await this.gql.mutate(RotateSensorTokenDocument, { kind }, this.abort.signal),
      );
      throwProblems(r.rotateSensorToken.problems);
      const value = r.rotateSensorToken.token;
      if (!value) throw new Error('No address was returned. Try again.');
      this.token.set({ kind, value });
      this.replacing.set(null);
      await this.load();
    }, 'A new address could not be created.');
  }
  protected readonly host = location.hostname;
  protected readonly port = location.port || (location.protocol === 'https:' ? '443' : '80');
  protected readonly secure = location.protocol === 'https:';
  protected yaml(token: string): string {
    return `rest:
  - resource: ${location.origin}/api/garden/summary
    scan_interval: 300
    headers:
      Authorization: "Bearer ${token}"
    sensor:
      - name: Canopy garden attention
        value_template: "{{ value_json.attention }}"
        json_attributes: [top, urgent, water, check, brief, season]
      - name: Canopy plants to water
        value_template: "{{ value_json.water_count }}"
      - name: Canopy plants to check
        value_template: "{{ value_json.check_count }}"`;
  }
  copy(text: string): Promise<void> {
    return copyText(this.toasts, text);
  }

  private async run(work: () => Promise<void>, fallback: string): Promise<void> {
    if (this.busy()) return;
    this.busy.set(true);
    this.formError.set('');
    this.error.set('');
    try {
      await work();
    } catch (e) {
      if (this.abort.signal.aborted) return;
      const text = message(e, fallback);
      const inDialog = this.haOpen() || this.placing() || this.removing() || this.disconnecting();
      (inDialog ? this.formError : this.error).set(text);
    } finally {
      this.busy.set(false);
    }
  }
}
