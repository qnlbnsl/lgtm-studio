// The adapter owns both strings. Never derive a launch ID from a display name.
export function modelOptions<T extends { id: string; label?: string }>(models: readonly T[]): T[] {
  const counts = new Map<string, number>();
  const name = (model: T) => model.label?.trim() || model.id;
  for (const model of models) {
    const label = name(model);
    counts.set(label, (counts.get(label) ?? 0) + 1);
  }
  return models.map((model) => {
    const label = name(model);
    const display = counts.get(label) === 1 || label === model.id ? label : `${label} (${model.id})`;
    return display === model.label ? model : { ...model, label: display };
  });
}
