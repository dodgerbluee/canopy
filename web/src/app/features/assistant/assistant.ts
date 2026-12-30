import { ChangeDetectionStrategy, Component, DestroyRef, inject, signal } from '@angular/core';
import { RouterLink } from '@angular/router';
import {
  SuggestionsPageDocument,
  type PlantFieldsFragment,
  type SuggestionFieldsFragment,
} from '@canopy/contracts';
import { GraphQLClient } from '../../core/graphql/client';
import { UiIcon } from '../../ui/icon';
import { resultData } from '../calendar/calendar-data';
import { InsightSuggestionCard } from '../insights/suggestion-card';
import { loadGardenPlants } from './plants';

@Component({
  selector: 'garden-assistant',
  imports: [RouterLink, UiIcon, InsightSuggestionCard],
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './assistant.html',
  styleUrl: './assistant.css',
})
export class AssistantPage {
  private readonly gql = inject(GraphQLClient);
  private readonly abort = new AbortController();
  readonly plants = signal<PlantFieldsFragment[]>([]);
  readonly plantError = signal('');
  readonly suggestionsError = signal('');
  readonly loading = signal(true);
  readonly suggestions = signal<SuggestionFieldsFragment[]>([]);
  readonly more = signal(false);
  readonly suggestionsBusy = signal(false);
  private cursor: string | null = null;
  constructor() {
    inject(DestroyRef).onDestroy(() => this.abort.abort());
    void this.load();
    void this.loadSuggestions();
  }
  async load(): Promise<void> {
    this.loading.set(true);
    this.plantError.set('');
    try {
      const plants = await loadGardenPlants(this.gql, this.abort.signal);
      if (!this.abort.signal.aborted) this.plants.set(plants);
    } catch {
      if (!this.abort.signal.aborted)
        this.plantError.set('Your plants could not be loaded. Retry.');
    }
    if (!this.abort.signal.aborted) this.loading.set(false);
  }
  async loadSuggestions(append = false): Promise<void> {
    if (this.suggestionsBusy()) return;
    this.suggestionsBusy.set(true);
    this.suggestionsError.set('');
    try {
      const page = resultData(
        await this.gql.query(
          SuggestionsPageDocument,
          { first: 10, after: append ? this.cursor : null, filter: { status: ['PROPOSED'] } },
          this.abort.signal,
        ),
      ).suggestions;
      if (this.abort.signal.aborted) return;
      const all = new Map((append ? this.suggestions() : []).map((s) => [s.id, s]));
      for (const row of page.items) all.set(row.id, row);
      this.suggestions.set([...all.values()]);
      this.more.set(page.pageInfo.hasNextPage);
      this.cursor = page.pageInfo.endCursor;
    } catch {
      if (!this.abort.signal.aborted)
        this.suggestionsError.set('AI suggestions could not be loaded. Retry.');
    } finally {
      if (!this.abort.signal.aborted) this.suggestionsBusy.set(false);
    }
  }
}
