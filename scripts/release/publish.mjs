import { openAsBlob } from 'node:fs';
import { join } from 'node:path';

// No update of an existing release. The last request is the only one that can publish.
export async function publish(dir, files, build, env, request) {
  const { GITHUB_REPOSITORY: repository, GH_TOKEN: token } = env;
  if (build.mode !== 'signed' || env.GITHUB_EVENT_NAME !== 'workflow_dispatch' ||
      env.GITHUB_ACTIONS !== 'true' || env.ACT || !token || !/^[\w.-]+\/[\w.-]+$/.test(repository)) {
    throw Error('Publication requires a signed manual GitHub Actions run');
  }
  if (!env.VERIFIED_CHECKSUMS || files.find(file => file.name === 'SHA256SUMS')?.sha256 !== env.VERIFIED_CHECKSUMS) {
    throw Error('These downloads differ from the verified run');
  }
  const { version, revision } = build;
  const repo = '/repos/' + repository;
  async function api(method, path, payload) {
    const upload = payload instanceof Blob;
    const response = await request((upload ? 'https://uploads.github.com' : 'https://api.github.com') + repo + path, {
      method, redirect: 'error',
      headers: {
        authorization: 'Bearer ' + token,
        accept: 'application/vnd.github+json',
        'content-type': upload ? 'application/octet-stream' : 'application/json',
      },
      body: upload ? payload : JSON.stringify(payload),
    });
    if (method === 'GET' && path.startsWith('/git/ref/') && response.status === 404) return null;
    if (!response.ok) throw Error(`${method} ${path} failed (${response.status})`);
    return response.json();
  }
  async function checkTag() {
    const ref = await api('GET', '/git/ref/tags/' + version);
    if (ref && (ref.object.type !== 'commit' || ref.object.sha !== revision)) {
      throw Error('The version tag does not point to this revision');
    }
  }
  function checkDraft(draft) {
    if (!Number.isSafeInteger(draft.id) || draft.draft !== true || draft.prerelease !== false ||
        draft.tag_name !== version || draft.target_commitish !== revision) throw Error('Unexpected release draft');
  }
  await checkTag();
  const draft = await api('POST', '/releases', {
    tag_name: version, name: 'LGTM Studio ' + version, target_commitish: revision,
    draft: true, prerelease: false, make_latest: 'false',
    body: `Source revision: ${revision}\n\nDesktop packages for macOS on Apple silicon, Windows x86-64 and Debian Linux x86-64. The dedicated server uses Docker Compose on Linux x86-64. See server-setup.md for installation. Verify the downloads against SHA256SUMS.`,
  });
  checkDraft(draft);
  const path = '/releases/' + draft.id;
  for (const file of files) {
    await api('POST', path + '/assets?name=' + encodeURIComponent(file.name), await openAsBlob(join(dir, file.name)));
  }
  const current = await api('GET', path);
  checkDraft(current);
  if (current.id !== draft.id || current.assets.length !== files.length ||
      !files.every(file => current.assets.some(asset => asset.name === file.name &&
        asset.state === 'uploaded' && asset.size === file.size && asset.digest === 'sha256:' + file.sha256))) {
    throw Error('Draft assets differ from the verified downloads');
  }
  await checkTag();
  await api('PATCH', path, { draft: false, prerelease: false, make_latest: 'true' });
}
