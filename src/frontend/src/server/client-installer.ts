import { SAMPLE } from './address';

// The server hands out the client installer and the client programs under /install/ when its image
// carries them (issue 1661). A server that was built without them answers 404, and a website that
// serves its own pages at that path answers with a page, so only a filled-in installer counts.

const scriptPath = '/install/lgtm-client.sh';

/** The command that fetches the installer from the server and runs it, or null without one. */
export async function clientInstallCommand(url: string, signal?: AbortSignal): Promise<string | null> {
  if (url === SAMPLE) return null;
  try {
    const response = await fetch(url + scriptPath, { credentials: 'omit', cache: 'no-store', signal });
    if (!response.ok) return null;
    const script = await response.text();
    if (!script.startsWith('#!') || !/^served_sha256='[^']+'$/m.test(script)) return null;
    return `curl -fsSL ${url}${scriptPath} | bash -s -- --server ${url}`;
  } catch {
    return null;
  }
}
