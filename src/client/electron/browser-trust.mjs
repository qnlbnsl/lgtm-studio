// The website cannot write these rules. Native confirmation owns persistent
// overrides and every rule belongs to the originating Studio server.
import { createHash, randomUUID } from 'node:crypto';
import { isIP } from 'node:net';
import { readFileSync, renameSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';

export function loopback(url) {
  return /^(?:localhost|127(?:\.\d+){3}|\[::1\])$/.test(url.hostname.toLowerCase().replace(/\.$/, ''));
}

export function matchesSite(url, rule) {
  if (rule.origin === url.origin) return true;
  if (!rule.subdomains) return false;
  const parent = URL.parse(rule.origin);
  return !!parent && canInclude(parent) && url.protocol === parent.protocol && url.port === parent.port &&
    url.hostname.endsWith('.' + parent.hostname);
}

export function canInclude(url) {
  return !isIP(url.hostname) && !loopback(url) && /^[a-z0-9-]+(?:\.[a-z0-9-]+)+$/i.test(url.hostname);
}

export function sitePermissions(folder, server) {
  const file = folder && join(folder, 'browser-sites-' + createHash('sha256').update(server).digest('hex') + '.json');
  const temporary = [];
  function read() {
    if (file) {
      try {
        const value = JSON.parse(readFileSync(file, 'utf8'));
        if (Array.isArray(value.rules) && value.rules.every(rule => typeof rule?.origin === 'string' &&
          typeof rule.subdomains === 'boolean')) return { rules: value.rules.slice(-128), local: value.local === true };
      } catch { /* A missing or invalid file permits nothing. */ }
    }
    return { rules: [], local: false };
  }
  function write(data) {
    if (!file) throw Error('No desktop data directory.');
    const tmp = file + '.' + randomUUID();
    writeFileSync(tmp, JSON.stringify(data), { flag: 'wx', mode: 0o600 });
    renameSync(tmp, file);
  }
  return {
    status() { const data = read(); return { local: data.local, remembered: data.rules.length }; },
    reset() { temporary.length = 0; },
    forget() { write({ rules: [], local: false }); temporary.length = 0; },
    setLocal(local) { write({ ...read(), local }); },
    allows(url) {
      const data = read();
      return (data.local && loopback(url)) || [...temporary, ...data.rules].some(rule => matchesSite(url, rule));
    },
    allow(url, subdomains, remember) {
      const rule = { origin: url.origin, subdomains: !!subdomains && canInclude(url) };
      if (remember) {
        const data = read();
        write({ ...data, rules: [...data.rules, rule].slice(-128) });
      } else {
        temporary.push(rule);
        if (temporary.length > 128) temporary.shift();
      }
    },
  };
}
