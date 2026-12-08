import type { PageBranding } from '@odh-dashboard/ui-core/utilities/branding';

type BrandState = 'None' | 'Live' | 'Loading' | 'Invalid';

/** Mock answer of GET /core-bff/api/v1/branding/default, the brand one core-bff serves now. */
export const mockBrand = ({
  page,
  state = page ? 'Live' : 'None',
  version = page ? '2' : '',
  revision = page ? 1 : 0,
}: {
  page?: PageBranding;
  state?: BrandState;
  version?: string;
  revision?: number;
} = {}): {
  brand: string;
  version: string;
  revision: number;
  status: { state: BrandState; message?: string };
  page?: PageBranding;
} => ({
  brand: 'default',
  version,
  revision,
  status: { state },
  ...(page ? { page } : {}),
});
