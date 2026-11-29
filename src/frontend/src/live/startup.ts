// The existing connection badge and its menu also explain recovery. The mock
// can supply the same counts without an engine connection.
import type { Connection } from '../types';
import { t } from '../texts';

/** While the service starts, the live connection counts the agents it has recovered. */
export type StartingConnection = Connection & { starting?: { recovered: number; total: number } };
export const connectionWord = (connection: StartingConnection): string => connection.starting
  ? t('live.startup.connection_word.starting_recovered_total', { recovered: connection.starting.recovered, total: connection.starting.total })
  : ({ live: t('live.startup.connection_word.live'), reconnecting: t('live.startup.connection_word.reconnecting'), offline: t('live.startup.connection_word.offline') } as Record<string, string>)[connection.status];
