export type Source = { title: string; url: string; publisher?: string };

function host(url: string): string {
  try {
    return new URL(url).hostname;
  } catch {
    return 'источник';
  }
}

export function SourceCard({ source }: { source: Source }) {
  return (
    <a
      href={source.url}
      target="_blank"
      rel="noreferrer noopener"
      className="mt-2 block rounded-[13px] border border-line bg-surface-2 px-3 py-2 transition-colors hover:border-accent-2"
    >
      <span className="block text-[13px] leading-snug text-text">{source.title}</span>
      <span className="mt-1 block text-[11px] text-muted">{source.publisher ?? host(source.url)}, открыть источник</span>
    </a>
  );
}
