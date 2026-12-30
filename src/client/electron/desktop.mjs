// Which Studio the window shows, and which services this computer keeps running. The two are
// separate: a switch or a sign-out ends the window's session, and the services keep working.
import { PERSONAL, openServer, runnerFolder, serverAddress } from './sites.mjs';
import { askStop, finishFirst } from './stopping.mjs';
import { describeWork, finishLocalWork, stopLocalWork } from './work.mjs';

const title = 'LGTM Studio';
const failed = error => ({ error: error?.message || 'Studio could not do this.' });

export function createDesktop({ settings, choice, root, editorRoot, session, dialog, macMedia, signal, currentWindow, choiceSite, personalSite,
  startNative, computer, enrolled, show, changed = () => {}, updates = () => undefined, open = openServer }) {
  const running = new Map(), starting = new Map(), attempts = new Map();
  let active, opening = false, failure, stopping = false, enrolments = {};

  const name = key => key === PERSONAL ? 'Personal' : URL.parse(key).host;

  // Personal listens on two loopback ports: its page and the server behind it.
  const isPersonal = key => {
    const { protocol, hostname, port } = new URL(key);
    return protocol === 'http:' && ['127.0.0.1', 'localhost', '[::1]'].includes(hostname) &&
      [settings.url, settings.serverURL].some(own => own.port === port);
  };

  /** What work.mjs needs to describe or to stop one installation. */
  function work(entry) {
    const { key, service } = entry;
    const fetch = service.fetch ?? (active?.key === key
      ? (path, init) => active.session.fetch(new URL(path, active.url).href, { ...init, credentials: 'include', redirect: 'error' })
      // The window has no session on another server, so its list of work is out of reach.
      : async () => { throw new Error('No session is open on this server.'); });
    return { role: service.role, workerId: service.workerId, runnerDir: entry.runnerDir, fetch };
  }

  // Two requests for one installation share its start.
  function start(key, options) {
    if (running.has(key)) return Promise.resolve(running.get(key));
    let pending = starting.get(key);
    if (!pending) {
      pending = launch(key, options).then(entry => {
        running.set(key, entry);
        changed();
        return entry;
      }).finally(() => starting.delete(key));
      starting.set(key, pending);
    }
    return pending;
  }

  async function launch(key, options) {
    signal.throwIfAborted();
    const entry = { key, runnerDir: options?.runnerDir ?? settings.runnerDir };
    const exited = message => {
      if (running.get(key) !== entry) return;
      running.delete(key);
      changed();
      void entry.service.stop().catch(() => {});
      if (!stopping && key === PERSONAL) dialog.showErrorBox(title, message + ' Open Personal again to restart it.');
    };
    entry.service = await startNative(options?.settings ?? settings, exited, options?.website);
    return entry;
  }

  /**
   * Starts this computer's runner of the server `key`. The runner connects to `address`, which the
   * server chose and which can differ from the key, so it never identifies the installation.
   */
  function startRunner(key, { address, folder }, token) {
    const site = active?.key === key ? active : undefined;
    const runnerDir = settings.runnerFolder(folder);
    const url = site?.url ?? new URL(address);
    return start(key, {
      runnerDir, website: site && ((target, init) => site.session.fetch(target.href, init)),
      settings: { profile: 'client', role: 'client', resources: settings.resources, runnerDir, runnerURL: address, url, token },
    });
  }

  /** Starts an enrolled runner because the person asked, so it belongs to the running set again. */
  async function startSaved(key) {
    const runner = (await choice.read()).runners[key];
    if (!runner) return;
    await startRunner(key, runner);
    await mark(key, true);
  }

  async function show_(site, forget = true) {
    const previous = active;
    active = site;
    try { await show(site, previous); } catch (error) { active = previous; await site.close?.({ forget: false }); throw error; }
    if (previous && previous !== site) await previous.close?.({ forget: forget && previous.key !== site.key });
    changed();
  }

  /**
   * Opens an installation in the window. The current one stays open until the new one has answered.
   * Opening also starts its runner, except when a launch restores the window.
   */
  async function openSite(key, { restore = false } = {}) {
    if (active?.key === key) {
      if (key !== PERSONAL) await startSaved(key);
      return;
    }
    if (opening) throw new Error('Studio is already opening an installation.');
    opening = true;
    try {
      if (key === PERSONAL) {
        await start(PERSONAL);
        await show_(personalSite());
      } else {
        await show_(await open(key, { session, dialog, macMedia, root, editorRoot, currentWindow, signal }));
        // The runner may belong to a machine that the owner removed. The page then asks again.
        if (!restore) void startSaved(key).catch(() => {});
      }
      failure = undefined;
      await choice.change(saved => { saved.active = key; if (key === PERSONAL) saved.personal = true; });
    } finally { opening = false; }
  }

  const mark = (key, on) => choice.change(saved => {
    if (key === PERSONAL) saved.personal = on;
    else if (saved.runners[key]) saved.runners[key].on = on;
  });

  async function stopOne(key) {
    const entry = running.get(key);
    if (!entry) return;
    try { await stopLocalWork(work(entry)); }
    catch { dialog.showErrorBox(title, 'Studio could not verify every interruption. Check the work status when you reconnect.'); }
    running.delete(key);
    changed();
    await entry.service.stop();
  }

  async function describe(entries) {
    const parts = await Promise.all(entries.map(async entry => {
      const impact = entry.key === PERSONAL ? 'Its server stops, and machines that depend on it lose their connection.'
        : 'Its server and its other machines keep running.';
      const text = await describeWork(work(entry)).catch(() => 'Studio could not check for running work. Active work may be interrupted.');
      return [name(entry.key), text, impact].join('\n');
    }));
    return parts.join('\n\n');
  }

  const finish = entries => options => Promise.all(entries.map(entry => finishLocalWork(work(entry), {
    ...options, waiting(names) { entry.waiting = names; options.waiting(entries.flatMap(item => item.waiting ?? [])); },
  })));

  async function requestStop(key) {
    const entry = running.get(key);
    if (!entry) return false;
    const answer = await askStop({ dialog, title, message: `Stop ${name(key)} on this computer?`, detail: await describe([entry]) });
    if (answer === 'cancel' || (answer === 'clean' && !await finishFirst({ dialog, title, finish: finish([entry]) }))) return false;
    // The page of a stopped Personal has no server, so the window asks which Studio to open.
    if (key === PERSONAL && active?.key === PERSONAL) {
      await show_(await choiceSite());
      await choice.change(saved => { saved.active = null; });
    }
    await mark(key, false);
    await stopOne(key);
    return true;
  }

  async function list() {
    const saved = await choice.read();
    const keys = new Set([PERSONAL, ...Object.keys(saved.runners), ...running.keys()]);
    if (active && serverAddress(active.key)) keys.add(active.key);
    const offer = updates()?.offer;
    return { active: active?.key ?? null, failure, update: offer, items: await Promise.all([...keys].map(async key => {
      const entry = running.get(key);
      return { key, name: name(key), running: !!entry, starting: starting.has(key),
        work: entry ? await describeWork(work(entry)).catch(() => '') : '' };
    })) };
  }

  const actions = {
    list,
    async personal() { await openSite(PERSONAL); },
    async server(address) {
      const key = serverAddress(address);
      if (!key) throw new Error('Enter the full server address, including the protocol and port.');
      if (isPersonal(key)) throw new Error('This address is Personal on this computer.');
      const open = active?.key === key;
      await openSite(key);
      return { open };
    },
    async stop(key) { return { stopped: await requestStop(key) }; },
    /** This computer, and the machine it is on the server that the window shows. */
    async computer() {
      if (!serverAddress(active?.key)) return {};
      const saved = (await choice.read()).runners[active.key];
      return { ...await computer(), runnerId: saved && await enrolled(settings.runnerFolder(saved.folder)), running: running.has(active.key) };
    },
    async update() { await updates()?.accept(); },
    async later() { updates()?.later(); },
    async enroll(invitation) {
      const key = serverAddress(active?.key);
      const address = invitation?.address;
      if (!key || typeof invitation?.token !== 'string' || !serverAddress(address)) throw new Error('This invitation is not complete.');
      // An earlier enrollment ended when the owner removed its machine. Its folder stays as it is.
      if (running.has(key)) await stopOne(key);
      // A failed attempt keeps its folder, because the server may already know the key in it.
      const folder = attempts.get(key) ?? runnerFolder(key);
      attempts.set(key, folder);
      await startRunner(key, { address, folder }, invitation.token);
      attempts.delete(key);
      await choice.change(saved => { saved.runners[key] = { address, folder, on: true }; });
    },
  };

  return {
    /** Answers the window's own page. A refusal is a sentence for the person. */
    async command(site, action, value) {
      if (site !== active || !Object.hasOwn(actions, action)) return failed();
      try { return await actions[action](value) ?? {}; } catch (error) { return failed(error); }
    },
    /** Opens the remembered installation, or asks for one. Then it starts what belongs to the running set. */
    async begin() {
      const saved = await choice.read();
      enrolments = saved.runners;
      if (!saved.active) await show_(await choiceSite());
      else try { await openSite(saved.active, { restore: true }); } catch (error) {
        signal.throwIfAborted();
        failure = { key: saved.active, message: error.message };
        await show_(await choiceSite());
      }
      if (saved.personal) void start(PERSONAL).catch(() => {});
      for (const [key, runner] of Object.entries(saved.runners)) {
        if (runner.on) void startRunner(key, runner).catch(() => {});
      }
    },
    get active() { return active; },
    get service() { return running.get(PERSONAL)?.service; },
    running: () => [...running.keys()].map(key => ({ key, name: name(key) })),
    /** What the tray offers: every running installation, and the enrolled runners that are stopped. */
    installations: () => [...new Set([...running.keys(), ...Object.keys(enrolments)])]
      .map(key => ({ key, name: name(key), running: running.has(key) })),
    open: openSite, start: startSaved, requestStop,
    describeAll: () => describe([...running.values()]),
    finishAll: options => finish([...running.values()])(options),
    /** Interrupts the work, then cancels what still starts and stops every service. */
    async stopAll(cancel) {
      stopping = true;
      const results = await Promise.allSettled([...running.keys()].map(stopOne));
      cancel();
      await Promise.allSettled(starting.values());
      results.push(...await Promise.allSettled([...running.keys()].map(stopOne)));
      await active?.close?.({ forget: false });
      if (results.some(result => result.status === 'rejected')) throw new Error('Studio could not confirm a clean shutdown.');
    },
  };
}
