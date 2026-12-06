import { SAMPLE } from './address';

// The server hands out the client installer and the client programs under /install/ when its image
// carries them (issue 1661). A server that was built without them answers 404, and a website that
// serves its own pages at that path answers with a page, so only a filled-in installer counts.
// The owner decided on 2026-12-06 that a server on the local network over plain HTTP is a normal
// way to host, so every address and scheme gets the line (issue 1950).

const scriptPath = '/install/lgtm-client.sh';
/** How long the dialog waits for the installer before it shows the build from a checkout. */
export const probeLimit = 5000;

/** One argument of a POSIX shell: single quotes, with each single quote closed, escaped and reopened. */
export function shellArgument(value: string): string {
  return `'${value.replaceAll("'", `'\\''`)}'`;
}

/**
 * The one line that installs the client: curl fetches the installer and pipes it into Bash, which
 * gets the server's address as its argument. Each address is one quoted argument of the shell, and
 * curl reads brackets and braces of an address as they are, not as a pattern of addresses.
 */
export function installCommand(url: string): string {
  return `curl -fsSL --globoff ${shellArgument(url + scriptPath)} | bash -s -- --server ${shellArgument(url)}`;
}

/** Step 2's line: the program, then the address and the token, each as one shell argument. */
export function joinCommand(program: string, address: string, token: string): string {
  return `${program} join ${shellArgument(address)} ${shellArgument(token)}`;
}

/**
 * The command that fetches the installer from the server and runs it, or null without one. A redirect
 * on the server's own origin is followed, and one to another origin gives null.
 */
export async function clientInstallCommand(url: string, signal?: AbortSignal): Promise<string | null> {
  if (url === SAMPLE) return null;
  const stop = new AbortController();
  const timer = setTimeout(() => stop.abort(), probeLimit);
  const abort = () => stop.abort();
  signal?.addEventListener('abort', abort);
  try {
    // A proxy may redirect the installer to another path of the same origin, which curl -L of the
    // shown line follows too. The final script is checked as a direct answer is.
    const response = await fetch(url + scriptPath, { credentials: 'omit', cache: 'no-store', redirect: 'follow', signal: stop.signal });
    if (!response.ok) return null;
    if (response.redirected && new URL(response.url).origin !== new URL(url).origin) return null;
    const script = await response.text();
    if (!script.startsWith('#!') || !/^served_sha256='[^']+'$/m.test(script)) return null;
    return installCommand(url);
  } catch {
    return null;
  } finally {
    clearTimeout(timer);
    signal?.removeEventListener('abort', abort);
  }
}
