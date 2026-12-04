import { create, type MessageInitShape } from '@bufbuild/protobuf';
import { ThreadItemSchema, ThreadToolSchema } from '@lgtm/api/agents';
import { messageReferences } from '../../src/server/agent-thread';
import { toolEditPath } from '../../src/tool-output';

declare global {
  interface Window {
    readMessageReferences: (item: MessageInitShape<typeof ThreadItemSchema>) => ReturnType<typeof messageReferences>;
    readToolEditPath: (tool: MessageInitShape<typeof ThreadToolSchema>) => string | undefined;
  }
}

window.readMessageReferences = (item) => messageReferences(create(ThreadItemSchema, item));
window.readToolEditPath = (tool) => toolEditPath(create(ThreadToolSchema, tool));
