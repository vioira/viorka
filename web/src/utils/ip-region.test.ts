import { expect, it } from 'vitest';
import { countryFlagEmoji, formatIPRegion, formatRegionCode, sessionRegion } from './ip-region';

it.each([
  ['JP', '🇯🇵'],
  [' hk ', '🇭🇰'],
  ['MO', '🇲🇴'],
  ['TW', '🇹🇼'],
  ['CNHK', ''],
  ['XX', ''],
  ['ZZ', ''],
  ['', ''],
  [undefined, ''],
])('根据原始地区代码 %s 生成旗帜，未知地区留空', (code, flag) => {
  expect(countryFlagEmoji(code)).toBe(flag);
});

it.each([
  ['US', '美国'],
  ['CN / 浙江 / 杭州', '中国杭州'],
  ['CN / 浙江', '中国浙江'],
  ['SG / 新加坡', '新加坡'],
  ['HK / 香港 / Hong Kong', '中国香港'],
  ['HK / 中國香港特別行政區', '中国香港'],
  ['HK / 香港 / 九龙', '中国香港 九龙'],
  ['MO / Macau', '中国澳门'],
  ['MO / Macao', '中国澳门'],
  ['MO / 澳门特别行政区', '中国澳门'],
  ['TW / 臺灣', '中国台湾'],
  ['TW / 台湾省 / 台北市', '中国台湾 台北市'],
  ['内网 / 非公网地址', '内网 / 非公网地址'],
  ['未记录', '未记录'],
  ['归属地未知', '地区未知'],
  [undefined, '地区未知'],
])('formats the recorded session location %s', (location, expected) => {
  expect(sessionRegion(location)).toBe(expected);
});

it('normalizes region inputs without treating display codes as GeoIP data', () => {
  expect(formatIPRegion(' hk ', ' 香港 ')).toBe('中国香港');
  expect(formatRegionCode(' tw ')).toBe('CNTW');
  expect(formatRegionCode()).toBe('');
  expect(formatIPRegion('CNHK')).toBe('地区未知');
});
