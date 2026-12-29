/** A display port that has not answered after this time counts as out of reach. */
const wait = 15_000;

/** A frame does not report that its address failed, so a request finds out whether the display port answers. */
export async function displayAnswers(address: string, signal: AbortSignal): Promise<boolean> {
  try {
    await fetch(new URL('/', address), {
      mode: 'no-cors', credentials: 'omit', cache: 'no-store', referrerPolicy: 'no-referrer',
      signal: AbortSignal.any([signal, AbortSignal.timeout(wait)]),
    });
    return true;
  } catch { return false; }
}
