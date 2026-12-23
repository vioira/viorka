import { formatIPRegion } from '@/utils/ip-region';

const flags = import.meta.glob<string>('/node_modules/flag-icons/flags/4x3/??.svg', {
  eager: true,
  import: 'default',
  query: '?url&no-inline',
});

export function CountryFlag({
  code = '',
  standalone = false,
  className = '',
}: {
  code?: string;
  standalone?: boolean;
  className?: string;
}) {
  const country = code.trim().toLowerCase();
  const src =
    /^[a-z]{2}$/.test(country) && flags[`/node_modules/flag-icons/flags/4x3/${country}.svg`];
  const name = standalone ? formatIPRegion(country) : undefined;
  return src ? (
    <img
      width={20}
      height={15}
      src={src}
      loading="lazy"
      decoding="async"
      alt={name ?? ''}
      title={name}
      className={`inline-block shrink-0 align-middle ${className}`}
    />
  ) : null;
}
