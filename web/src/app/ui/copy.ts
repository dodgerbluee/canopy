import { UiToasts } from './toast';

/** Copies text and says so. Plain HTTP has no clipboard access, so a field
 * that shows the text is selected instead, ready for a key press. */
export async function copyText(
  toasts: UiToasts,
  text: string,
  field?: HTMLInputElement,
): Promise<void> {
  try {
    await navigator.clipboard.writeText(text);
    toasts.ok('Copied.');
  } catch {
    field?.select();
    toasts.error(
      field
        ? 'Copying is blocked here. The text is selected: copy it yourself.'
        : 'Copying is blocked here. Select the text and copy it yourself.',
    );
  }
}
