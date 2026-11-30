export function formatSoftwareVersion(value?: string | null): string {
  return (value?.trim() ?? '').replace(/^v?(?=\d)/i, 'v');
}
