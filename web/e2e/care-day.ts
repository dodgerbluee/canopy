/** A due date as the app writes it: the year appears only when it is not this one. */
export function careDay(iso: string): string {
  const day = new Date(`${iso}T00:00:00Z`);
  return day.toLocaleDateString('en-US', {
    month: 'short',
    day: 'numeric',
    year: day.getUTCFullYear() === new Date().getFullYear() ? undefined : 'numeric',
    timeZone: 'UTC',
  });
}
