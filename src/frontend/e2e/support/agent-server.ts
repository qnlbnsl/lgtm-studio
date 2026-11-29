// This is a stub of the test writer. Website item 1 supplies delayed delivery.
export function holdDelivery<T>(_deliver: (frame: T) => boolean, _frame: T): { release(): boolean } {
  return { release: () => false };
}

// This is a stub of the test writer. Website item 1 supplies the loopback browser probe.
export async function serveAgentProbe(_entry: string): Promise<{ origin: string; stop(): Promise<void> }> {
  return { origin: '', stop: async () => {} };
}
