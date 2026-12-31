import { ChangeDetectionStrategy, Component, computed, input } from '@angular/core';
import { RouterLink } from '@angular/router';
import { UiIcon } from '../../ui/icon';
import { GardenTimePipe } from './garden-time';
import { coldNight, dayName, nextRain, rain, skyOf, temp, type Watch } from './watch-data';

/** The week ahead at a glance: the next rain first, then a picture per day. */
@Component({
  selector: 'week-weather',
  changeDetection: ChangeDetectionStrategy.OnPush,
  imports: [RouterLink, UiIcon, GardenTimePipe],
  template: `
    <section class="card" aria-labelledby="week-h">
      <h2 id="week-h">This week’s weather</h2>
      @if (days().length) {
        <p class="next-rain" [class.is-dry]="!wet()">
          <ui-icon [name]="wet() ? 'rain' : 'sun'" [size]="22" />
          <span
            ><strong>{{ rainLine() }}</strong>
            @if (rainDetail(); as more) {
              <small>{{ more }}</small>
            }
          </span>
        </p>
        <ol>
          @for (d of days(); track d.day) {
            <li>
              <ui-icon [name]="d.sky.icon" [size]="24" [attr.data-sky]="d.sky.tone" />
              <span class="day"
                ><strong>{{ d.name }}</strong
                ><small
                  >{{ d.sky.label }}
                  @if (d.rain) {
                    <span class="num">{{ d.rain }}</span>
                  }
                  @if (d.cold) {
                    <span class="cold"><ui-icon name="snow" [size]="12" />{{ d.cold }}</span>
                  }
                </small></span
              >
              <span class="temps num"
                ><strong><span class="visually-only">high </span>{{ d.high }}</strong
                ><span><span class="visually-only">low </span>{{ d.low }}</span></span
              >
            </li>
          }
        </ol>
      } @else {
        <p class="caption">{{ waiting() }}</p>
        @if (watch()?.weatherState === 'NOT_CONFIGURED') {
          <a class="btn" routerLink="/settings/garden">Set garden location</a>
        }
      }
      @if (behind()) {
        <p class="caption" role="status">Rain checks are behind. Add any rain you saw.</p>
      }
      <div class="links">
        <a routerLink="/watch">Weather and soil</a>
        <a routerLink="/calendar">Add rain you saw</a>
      </div>
      @if (days().length) {
        <p class="caption source">
          <a href="https://open-meteo.com/" target="_blank" rel="noopener noreferrer">Open-Meteo</a
          >{{
            watch()?.weatherFetchedAt
              ? ', updated ' + (watch()!.weatherFetchedAt! | gardenTime: watch()!.timezone)
              : ''
          }}
        </p>
      }
    </section>
  `,
  styleUrl: './week-weather.css',
})
export class WeekWeather {
  readonly watch = input.required<Watch | null>();
  /** What the server says about its hourly rain checks. */
  readonly rainStatus = input('');
  protected readonly behind = computed(() => this.rainStatus() === 'STALE');

  protected readonly days = computed(() => {
    const w = this.watch();
    if (w?.weatherState !== 'READY') return [];
    const u = w.settings.units;
    return w.days
      .filter((d) => d.day >= w.today)
      .slice(0, 7)
      .map((d) => ({
        day: d.day,
        name: dayName(d.day, w.today),
        sky: skyOf(d),
        rain: (d.rainMm ?? 0) >= 0.5 ? rain(d.rainMm, u) : '',
        cold: coldNight(d, w.settings.frostC),
        high: temp(d.highC, u),
        low: temp(d.lowC, u),
      }));
  });
  protected readonly wet = computed(() => {
    const w = this.watch();
    return w ? nextRain(w) : null;
  });
  protected readonly rainLine = computed(() => {
    const w = this.watch();
    const d = this.wet();
    if (!w || !d) return 'No rain expected this week';
    return d.day === w.today ? 'Rain today' : `Next rain: ${dayName(d.day, w.today)}`;
  });
  protected readonly rainDetail = computed(() => {
    const w = this.watch();
    const d = this.wet();
    if (!w || !d) return '';
    const amount = `About ${rain(d.rainMm, w.settings.units)}`;
    return d.rainChance == null ? amount : `${amount}, ${d.rainChance}% chance`;
  });
  protected readonly waiting = computed(() => {
    switch (this.watch()?.weatherState) {
      case 'NOT_CONFIGURED':
        return 'Set your garden’s location to see frost, heat and rain coming.';
      case 'STALE':
        return 'The forecast is out of date. It returns with the next update.';
      default:
        return 'The forecast is not available yet.';
    }
  });
}
