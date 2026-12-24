// Run with the repository's Node.js version: node deploy/test/listener-controls-test.mjs
import assert from 'node:assert/strict';
import childProcess from 'node:child_process';
import { mkdtemp, readFile, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { promisify } from 'node:util';

const here = fileURLToPath(new URL('.', import.meta.url));
const run = promisify(childProcess.execFile);

function runControl(command, args, env) {
  return run(command, args, { env, timeout: 30_000 }).then(
    result => ({ ...result, code: 0 }),
    error => error,
  );
}

async function postgresControl(scratch) {
  const fixture = join(scratch, 'docker.bash');
  const observed = join(scratch, 'docker-observed');
  await writeFile(fixture, `
docker() {
    case "$1 $2" in
        'volume create') printf '%s\\n' "$5" ;;
        'volume rm') ;;
        'run --detach')
            local flag
            while (( $# )); do
                flag=$1
                shift
                if [[ $flag == --publish ]]; then
                    printf 'publish %s\\n' "$1" >> "$LISTENER_CONTROL_OBSERVED"
                    break
                fi
            done
            printf '%064d\\n' 1 ;;
        'ps -aq') printf '%064d\\n' 1 ;;
        'rm -f') ;;
        'exec -i') cat >/dev/null; printf '1\\n' ;;
        'port '*)
            printf 'lookup %s %s\\n' "$2" "$3" >> "$LISTENER_CONTROL_OBSERVED"
            printf '127.0.0.1:8787\\n' ;;
        *) return 99 ;;
    esac
}
# Keep timed Docker calls inside this fixture.
timeout() {
    shift
    "$@"
}
`);
  await run('bash', ['-n', fixture]);
  const marker = join(scratch, 'wrapped-command-ran');
  const exit = await runControl('bash', [
    join(here, 'with-postgres.sh'), '--', 'bash', '-c', 'touch -- "$1"', '_', marker,
  ], { ...process.env, BASH_ENV: fixture, LISTENER_CONTROL_OBSERVED: observed });
  await assert.rejects(readFile(marker), { code: 'ENOENT' }, 'The wrapped command ran with a reserved port');
  const [publish, lookup] = (await readFile(observed, 'utf8')).trim().split('\n');
  // Docker chooses the loopback port, so parallel wrappers never race for one. A fixed host port
  // is never 8787.
  assert.match(publish, /^publish 127\.0\.0\.1:(?:(?!8787:)\d+)?:5432$/);
  assert.equal(lookup, 'lookup ' + '1'.padStart(64, '0') + ' 5432/tcp');
  assert.equal(exit.code, 1, exit.stderr || exit.message);
}

const scratch = await mkdtemp(join(tmpdir(), 'lgtm-listener-control-'));
const description = 'PostgreSQL rejects a reported binding on port 8787 before running the command';
try {
  await postgresControl(scratch);
  console.log(`ok 1 - ${description}`);
} catch (error) {
  console.log(`not ok 1 - ${description}`);
  console.error(error);
  process.exitCode = 1;
} finally {
  await rm(scratch, { recursive: true, force: true });
}
