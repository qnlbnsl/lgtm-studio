// The Vite set-up of the website.
import { defineConfig } from 'vite';
import preact from '@preact/preset-vite';
import { execFileSync } from 'node:child_process';
import { chmodSync, existsSync, mkdirSync, readFileSync, statSync, writeFileSync } from 'node:fs';
import { hostname, networkInterfaces } from 'node:os';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { writeBundleList } from './bundle-list.ts';

const here = dirname(fileURLToPath(import.meta.url));
const repo = resolve(here, '../..');

// The development server speaks HTTPS, so a browser on another computer may send the password.
// It signs its own certificate with openssl and keeps it in .cert/, which git ignores.
// The certificate names this computer's addresses. It is made again only when an address is missing from it, or after
// 300 days, because a desktop app trusts it by its fingerprint. Container bridges come and go with each stack, so their
// addresses are left out.
const VIRTUAL = /^(docker|br-|veth|virbr|cni|flannel|podman)/;
function ownCertificate(): { key: Buffer; cert: Buffer } | undefined {
  const dir = resolve(here, '.cert'); const key = join(dir, 'key.pem'); const cert = join(dir, 'cert.pem'); const list = join(dir, 'names');
  const addresses = Object.entries(networkInterfaces()).filter(([name]) => !VIRTUAL.test(name))
    .flatMap(([, list]) => list ?? []).filter((a) => a.family === 'IPv4').map((a) => a.address);
  const wanted = ['DNS:localhost', `DNS:${hostname()}`, ...[...new Set(['127.0.0.1', ...addresses])].sort().map((a) => `IP:${a}`)];
  const names = wanted.join(',');
  const held = existsSync(list) ? new Set(readFileSync(list, 'utf8').split(',')) : new Set<string>();
  const fresh = existsSync(key) && existsSync(cert) && wanted.every((n) => held.has(n)) && Date.now() - statSync(cert).mtimeMs < 300 * 86_400_000;
  if (!fresh) {
    try {
      mkdirSync(dir, { recursive: true });
      execFileSync('openssl', ['req', '-x509', '-newkey', 'ec', '-pkeyopt', 'ec_paramgen_curve:prime256v1', '-nodes', '-days', '365', '-subj', '/CN=LGTM Studio development',
        '-addext', `subjectAltName=${names}`, '-keyout', key, '-out', cert], { stdio: 'ignore' });
      chmodSync(key, 0o600); writeFileSync(list, names);
    } catch {
      console.warn('The website is served over http, because openssl could not make a certificate.');
      return undefined;
    }
  }
  return { key: readFileSync(key), cert: readFileSync(cert) };
}
const https = ownCertificate();

// The host of the website can pass the contract's calls on to a server it reaches itself.
// The browser then talks to one address only, and the address "/" on the first screen means that.
// LGTM_SERVER_BEHIND names the server, and the mock server on this computer is used when it is not set.
// The page of a codebase map is read from a frame's address on the server, so that address is passed on too.
const server = process.env.LGTM_SERVER_BEHIND || 'http://127.0.0.1:4180';
const behind = { '/lgtm.v1.Voice/Call': { target: server, ws: true }, '/lgtm.v1.': { target: server }, '/frames/': { target: server } };

let built = resolve(here, 'dist');

export default defineConfig({
  // The store and the server's connection live in module state that a hot swap does not keep, so a swapped module
  // can leave the page without its store. An edit reloads the whole page instead; the session cookie keeps it signed in.
  plugins: [preact({ prefreshEnabled: false }), {
    name: 'lgtm-full-reload',
    handleHotUpdate({ server }) { server.ws.send({ type: 'full-reload' }); return []; },
  }, {
    // A desktop app keeps a copy of the built website. The list tells it which files changed.
    // The list is written into the folder that this build wrote, which a caller may choose.
    name: 'lgtm-bundle-list',
    apply: 'build',
    configResolved(config) { built = resolve(config.root, config.build.outDir); },
    closeBundle() { if (existsSync(join(built, 'index.html'))) writeBundleList(built); },
  }],
  publicDir: 'assets/public',
  server: {
    host: '0.0.0.0',
    port: 4179,
    strictPort: true,
    proxy: behind,
    ...(https ? { https } : {}),
    fs: {
      strict: true,
      allow: [here, resolve(repo, 'src/contracts'), resolve(repo, 'src/mock-server'), resolve(repo, 'third_party/inter'), resolve(repo, 'third_party/jetbrains-mono'), resolve(repo, 'third_party/codemirror'), resolve(repo, 'node_modules')],
    },
  },
  preview: { proxy: behind, ...(https ? { https } : {}) },
  build: { outDir: 'dist', emptyOutDir: true },
});
