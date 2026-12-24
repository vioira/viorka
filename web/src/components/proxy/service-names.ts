import { countryFlagEmoji } from '@/utils/ip-region';

function flaggedNodeName(nodeName: string, countryCode?: string) {
  return /^\p{Regional_Indicator}{2}/u.test(nodeName)
    ? nodeName
    : countryFlagEmoji(countryCode) + nodeName;
}

export function suggestedServiceName(nodeName: string, presetName: string, countryCode?: string) {
  return `${flaggedNodeName(nodeName, countryCode)}-${presetName}`;
}

export function suggestedRelayName(landingName: string, entryName: string, countryCode?: string) {
  const entry = flaggedNodeName(entryName, countryCode);
  return `${landingName}→${entry}${entry.endsWith('中转') ? '' : '中转'}`;
}

export function serviceNameIssue(name: string, label: '服务名称' | '线路名称') {
  if (!name) return `请填写${label}`;
  if (new TextEncoder().encode(name).length > 128) return `${label}最多 128 字节，请缩短名称`;
  return '';
}
