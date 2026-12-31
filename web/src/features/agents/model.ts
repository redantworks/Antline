// Values of the model dropdown. Radix has no empty item value, and no model
// name contains a space.
export const DEFAULT_CHOICE = "cli default";
export const CUSTOM_CHOICE = "custom model";

/** What the dropdown shows. A saved model that is not listed is a custom one. */
export function modelChoice(value: string, models: string[], custom: boolean): string {
  if (custom || (value && !models.includes(value))) return CUSTOM_CHOICE;
  return value || DEFAULT_CHOICE;
}

/** The model after picking a choice. "Custom…" starts from the current one. */
export function chosenModel(choice: string, current: string): string {
  if (choice === CUSTOM_CHOICE) return current;
  return choice === DEFAULT_CHOICE ? "" : choice;
}
