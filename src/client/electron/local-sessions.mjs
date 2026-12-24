// A native window holds a random handle valid only inside this running proxy.
// The website password and both Go session tokens stay in the main process.
import { randomBytes } from 'node:crypto';
import { lstat, unlink, writeFile } from 'node:fs/promises';
import { join } from 'node:path';
import { checkContract } from './contract.mjs';

const service = '/lgtm.v1.SessionService/';
const name = 'lgtm_session';

export function localSessions({ url, data, password, cookies, registerSecret = () => {} }) {
  const loggedOut = join(data, 'website.signed-out');
  const lifetime = new AbortController();
  const unavailable = new Error('The local Studio server is unavailable.');
  let management, windowSession, signingIn, signingOut, checking, closing = false;

  function send(target, token, options) {
    lifetime.signal.throwIfAborted();
    return fetch(target, {
      ...options, redirect: 'error',
      signal: options.signal ? AbortSignal.any([options.signal, lifetime.signal]) : lifetime.signal,
      headers: { ...options.headers, origin: url.origin, ...(token && { cookie: name + '=' + token }) },
    });
  }

  function call(method, token, signal, body = {}) {
    return send(new URL(service + method, url), token, {
      method: 'POST', signal, body: JSON.stringify(body),
      headers: { 'content-type': 'application/json', 'connect-protocol-version': '1' },
    });
  }

  async function issue(signal) {
    const reply = await call('SignIn', null, signal, { password });
    const token = /^lgtm_session=([^;\s]+)/.exec(reply.headers.get('set-cookie'))?.[1];
    if (token) registerSecret(token);
    if (!reply.ok || !token || (await reply.json()).result !== 'SIGN_IN_RESULT_SIGNED_IN') {
      throw new Error('The local server could not sign in to the Studio website.');
    }
    return token;
  }

  async function revoke(token) {
    if (!token || lifetime.signal.aborted) return;
    const reply = await call('SignOut', token, AbortSignal.timeout(3000));
    await reply.body?.cancel();
    if (!reply.ok && reply.status !== 401) throw new Error('Studio could not confirm sign-out.');
  }

  // Check before a batch of management calls. A streaming watch can report
  // expiration in its final frame even when its HTTP status was successful.
  async function check(signal) {
    const reply = await call('GetServer', management, signal);
    if (!reply.ok) throw unavailable;
    if (!(await reply.json()).signedIn) management = await issue(signal);
  }

  function request(path, options = {}) {
    const target = new URL(path, url);
    if (target.origin !== url.origin) throw new Error('The desktop session belongs to the local website.');
    if (closing || lifetime.signal.aborted) return Promise.reject(unavailable);
    checking ??= check(options.signal ?? AbortSignal.timeout(3000)).finally(() => { checking = undefined; });
    return checking.then(() => {
      if (closing) throw unavailable;
      return send(target, management, options);
    });
  }

  async function openWindow(signal) {
    const previous = windowSession;
    let token;
    if (previous) {
      const reply = await call('GetServer', previous.token, signal);
      if (!reply.ok) throw unavailable;
      if ((await reply.json()).signedIn) {
        const saved = await cookies.get({ url: url.origin, name });
        if (saved.some(cookie => cookie.value === previous.handle)) return false;
        token = previous.token;
      }
      if (windowSession !== previous) return false;
    }
    token ??= await issue(signal);
    const handle = randomBytes(32).toString('hex');
    windowSession = { handle, token };
    try {
      await cookies.set({ url: url.origin, name, value: handle, path: '/', httpOnly: true, sameSite: 'strict' });
      lifetime.signal.throwIfAborted();
      await unlink(loggedOut).catch(error => { if (error.code !== 'ENOENT') throw error; });
      return true;
    } catch {
      windowSession = undefined;
      await Promise.allSettled([removeCookie(), revoke(token)]);
      throw new Error('Studio could not save the local window session.');
    }
  }

  function signIn(signal = AbortSignal.timeout(15000)) {
    if (closing || signingOut || lifetime.signal.aborted) return Promise.reject(unavailable);
    return signingIn ??= openWindow(signal).finally(() => { signingIn = undefined; });
  }

  async function signOut(current, forward) {
    // Reserve the durable logout before Go can revoke the session. On a storage
    // failure the website can report an unconfirmed logout and retry safely.
    try { await writeFile(loggedOut, '', { flag: 'wx', mode: 0o600, flush: true }); }
    catch { return; }
    let reply;
    try {
      reply = await forward(AbortSignal.timeout(3000));
    } catch (error) {
      // A lost reply may follow a committed revocation. Keep the marker.
      windowSession = undefined;
      await Promise.allSettled([removeCookie(), revoke(current.token)]);
      throw error;
    }
    if (reply.statusCode === 200) windowSession = undefined;
    else await unlink(loggedOut);
    return reply;
  }

  function authorize({ path, headers, method }, forward) {
    const current = windowSession;
    if (!current || !headers.cookie || lifetime.signal.aborted) return forward();
    const pairs = headers.cookie.split(';');
    const index = pairs.findIndex(pair => pair.trimStart() === name + '=' + current.handle);
    if (index < 0) return forward();
    if (closing) return;
    const logout = path === service + 'SignOut';
    // Only a same-origin window action can change the saved login choice.
    if (logout && (method !== 'POST' || headers.origin !== url.origin)) return forward();
    pairs[index] = name + '=' + current.token;
    headers.cookie = pairs.join(';');
    if (!logout) return forward();
    if (signingIn || signingOut) return;
    signingOut = signOut(current, forward).finally(() => { signingOut = undefined; });
    return signingOut;
  }

  async function removeCookie() {
    await cookies.remove(url.origin, name);
  }

  return {
    request, authorize, signIn,
    async start(signal) {
      const reply = await call('GetServer', null, signal);
      if (!reply.ok) throw unavailable;
      checkContract(await reply.json());
      management = await issue(signal);
      try { await lstat(loggedOut); }
      catch (error) {
        if (error.code !== 'ENOENT') throw new Error('Studio could not check the saved sign-out choice.');
        return signIn(signal);
      }
      await removeCookie();
    },
    disconnected() {
      lifetime.abort(unavailable);
      windowSession = management = undefined;
      void removeCookie().catch(() => {}); // Any remaining handle is already inert.
    },
    async stop() {
      closing = true;
      await Promise.allSettled([checking, signingIn, signingOut]);
      const results = await Promise.allSettled([removeCookie(), revoke(windowSession?.token), revoke(management)]);
      lifetime.abort(unavailable);
      windowSession = management = undefined;
      return results.every(result => result.status === 'fulfilled');
    },
  };
}

// Cookies are host-scoped, and every server's interface loads from loopback. A display frame or
// another program's loopback port must not receive the session, even while Studio is online.
const SESSION_COOKIE = /^\s*(?:__Host-)?lgtm_(?:cross_site_)?session\s*=/;
export function limitLocalCookie(webRequest, url) {
  webRequest.onBeforeSendHeaders(({ url: address, requestHeaders }, done) => {
    const target = new URL(address);
    const voice = target.href === url.origin.replace(/^http/, 'ws') + '/lgtm.v1.Voice/Call';
    if (target.hostname === url.hostname && target.origin !== url.origin && !voice) {
      for (const key of Object.keys(requestHeaders)) {
        if (key.toLowerCase() !== 'cookie') continue;
        const other = requestHeaders[key].split(';').filter(pair => !SESSION_COOKIE.test(pair));
        if (other.length) requestHeaders[key] = other.join(';').trimStart();
        else delete requestHeaders[key];
      }
    }
    done({ requestHeaders });
  });
}
