import { useT } from '../../i18n';
import { Icon } from '../../ui/icon';
import { Picture } from '../session/pictures';

const NAME = /[\\/]uploads[\\/]\d{4}-\d\d-\d\dT\d\d-\d\d-\d\d_(?:ccdr-web-w[a-f0-9]{24}_)?([\w.-]+)$/;
const IMAGE = /\.(?:png|jpe?g|gif|webp|svg)$/i;
export const attachmentName = (path: string) => NAME.exec(path)?.[1] ?? path.split(/[\\/]/).pop() ?? path;

/** The send route places its upload references on separate lines before the message. */
export function splitAttachments(text: string): { paths: string[]; text: string } {
  const lines = text.split(/\r?\n/), paths: string[] = [];
  for (const line of lines) {
    if (!/^@(?:\/|[A-Za-z]:[\\/])/.test(line) || !NAME.test(line)) break;
    paths.push(line.slice(1));
  }
  return { paths, text: paths.length ? lines.slice(paths.length).join('\n') : text };
}

export function AttachedFiles({ id, paths }: { id: string; paths: string[] }) {
  const t = useT();
  if (!paths.length) return null;
  return <ul className="attach-sent" role="list" aria-label={t('attach.list')}>
    {paths.map((path, index) => {
      const name = attachmentName(path);
      return <li key={index}>
        {IMAGE.test(name)
          ? <Picture src={`/api/file?session=${encodeURIComponent(id)}&raw=1&path=${encodeURIComponent(path)}`} name={name} />
          : <span className="attach-name"><Icon name="file" small />{name}</span>}
      </li>;
    })}
  </ul>;
}
