import { execFileSync } from 'node:child_process';
import { describe, expect, it } from 'vitest';
import { buildInstallScript } from './install-script';

const token = 'a'.repeat(64);

describe('installation command', () => {
  it('omits the token argument so the installer prompts securely in the terminal', () => {
    const command = buildInstallScript('https://panel.example.com');
    execFileSync('sh', ['-n'], { input: command });
    expect(command).toContain("| sh -s -- install --url='https://panel.example.com'");
    expect(command).not.toContain('--token');
    expect(command).not.toContain('--probe-only');
    expect(() => buildInstallScript('http://panel.example.com')).toThrow();
  });
  it.each([
    'http://panel.example.com',
    'https://panel.example.com/path',
    'https://user:pass@panel.example.com',
    'https://panel.example.com?x=1',
    'https://panel.example.com#fragment',
    "https://host'$(id)'",
    'https://host\nBAD',
  ])('rejects invalid origins: %s', (origin) => {
    expect(() => buildInstallScript(origin, token)).toThrow();
  });
  it.each(['', 'short', 'g'.repeat(64), `${'a'.repeat(64)}\n`, `'; touch /tmp/unsafe; '`])(
    'rejects malformed tokens without exposing them: %s',
    (invalid) => {
      expect(() => buildInstallScript('https://panel.example.com', invalid)).toThrow(
        '注册令牌格式无效，请重新生成。',
      );
    },
  );
  it.each(['https://panel.example.com', 'https://local.vioira.com:8143', 'https://[::1]:8443'])(
    'builds a single POSIX shell command for %s with the one-time token',
    (origin) => {
      const command = buildInstallScript(origin, token);
      execFileSync('sh', ['-n'], { input: command });
      expect(command.split('\n')).toHaveLength(1);
      expect(command).toContain(
        'https://raw.githubusercontent.com/vioira/viorka-agent/main/install.sh',
      );
      expect(command).toContain(`install --url='${origin}'`);
      expect(command).toContain('--token-stdin');
      expect(command).not.toContain('--github-proxy');
      expect(command).not.toMatch(/secret|auto_update|node_id/);
    },
  );
});

it('rejects invalid re-registration inputs', () => {
  expect(() => buildInstallScript('https://panel.example.com', token, "node'; rm")).toThrow();
  expect(() => buildInstallScript('https://panel.example.com', undefined, 'node-1')).toThrow();
});

it.each([
  ['single node', undefined, false, []],
  ['re-registration', 'node-1', false, ['--reenroll-node=node-1']],
  ['batch', undefined, true, ['--registration']],
  ['probe', undefined, false, ['--probe-only'], true],
  ['probe re-registration', 'node-1', false, ['--probe-only', '--reenroll-node=node-1'], true],
  ['probe batch', undefined, true, ['--probe-only', '--registration'], true],
])('passes the %s token via stdin', (_, node, batch, flags, probeOnly) => {
  const origin = 'https://panel.example.com';
  const proxy = 'https://proxy.example.com:8443/github';
  const source = `${proxy}/https://raw.githubusercontent.com/vioira/viorka-agent/main/install.sh`;
  const command = buildInstallScript(origin, token, node, batch, `${proxy}///`, probeOnly);
  const installer = ['set -eu', 'IFS= read -r secret', 'printf "%s\\n" "$@" "$secret"'].join('\n');
  const output = execFileSync('sh', ['-s'], {
    input: `curl() { for last do :; done; [ "$last" = '${source}' ] || return 1; cat <<'INSTALLER'\n${installer}\nINSTALLER\n}\n${command}`,
    encoding: 'utf8',
  });
  expect(output.trimEnd().split('\n')).toEqual([
    'install',
    `--url=${origin}`,
    `--github-proxy=${proxy}`,
    ...flags,
    '--token-stdin',
    token,
  ]);
});

it('allows interactive probe-only installation without a token in the command', () => {
  const command = buildInstallScript(
    'https://panel.example.com',
    undefined,
    undefined,
    false,
    undefined,
    true,
  );
  execFileSync('sh', ['-n'], { input: command });
  expect(command).toContain("install --url='https://panel.example.com' --probe-only");
  expect(command).not.toContain('--token');
});

it.each([
  'https://ghfast.top',
  'https://ghproxy.net',
  'https://gh.llkk.cc',
  'https://gh-proxy.com',
])('uses %s for an interactive installation', (proxy) => {
  const command = buildInstallScript(
    'https://panel.example.com',
    undefined,
    undefined,
    false,
    proxy,
  );
  execFileSync('sh', ['-n'], { input: command });
  expect(command).toContain(`'${proxy}/https://raw.githubusercontent.com/`);
  expect(command).toContain(`--github-proxy='${proxy}'`);
});

it.each([
  '',
  'http://proxy.example.com',
  'https://user:pass@proxy.example.com',
  'https://proxy.example.com?url=',
  'https://proxy.example.com/#fragment',
  'https://proxy.example.com/a b',
  "https://proxy.example.com/'$(id)'",
  'https://proxy.example.com/\n',
])('rejects invalid proxy prefixes: %s', (proxy) => {
  expect(() =>
    buildInstallScript('https://panel.example.com', token, undefined, false, proxy),
  ).toThrow('GitHub 代理必须是有效的 HTTPS 地址。');
});

it('rejects invalid batch registration inputs', () => {
  const origin = 'https://panel.example.com';
  expect(() => buildInstallScript(origin, undefined, undefined, true)).toThrow();
  expect(() => buildInstallScript(origin, token, 'node-1', true)).toThrow();
});

it.each(['darwin', 'freebsd'])('selects the POSIX probe installer for %s', (platform) => {
  const command = buildInstallScript(
    'https://panel.test',
    token,
    undefined,
    false,
    undefined,
    false,
    platform,
  );
  execFileSync('sh', ['-n'], { input: command });
  expect(command).toContain("install.sh'");
  expect(command).toContain('--probe-only --token-stdin');
  expect(command).not.toContain('--engine');
});
it('generates elevated PowerShell input for single, batch and replacement registrations', () => {
  for (const [node, batch] of [
    [undefined, false],
    [undefined, true],
    ['node_4', false],
  ]) {
    const command = buildInstallScript(
      'https://panel.test',
      token,
      node,
      batch,
      'https://proxy.example',
      false,
      'windows',
    );
    expect(command).toContain(
      'https://proxy.example/https://raw.githubusercontent.com/vioira/viorka-agent/main/install.ps1',
    );
    expect(command).toContain(`'${token}' | & $f -Url 'https://panel.test'`);
    expect(command).toContain('-TokenStdin');
    expect(command.includes('-Registration')).toBe(batch);
    expect(command.includes("-ReenrollNode 'node_4'")).toBe(Boolean(node));
    expect(command).not.toContain('powershell.exe');
    expect(command).not.toContain('install.sh');
    expect(command.split(token)).toHaveLength(2);
  }
  expect(
    buildInstallScript(
      'https://panel.test',
      undefined,
      undefined,
      false,
      undefined,
      false,
      'windows',
    ),
  ).not.toContain('-TokenStdin');
  expect(() =>
    buildInstallScript('https://panel.test', token, undefined, false, undefined, false, 'unknown'),
  ).toThrow();
});
