import { isAbsolute } from 'node:path';

/**
 * The sentence for a runner that could not use one of its folders, or nothing. The runner's output
 * is private apart from the folder and the permissions of this one record.
 */
export function refusedFolder(output, runnerDir) {
  for (const line of output.split('\n')) {
    let event;
    try { event = JSON.parse(line); } catch { continue; }
    if (!['join_failed', 'runner_start_failed'].includes(event?.msg)) continue;
    if (event.code === 'state_open_failed') return `The local runner could not open its folder “${runnerDir}”.`;
    const { code, folder, permissions, foreign } = event;
    if (code !== 'folder_refused' || typeof folder !== 'string' || !isAbsolute(folder) || /[\p{Cc}\p{Cf}]/u.test(folder)) continue;
    const refused = `The local runner refused the folder “${folder}”. `;
    if (foreign === true) return refused + 'It belongs to another user.';
    // Windows has no permission bits.
    if (!/^[0-7]{3}$/.test(permissions)) return refused + 'Other users can use it. Remove their access, then retry.';
    const right = parseInt(permissions, 8) & 0o022 ? 'change' : 'open';
    return refused + `Its permissions are ${permissions}, so other users can ${right} it. Remove their access, then retry.`;
  }
}
