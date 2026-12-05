import { create, type MessageInitShape } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { Code, ConnectError, type ConnectRouter, type HandlerContext } from '@connectrpc/connect';
import { ChannelKind, PostKind, PostSchema, PostStatus, WorkService, type WatchPostsResponseSchema } from '@lgtm/api/work';

export function registerBoard(router: ConnectRouter, needSession: (ctx: HandlerContext) => void) {
  const channel = { id: 'ch-console-leads', projectId: 'console', kind: ChannelKind.LEADS, name: 'Leads' };
  let post = create(PostSchema, {
    id: 'p60', projectId: channel.projectId, channelId: channel.id, sequence: 1n, authorAgentId: 'console-lead',
    kind: PostKind.NOTE, text: 'The next sprint is ready for review.', status: PostStatus.NO_REPLY_NEEDED,
    sentAt: timestampFromMs(Date.now()),
  });
  type Change = MessageInitShape<typeof WatchPostsResponseSchema>;
  const watchers = new Set<(change: Change) => void>();
  let position = 0n;
  router.service(WorkService, {
    async *watchChannels(req, ctx) {
      needSession(ctx);
      yield { change: { case: 'all', value: { channels: req.projectId === channel.projectId ? [channel] : [] } } };
      await new Promise<void>((done) => {
        if (ctx.signal.aborted) done();
        else ctx.signal.addEventListener('abort', () => done(), { once: true });
      });
    },
    async *watchPosts(req, ctx) {
      needSession(ctx);
      const visible = req.projectId === channel.projectId;
      const queue: Change[] = [{ position: { value: position }, change: { case: 'all', value: { posts: visible ? [post] : [] } } }];
      let wake: (() => void) | undefined;
      const push = (change: Change) => { queue.push(change); wake?.(); };
      const stop = () => wake?.();
      if (visible) watchers.add(push);
      ctx.signal.addEventListener('abort', stop, { once: true });
      try {
        while (!ctx.signal.aborted) {
          const next = queue.shift();
          if (next) yield next;
          else await new Promise<void>((resolve) => { wake = resolve; });
        }
      } finally {
        watchers.delete(push);
        ctx.signal.removeEventListener('abort', stop);
      }
    },
    listPosts(req, ctx) {
      needSession(ctx);
      const visible = req.projectId === channel.projectId && req.channelId === channel.id &&
        (req.beforeSequence === 0n || req.beforeSequence > post.sequence);
      return { posts: visible ? [post] : [] };
    },
    purgePost(req, ctx) {
      needSession(ctx);
      if (!ctx.requestHeader.get('Lgtm-Request-Key')) throw new ConnectError('The request key is invalid.', Code.InvalidArgument);
      if (req.postId !== post.id) throw new ConnectError('The post was not found.', Code.NotFound);
      if (!post.purged) {
        post = create(PostSchema, { ...post, text: 'The owner purged this post.', purged: true });
        const change: Change = { position: { value: ++position }, change: { case: 'saved', value: post } };
        for (const push of watchers) push(change);
      }
      return { post };
    },
  });
}
