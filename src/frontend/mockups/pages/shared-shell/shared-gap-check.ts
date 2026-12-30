// Title: LGTM Studio unanswered call demonstration
import { prepare, website } from '../../host/runtime';
import { SettingsService } from '@lgtm/api/settings';
import { ConnectError, Code } from '@connectrpc/connect';
prepare('light', '/home');
const { workspace } = await import('../../records/shared');
// Home calls SettingsService/ListSessionReports, which the fixture does not answer.
// This optional call leaves the rest of the signed-in page usable.
const server = workspace();
server.answer(SettingsService.method.listSessionReports, () => { throw new ConnectError('No session report records for this demonstration', Code.Unimplemented); });
await website(server);
