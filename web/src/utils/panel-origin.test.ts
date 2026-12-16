import { expect, it } from 'vitest';
import { buildInstallScript } from '@/components/registration/install-script';
import origins from '../../../api/agent/v1/panel-origins.json';
import { panelOrigin } from './panel-origin';

it.each(origins)('checks the shared Panel and Agent address %s', (raw, expected) => {
  const { origin, error } = panelOrigin(raw);
  expect(origin).toBe(expected);
  expect(Boolean(error)).toBe(!expected);
  if (expected) {
    const script = buildInstallScript(origin);
    expect(script).toContain(`--url='${origin}'`);
    expect(script).toContain(`-Url "${origin}"`);
  } else {
    expect(() => buildInstallScript(raw)).toThrow();
  }
});

it('reserves loopback HTTP for a local Panel', () => {
  expect(panelOrigin('http://127.0.0.2:80').origin).toBe('http://127.0.0.2');
  expect(panelOrigin('http://127.example').origin).toBe('');
  expect(panelOrigin('http://localhost', 'https://panel.test').origin).toBe('');
  expect(() => buildInstallScript('http://localhost')).toThrow();
});
