// Rebuild the checked-in table with Playwright 1.62.1 and Chromium 156.
// Only the generator depends on Chromium. Panel builds and runs without it.
import { writeFileSync } from 'node:fs';
import { createRequire } from 'node:module';

const { chromium } = createRequire(import.meta.url)('playwright');
const browser = await chromium.launch({ executablePath: process.env.CHROMIUM });
try {
  const page = await browser.newPage({ locale: 'zh-CN' });
  const order = await page.evaluate(() => {
    const han = ['〇', '沈阳', '藏文', '重庆'];
    for (let code = 0x3400; code <= 0x9fff; code++) {
      const character = String.fromCodePoint(code);
      if (/\p{Unified_Ideograph}/u.test(character)) han.push(character);
    }
    han.sort((a, b) => a.localeCompare(b, 'zh-CN'));
    for (const [pair, next] of [['沈阳', '沈'], ['藏文', '臓'], ['重庆', '崇']]) {
      if (han[han.indexOf(pair) + 1] !== next) throw Error('Check Han contractions in relay_collation.go');
    }
    return han.filter((v) => v.length === 1).join('').match(/.{1,80}/gu).join('\n');
  });
  writeFileSync(new URL('../internal/storage/relay_zh.txt', import.meta.url), order + '\n');
} finally {
  await browser.close();
}
