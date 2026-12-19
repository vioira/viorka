export const invalidTimeZoneMessage = '请选择常用时区或输入有效的 IANA 时区，例如 Asia/Shanghai。';

export function isTimeZone(value: string): boolean {
  // Intl also accepts numeric offsets in some browsers. The panel needs a named zone.
  if (!value || value === 'Local' || /^[+-]/.test(value)) return false;
  try {
    new Intl.DateTimeFormat('en', { timeZone: value });
    return true;
  } catch {
    return false;
  }
}
