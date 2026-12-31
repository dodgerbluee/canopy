import { inject } from '@angular/core';
import { Router, type RedirectFunction } from '@angular/router';

/** Addresses from before each section had its own page. */
const OLD_SECTIONS: Record<string, string> = {
  ai: 'integrations',
  'garden-watch': 'watch',
  'soil-sensors': 'integrations',
  agents: 'integrations',
  account: 'account',
  appearance: 'appearance',
};
export const settingsHome: RedirectFunction = ({ fragment, queryParams }) => {
  const tab = queryParams['oidc'] ? 'account' : (OLD_SECTIONS[fragment ?? ''] ?? 'garden');
  return inject(Router).createUrlTree(['/settings', tab], { queryParams });
};
