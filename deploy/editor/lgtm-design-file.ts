type BuildDesign = () => Uint8Array | Promise<Uint8Array>

interface DesignFile {
  readonly notice?: string
  save(revision: number, build: BuildDesign): Promise<boolean>
}

const etagPattern = /^"[0-9a-f]{64}"$/
export const designFiles = new WeakMap<object, DesignFile>()

// requestKey names one save. A page over plain HTTP on the network has no crypto.randomUUID.
function requestKey(): string {
  if (typeof crypto.randomUUID === 'function') return crypto.randomUUID()
  return Array.from(crypto.getRandomValues(new Uint8Array(16)), (byte) => byte.toString(16).padStart(2, '0')).join('')
}

// The frame key authenticates both requests without sending the browser's cookies. The frame is
// served over HTTPS, or over plain HTTP when the website's page is plain.
export function frameDesignFile(url: URL, response: Response, origin: string): DesignFile | null {
  if ((url.protocol !== 'https:' && url.protocol !== 'http:') || url.origin !== origin ||
      !/^\/files\/[^/]+\.(fig|pen)$/i.test(url.pathname) ||
      !url.searchParams.get('lgtm_frame') || response.headers.get('Lgtm-Design-File') !== '1') {
    return null
  }
  const notice = response.headers.get('Lgtm-Design-Read-Only') === '1'
    ? 'This revision is read-only. Use Save As to keep your edits in a copy.'
    : undefined
  const href = url.href
  const pencilImport = /\.pen$/i.test(url.pathname)
  let etag = response.headers.get('ETag') ?? ''
  let pending: { revision: number; key: string; body: Uint8Array<ArrayBuffer> } | undefined
  let saving = false

  async function send(save: NonNullable<typeof pending>): Promise<void> {
    const result = await fetch(href, {
      method: 'PUT',
      credentials: 'omit',
      redirect: 'error',
      headers: {
        'Content-Type': 'application/octet-stream',
        'If-Match': etag,
        'Lgtm-Request-Key': save.key
      },
      body: save.body
    })
    const next = result.headers.get('ETag') ?? ''
    if (result.status === 204 && etagPattern.test(next)) {
      etag = next
      pending = undefined
      return
    }
    if (result.status >= 400 && result.status < 500) pending = undefined
    if (result.status === 412) throw new Error('The file changed since you opened it.')
    if (result.status === 413) throw new Error('The file is larger than 64 MiB.')
    throw new Error('The design file could not be saved.')
  }

  return {
    notice,
    async save(revision, build) {
      if (notice) throw new Error(notice)
      if (saving) return false
      if (pencilImport) throw new Error('This version of OpenPencil cannot save .pen files.')
      if (!etagPattern.test(etag)) throw new Error('The design file has no version to save against.')
      saving = true
      try {
        if (pending) {
          const previous = pending.revision
          await send(pending)
          if (previous === revision) return true
        }
        pending = { revision, key: requestKey(), body: new Uint8Array(await build()) }
        await send(pending)
        return true
      } finally {
        saving = false
      }
    }
  }
}

// The tab and the save actions share the editor state as their key.
export const liveDrawings = new WeakMap<object, {
  status: { value: string }
  pending: { value: boolean }
}>()
