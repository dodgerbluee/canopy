import { TestBed } from '@angular/core/testing';
import { ActivatedRoute, Router, convertToParamMap } from '@angular/router';
import { BehaviorSubject } from 'rxjs';
import { PlantDetailDocument } from '@canopy/contracts';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { GraphQLClient } from '../../core/graphql/client';
import { PhotoHandoff } from '../capture/photo-handoff';
import { PlantDetail } from './plant-detail';

/** The page's own decisions only; its panels have their own specs. */
describe('PlantDetail photos', () => {
  const navigate = vi.fn(async () => true);
  let params: BehaviorSubject<ReturnType<typeof convertToParamMap>>;
  beforeEach(() => {
    navigate.mockClear();
    params = new BehaviorSubject(convertToParamMap({ dialog: 'photos', tab: 'details' }));
    const query = vi.fn(async (doc: unknown) =>
      doc === PlantDetailDocument
        ? { kind: 'ok', data: { plant: { id: 'p1', name: 'Fig', tags: [] } }, errors: [] }
        : { kind: 'network' },
    );
    TestBed.configureTestingModule({
      providers: [
        { provide: GraphQLClient, useValue: { query } },
        { provide: Router, useValue: { navigate } },
        {
          provide: ActivatedRoute,
          useValue: {
            paramMap: new BehaviorSubject(convertToParamMap({ id: 'p1' })),
            queryParamMap: params,
            get snapshot() {
              return { queryParamMap: params.value };
            },
          },
        },
      ],
    });
    TestBed.overrideComponent(PlantDetail, { set: { template: '', imports: [] } });
  });
  afterEach(() => TestBed.resetTestingModule());
  type Inside = {
    photosDialogOpen(): boolean;
    quietFor(): string | null;
    onPhotosDismissed(): void;
  };
  const open = async () => {
    const page = TestBed.createComponent(PlantDetail).componentInstance as unknown as Inside;
    await new Promise((r) => setTimeout(r, 0));
    return page;
  };

  it('opens the invited dialog and takes the invitation out of the address on close', async () => {
    const page = await open();
    expect(page.photosDialogOpen()).toBe(true);
    page.onPhotosDismissed();
    expect(page.photosDialogOpen()).toBe(false);
    expect(navigate).toHaveBeenCalledWith(
      [],
      expect.objectContaining({
        queryParams: { dialog: null },
        queryParamsHandling: 'merge',
        replaceUrl: true,
      }),
    );
    params.next(convertToParamMap({ tab: 'details' }));
    expect(page.photosDialogOpen()).toBe(false);
    params.next(convertToParamMap({ dialog: 'photos' }));
    expect(page.photosDialogOpen()).toBe(true);
  });

  it('uploads handed-over photos on the page, for that plant only', async () => {
    expect((await open()).quietFor()).toBeNull();
    TestBed.inject(PhotoHandoff).give('p1', [new File(['x'], 'fig.jpg')]);
    expect((await open()).quietFor()).toBe('p1');
  });
});
