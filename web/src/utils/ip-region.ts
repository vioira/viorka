const regionNames = new Intl.DisplayNames(['zh-CN'], { type: 'region' });
const englishRegionNames = new Intl.DisplayNames(['en'], { type: 'region' });

// GeoIP providers may repeat the region as the city in either Chinese or English.
const regionLabels: Readonly<Record<string, { name: string; alias: RegExp }>> = {
  HK: { name: '中国香港', alias: /^(?:香港(?:特别行政区|特別行政區)?|Hong Kong(?: SAR)?)$/i },
  TW: { name: '中国台湾', alias: /^(?:[台臺][湾灣]省?|Taiwan)$/i },
  MO: { name: '中国澳门', alias: /^(?:澳[门門](?:特别行政区|特別行政區)?|Maca[ou](?: SAR)?)$/i },
};

// Only display and search use the prefixed codes. Keep flags and filters keyed by ISO code.
export function formatRegionCode(countryCode = '') {
  const code = countryCode.trim().toUpperCase();
  return regionLabels[code] ? `CN${code}` : code;
}

export function countryFlagEmoji(countryCode = '') {
  const code = countryCode.trim().toUpperCase();
  if (!/^[A-Z]{2}$/.test(code) || code === 'ZZ' || regionNames.of(code) === code) return '';
  // Regional indicator symbols start at U+1F1E6 for A.
  const offset = 0x1f1e6 - 'A'.charCodeAt(0);
  return String.fromCodePoint(offset + code.charCodeAt(0), offset + code.charCodeAt(1));
}

export function formatIPRegion(countryCode = '', region = ''): string {
  const code = countryCode.trim().toUpperCase();
  if (!/^[A-Z]{2}$/.test(code)) return '地区未知';
  const label = regionLabels[code];
  const country = label?.name ?? regionNames.of(code) ?? code;
  const trimmed = region.trim();
  if (!trimmed || trimmed === country) return country;
  if (label?.alias.test(trimmed.replace(/^(?:中国|中國)/, ''))) return country;
  const englishCountry = englishRegionNames.of(code);
  if (englishCountry && trimmed.toLowerCase() === englishCountry.toLowerCase()) return country;
  return label || /^[A-Za-z0-9]/.test(trimmed) ? `${country} ${trimmed}` : `${country}${trimmed}`;
}

export function sessionCountryCode(location = ''): string | undefined {
  return /^([A-Z]{2})(?: \/ |$)/.exec(location.trim())?.[1];
}

export function sessionRegion(location = ''): string {
  const value = location.trim();
  const [countryCode, ...regions] = value.split(' / ');
  if (/^[A-Z]{2}$/.test(countryCode)) {
    return formatIPRegion(countryCode, regions.at(-1)?.trim());
  }
  return !value || value === '归属地未知' ? formatIPRegion() : value;
}
