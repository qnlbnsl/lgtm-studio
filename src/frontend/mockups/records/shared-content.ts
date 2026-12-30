import { workspace } from './shared';
import { FolderScanRefusal, ProjectService } from '@lgtm/api/projects';
// Invented folders only. The unchanged product client applies its normal timeout.
export function contentWorkspace() {
  return workspace().answer(ProjectService.method.listFolders, (req, context) => {
    if (req.path === '/sample/loading') return new Promise<never>((_resolve, reject) => {
      if (context.signal.aborted) reject(context.signal.reason);
      else context.signal.addEventListener('abort', () => reject(context.signal.reason), { once: true });
    });
    if (req.path === '/sample/error') return { refusal: FolderScanRefusal.NOT_FOUND };
    return {
      resolvedPath: req.path === '~' ? '/sample' : req.path,
      cut: req.path === '/sample/cut',
      folders: req.path.endsWith('/empty') ? [] : [
        { name: 'garden', isRepository: true }, { name: 'notes', isRepository: false },
        { name: 'empty', isRepository: false }, { name: '.drafts', isRepository: false },
      ],
    };
  });
}
