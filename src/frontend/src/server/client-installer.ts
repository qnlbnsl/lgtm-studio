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
 * @deprecated Use enrollmentCommand to verify the installer before execution.
 */
export function installCommand(url: string): string {
  return `curl -fsSL --globoff ${shellArgument(url + scriptPath)} | bash -s -- --server ${shellArgument(url)}`;
}

export type ClientPlatform = 'linux-amd64' | 'linux-arm64' | 'darwin-arm64';

// The client accepts an HTTP(S) origin with an optional proxy prefix. Do not copy credentials,
// a query, a fragment or control characters into a command, even from an unexpected response.
export function validClientAddress(address: string): boolean {
  if (!/^https?:\/\/(?:[a-zA-Z0-9.-]+|\[[a-fA-F0-9:.]+\])(?::\d+)?(?:\/[a-zA-Z0-9._~-]+)*\/?$/.test(address)) return false;
  if (address.split('/').some(part => part === '.' || part === '..')) return false;
  try {
    const url = new URL(address);
    return !['', '0.0.0.0', '[::]'].includes(url.hostname) && url.port !== '0';
  } catch {
    return false;
  }
}

/** The invitation is entered at the terminal only after every download has been checked. */
export function enrollmentCommand(address: string, digest: string, platform?: ClientPlatform): string {
  if (!validClientAddress(address) || !/^[a-f0-9]{64}$/.test(digest)) return '';
  if (platform !== undefined && !['linux-amd64', 'linux-arm64', 'darwin-arm64'].includes(platform)) return '';
  const server = address.replace(/\/$/, '');
  // Run the checks in a separate shell so a failure cannot close the user's interactive shell.
  // curl ignores local configuration and never follows a redirect. The hash comes from Machines.
  const check = [
    'f=$(mktemp "${TMPDIR:-/tmp}/lgtm.XXXXXXXX")',
    'cleanup() { rm -f -- "$f"; }',
    'trap cleanup EXIT',
    `curl -qfsS --globoff --max-time 60 -o "$f" "$1/install/${digest}/lgtm-client.sh"`,
    'if command -v sha256sum >/dev/null; then h=$(sha256sum <"$f"); else h=$(shasum -a 256 <"$f"); fi',
    `[ "\${h%% *}" = "${digest}" ] || { echo "Installer checksum mismatch." >&2; exit 1; }`,
    `bash "$f" --server "$1" --enroll${platform ? ' --platform ' + platform : ''}`,
  ];
  return `sh -ec ${shellArgument(check.join('; '))} sh ${shellArgument(server)}`;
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
