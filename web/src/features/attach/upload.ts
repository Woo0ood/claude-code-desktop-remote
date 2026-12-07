import { clientId } from '../../api/http';

// mobile/index.js enforces this limit on the bytes it receives.
export const MAX_UPLOAD = 95 * 1024 * 1024;
export const isPicture = (file: File) => file.type.startsWith('image/');
const LONG_SIDE = 2048;
const STALL_MS = 90000;

export async function shrinkPhoto(file: File): Promise<File> {
  // Keep animated GIFs and vector artwork as they are.
  if (!/^image\/(jpeg|png|webp|avif|heic|heif)$/.test(file.type) || typeof createImageBitmap !== 'function') return file;
  let bitmap: ImageBitmap | undefined;
  try {
    bitmap = await createImageBitmap(file);
    const scale = LONG_SIDE / Math.max(bitmap.width, bitmap.height);
    if (scale >= 1) return file;
    const canvas = document.createElement('canvas');
    canvas.width = Math.max(1, Math.round(bitmap.width * scale));
    canvas.height = Math.max(1, Math.round(bitmap.height * scale));
    const context = canvas.getContext('2d', { alpha: false });
    if (!context) return file;
    context.fillStyle = '#fff';
    context.fillRect(0, 0, canvas.width, canvas.height);
    context.drawImage(bitmap, 0, 0, canvas.width, canvas.height);
    const jpeg = await new Promise<Blob | null>(resolve => canvas.toBlob(resolve, 'image/jpeg', 0.85));
    return jpeg ? new File([jpeg], file.name.replace(/\.[^.]+$/, '') + '.jpg', { type: 'image/jpeg' }) : file;
  } catch {
    // The browser may not decode this image. Its original file can still be sent.
    return file;
  } finally {
    bitmap?.close();
  }
}

/** The upload route uses a timestamp with second precision. Unique names keep equal basenames apart. */
function uploadName(file: File, id: string): string {
  const prefix = `ccdr-web-${id}_`;
  const name = file.name.replace(/[^\w.-]/g, '_') || 'upload.bin';
  const extension = /\.[\w-]{1,12}$/.exec(name)?.[0] ?? '';
  return prefix + name.slice(0, name.length - extension.length).slice(0, 120 - prefix.length - extension.length) + extension;
}

export type UploadProblem = 'offline' | 'timeout' | 'size' | 'failed' | 'unpaired';
type UploadResult = { path: string } | { problem: UploadProblem };

export function upload(file: File, id: string, signal: AbortSignal, progress: (percent: number) => void): Promise<UploadResult> {
  if (!navigator.onLine || signal.aborted) return Promise.resolve({ problem: 'offline' });
  return new Promise(resolve => {
    const xhr = new XMLHttpRequest();
    let timer: ReturnType<typeof setTimeout>;
    const abort = () => xhr.abort();
    const finish = (result: UploadResult) => {
      clearTimeout(timer);
      signal.removeEventListener('abort', abort);
      resolve(result);
    };
    const watch = () => {
      clearTimeout(timer);
      timer = setTimeout(() => { finish({ problem: 'timeout' }); abort(); }, STALL_MS);
    };
    xhr.upload.onprogress = e => {
      watch();
      if (e.lengthComputable) progress(Math.min(100, Math.round(e.loaded * 100 / e.total)));
    };
    xhr.onload = () => {
      const result = xhr.response as { ok?: boolean; path?: unknown } | null;
      if (xhr.status >= 200 && xhr.status < 300 && result?.ok && typeof result.path === 'string' && result.path) {
        finish({ path: result.path });
      } else {
        finish({ problem: xhr.status === 413 ? 'size' : xhr.status === 401 ? 'unpaired' : 'failed' });
      }
    };
    xhr.onerror = () => finish({ problem: navigator.onLine ? 'failed' : 'offline' });
    xhr.onabort = () => finish({ problem: 'offline' });
    try {
      xhr.open('POST', '/api/upload');
      xhr.responseType = 'json';
      xhr.setRequestHeader('X-Baton-Client', clientId);
      xhr.setRequestHeader('X-Filename', uploadName(file, id));
      xhr.setRequestHeader('Content-Type', 'application/octet-stream');
      signal.addEventListener('abort', abort, { once: true });
      watch();
      xhr.send(file);
    } catch {
      finish({ problem: 'failed' });
    }
  });
}
