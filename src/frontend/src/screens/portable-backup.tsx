import { Code, ConnectError } from '@connectrpc/connect';
import { useState } from 'preact/hooks';
import { HARNESSES } from '../data';
import { href, Icon } from '../lib';
import { actionOptions, requestKey } from '../server/agent-actions';
import { SAMPLE } from '../server/address';
import { downloadSetup, readSetup, type SetupFile } from '../server/portable-setup';
import { serviceSettings, settingsOffered } from '../server/settings';
import { captureSession, currentRepositorySnapshot, expireSession, type SessionScope } from '../server/sync';
import { t } from '../texts';

interface Review {
  scope: SessionScope;
  revision: bigint;
  interval: number;
  replace: boolean;
  key: string;
  // Clearing the saved checklist has its own confirmation, without a file.
  setup?: SetupFile;
}

function Inventory({ list }: { list: SetupFile['checklist'] }) {
  return <>
    <p><strong>{t('backup.harnesses')}</strong> · {list.harnesses.map(id => HARNESSES[id]?.name ?? id).join(', ') || t('backup.empty')}</p>
    <p><strong>{t('backup.repositories')}</strong> · {list.repositories.length}</p>
    {list.repositories.length > 0 && <ul class="svc-lines">
      {list.repositories.map(repo => <li key={repo.letters}>
        <code>{repo.letters}</code> {t(repo.tracked ? 'backup.tracked' : 'backup.local')}
      </li>)}
    </ul>}
  </>;
}

export function PortableBackup() {
  const [review, setReview] = useState<Review>();
  const [operation, setOperation] = useState<'download' | 'preview' | 'confirm'>();
  const busy = operation !== undefined;
  const [error, setError] = useState<{ message: string; revision?: bigint }>();
  const [notice, setNotice] = useState('');
  const scope = captureSession();
  if (!scope || scope.url === SAMPLE || !settingsOffered()) return <p>{t('backup.unavailable')}</p>;
  const current = serviceSettings()?.settings;
  const checklist = current?.setupChecklist;
  const localRepos = currentRepositorySnapshot()?.repos;
  const pending = review?.scope === scope ? review : undefined;
  const stale = pending && pending.revision !== current?.revision;
  // The watch may publish our write before the reply. Preserve a lost reply's
  // warning for that revision, but require a fresh review on the next change.
  const failedAtCurrentRevision = error?.revision !== undefined && error.revision === current?.revision;
  const feedback = stale && operation !== 'confirm' && !failedAtCurrentRevision
    ? t('backup.changed') : error?.message;

  const reset = () => {
    setError(undefined);
    setNotice('');
    setReview(undefined);
  };
  const download = async () => {
    setOperation('download');
    setError(undefined);
    setNotice('');
    try {
      const { setup } = await scope.clients.settings.getPortableSetup({}, { signal: scope.signal });
      if (!setup) throw new Error();
      if (scope.isCurrent()) downloadSetup(setup);
    } catch (e) {
      if (!expireSession(scope, e)) setError({ message: t('backup.download_failed') });
    } finally { setOperation(undefined); }
  };
  const preview = async (file?: File) => {
    reset();
    if (!current) return;
    setOperation('preview');
    try {
      const setup = file ? await readSetup(file) : undefined;
      if (scope.isCurrent()) setReview({ scope, setup, key: requestKey(), revision: current.revision,
        interval: current.siteCheckIntervalSeconds ?? 15, replace: !!checklist });
    } catch {
      setError({ message: t('backup.invalid') });
    } finally { setOperation(undefined); }
  };
  const confirm = async () => {
    if (!pending || busy || stale || !scope.isCurrent()) return;
    setOperation('confirm');
    setError(undefined);
    try {
      await scope.clients.settings.restorePortableSetup({
        baseRevision: pending.revision, setup: pending.setup,
        replaceChecklist: !!pending.setup && pending.replace, clearChecklist: !pending.setup,
      }, actionOptions(scope, pending.key, scope.signal));
      if (scope.isCurrent()) {
        setReview(undefined);
        setNotice(t(pending.setup ? 'backup.restored' : 'backup.cleared'));
      }
    } catch (e) {
      if (!expireSession(scope, e) && scope.isCurrent()) {
        setError({
          message: t(e instanceof ConnectError && e.code === Code.Aborted ? 'backup.changed' : 'backup.failed'),
          revision: serviceSettings()?.settings?.revision,
        });
      }
    } finally { setOperation(undefined); }
  };

  return <div class="portable-backup" aria-busy={busy}>
    <section>
      <p>{t('backup.includes')}</p>
      <p>{t('backup.excludes')}</p>
      <p>{t('backup.scope')}</p>
      {!!localRepos?.length && <details>
        <summary>{t('backup.codes')}</summary>
        <p>{t('backup.names')}</p>
        <ul class="svc-lines">
          {localRepos.map(repo => <li key={repo.id}><code>{repo.prefix}</code> <bdi>{repo.name}</bdi></li>)}
        </ul>
      </details>}
      <button type="button" class="btn" disabled={busy || !current} onClick={download}>
        <Icon name="download" size={14} />{t('backup.download')}
      </button>
    </section>
    <section>
      <label for="setup-file"><strong>{t('backup.choose')}</strong></label>
      <p id="setup-file-help">{t('backup.choose_hint')}</p>
      <input type="file" id="setup-file" accept=".json,application/json" aria-describedby="setup-file-help"
        disabled={busy || !current} onChange={e => {
          const file = e.currentTarget.files?.[0];
          e.currentTarget.value = '';
          if (file) void preview(file);
        }} />
    </section>
    {notice && <p role="status" class="success-text">{notice}</p>}
    {feedback && <p role="alert" class="error-text">{feedback}</p>}
    {pending && <section class="svc-card svc-card-defaults">
      {pending.setup ? <>
        <h2>{t('backup.review')}</h2>
        <p>{t('backup.current', { before: pending.interval, after: pending.setup.siteCheckIntervalSeconds })}</p>
        <Inventory list={pending.setup.checklist} />
        <p>{t('backup.safety')}</p>
        {pending.replace && <strong>{t('backup.replace_warning')}</strong>}
      </> : <p>{t('backup.clear_warning')}</p>}
      <div class="row" style="flex-wrap:wrap">
        <button type="button" class="btn primary" disabled={busy || stale} onClick={confirm}>
          {t(!pending.setup ? 'backup.remove' : pending.replace ? 'backup.replace' : 'backup.restore')}
        </button>
        <button type="button" class="btn" disabled={busy} onClick={reset}>{t('backup.cancel')}</button>
      </div>
    </section>}
    {checklist && <section>
      <h2>{t('backup.checklist')}</h2>
      <Inventory list={checklist} />
      <p>{t('backup.sign_in', { a: children => <a class="link" href={href('/harnesses')}>{children}</a> })}</p>
      <p>{t('backup.relink', { a: children => <a class="link" href={href('/machines')}>{children}</a> })}</p>
      {!pending && <button type="button" class="btn" disabled={busy} onClick={() => void preview()}>{t('backup.clear')}</button>}
    </section>}
  </div>;
}
