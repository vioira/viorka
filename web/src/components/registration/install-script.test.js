import { execFileSync, spawnSync } from 'node:child_process';
import { mkdtempSync, readdirSync, rmdirSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { describe, expect, it } from 'vitest';
import { buildInstallScript, buildUninstallScript } from './install-script';

const token = 'a'.repeat(64);
const routerNode = 'b'.repeat(64);
const routerProxy = 'https://ghfast.top';
const routerOrigin = 'https://panel.example.com';
const routerCommand = buildInstallScript(routerOrigin, token, routerNode, false, routerProxy);
const longProxy = 'https://proxy.example/github/'.padEnd(1200, 'x');

describe('installation command', () => {
  it('generates the same command in plain Node as in Vite for the Windows installer test', () => {
    const command = execFileSync(
      process.execPath,
      ['--experimental-strip-types', '--input-type=module', '-'],
      {
        cwd: new URL('.', import.meta.url),
        input: `import { buildInstallScript } from './install-script.ts';
        process.stdout.write(buildInstallScript('https://[::1]:8143'));`,
        encoding: 'utf8',
      },
    );
    expect(command).toBe(buildInstallScript('https://[::1]:8143'));
  });

  it('omits the token argument so the installer prompts securely in the terminal', () => {
    const command = buildInstallScript('https://panel.example.com');
    execFileSync('sh', ['-n'], { input: command });
    expect(command).toContain('sh "$f" install --url=\'https://panel.example.com\'');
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
    'builds a single cross-platform command for %s with the one-time token',
    (origin) => {
      const command = buildInstallScript(origin, token);
      execFileSync('sh', ['-n'], { input: command });
      expect(command.split('\n')).toHaveLength(1);
      expect(command).toContain(
        'https://raw.githubusercontent.com/vioira/viorka-agent/main/install',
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

it.each([
  ['single', undefined, false, "node/1 $HOME '()*;"],
  ['re-register', routerNode, false, 'B'.repeat(192)],
  ['batch', undefined, true, 'UA `echo` & (Node/3)'],
])('supplies %s UA only as validated, encoded stdin', (_, node, batch, ua) => {
  for (const proxy of [routerProxy, routerProxy.padEnd(490, 'a'), longProxy]) {
    const command = buildInstallScript(routerOrigin, token, node, batch, proxy, false, ua);
    const payload = `${token}.${Buffer.from(ua).toString('hex')}`;
    expect(command).not.toContain(ua);
    expect(command.split('\n').every((line) => line.length <= 1022)).toBe(true);
    const installer = ['set -eu', 'IFS= read -r secret', 'printf "%s\\n" "$@" "$secret"'].join(
      '\n',
    );
    const output = execFileSync('sh', ['-s'], {
      input: `curl() { cat <<'INSTALLER'\n${installer}\nINSTALLER\n}\n${command}`,
      encoding: 'utf8',
    });
    expect(output.trimEnd().split('\n')).toEqual([
      'install',
      `--url=${routerOrigin}`,
      `--github-proxy=${proxy}`,
      ...(node ? [`--reenroll-node=${node}`] : []),
      ...(batch ? ['--registration'] : []),
      '--token-stdin',
      payload,
    ]);
  }
});

it.each(['', 'A'.repeat(193), 'a\\b', 'a\n', 'a\rb', 'a\tb', '非', ' a', 'a ', 'a"b'])(
  'rejects an invalid custom header %j',
  (ua) => {
    expect(() =>
      buildInstallScript(routerOrigin, token, undefined, false, undefined, false, ua),
    ).toThrow();
  },
);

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
  'https://proxy.example.com/#>',
  'https://proxy.example.com/"$env:HOME"',
  'https://proxy.example.com/`whoami`',
  'https://proxy.example.com/\n',
])('rejects invalid proxy prefixes: %s', (proxy) => {
  expect(() =>
    buildInstallScript('https://panel.example.com', token, undefined, false, proxy),
  ).toThrow('GitHub 代理必须是有效的 HTTPS 地址。');
  expect(() => buildUninstallScript(proxy)).toThrow('GitHub 代理必须是有效的 HTTPS 地址。');
});

it('rejects invalid batch registration inputs', () => {
  const origin = 'https://panel.example.com';
  expect(() => buildInstallScript(origin, undefined, undefined, true)).toThrow();
  expect(() => buildInstallScript(origin, token, 'node-1', true)).toThrow();
});

it.each([
  ['single', undefined, false],
  ['batch', undefined, true],
  ['replacement', 'node_4', false],
])('includes the matching PowerShell branch and only one %s token', (_, node, batch) => {
  const command = buildInstallScript(
    'https://panel.test',
    token,
    node,
    batch,
    'https://proxy.example',
  );
  expect(command).toContain(
    'https://proxy.example/https://raw.githubusercontent.com/vioira/viorka-agent/main/install',
  );
  expect(command).toContain('$input | & $f install -Url "https://panel.test"');
  expect(command).toContain('-TokenStdin');
  expect(command.includes('-Registration')).toBe(batch);
  expect(command.includes('-ReenrollNode "node_4"')).toBe(Boolean(node));
  expect(command).not.toMatch(/powershell.exe|sh -c|--token=|-Token |--engine/);
  expect(command.split(token)).toHaveLength(2);
  expect(command).toContain(`echo '${token}' |`);
  expect(command).not.toMatch(/\r|\n$/);
});

it('fits BusyBox ash input lines and waits for the entire paste before running', () => {
  const longOrigin = `https://${'panel.'.repeat(40)}test:8443`;
  for (const command of [
    routerCommand,
    buildInstallScript(routerOrigin, token, undefined, true, routerProxy, true),
    buildInstallScript(longOrigin, token, 'n'.repeat(128), false, longProxy.slice(0, 512), true),
    buildInstallScript(longOrigin, token, 'n'.repeat(128), false, longProxy, true),
    buildUninstallScript(longProxy),
  ]) {
    const lines = command.split('\n');
    expect(command).not.toMatch(/\r|\n$/);
    for (const line of lines) expect(Buffer.byteLength(line)).toBeLessThanOrEqual(1022);
    for (let i = 1; i < lines.length; i++) {
      const prefix = lines.slice(0, i).join('\n');
      expect(spawnSync('sh', ['-n'], { input: prefix }).status).not.toBe(0);
    }
    execFileSync('sh', ['-n'], { input: command });
  }
});

it('only downloads the uninstall script and never passes enrollment options', () => {
  const command = buildUninstallScript('https://proxy.example/');
  expect(command).toContain('sh "$f" uninstall --agent-only');
  expect(command).toContain('& $f uninstall');
  expect(
    command.match(/https:\/\/proxy\.example\/https:\/\/raw\.githubusercontent\.com/g),
  ).toHaveLength(1);
  expect(command).not.toMatch(
    /token|registration|reenroll|--full|--url|-Url|--github-proxy|-GitHubProxy|[\r\n]/i,
  );
});

// Use the same clipboard text, including the PowerShell half, in real shells.
// No network or service access. A partial download must never execute.
const shells = ['sh', 'bash', 'dash', 'zsh', 'ash'].filter(
  (shell) => spawnSync(shell, ['-c', ':']).status === 0,
);
it.each(shells)('dispatches only to sh and preserves failures and cleanup in %s', (shell) => {
  const dir = mkdtempSync(join(tmpdir(), 'viorka tests '));
  const command = buildInstallScript('https://[::1]:8143', token, undefined, true);
  const cases = [
    [command, 0, 0, 'install --url=https://[::1]:8143 --registration --token-stdin'],
    [command, 0, 42, 'install --url=https://[::1]:8143 --registration --token-stdin'],
    [command, 22, 0, ''],
    [
      routerCommand,
      0,
      0,
      `install --url=${routerOrigin} --github-proxy=${routerProxy} --reenroll-node=${routerNode} --token-stdin`,
      `${routerProxy}/`,
    ],
    [routerCommand, 22, 0, '', `${routerProxy}/`],
    [
      buildInstallScript(routerOrigin, token, undefined, false, longProxy),
      0,
      0,
      `install --url=${routerOrigin} --github-proxy=${longProxy} --token-stdin`,
      `${longProxy}/`,
    ],
    [buildUninstallScript(), 0, 0, 'uninstall --agent-only'],
    [buildInstallScript('https://panel.test'), 0, 0, 'install --url=https://panel.test'],
  ];
  for (const [line, download, exit, expected, prefix = ''] of cases) {
    const result = spawnSync(shell, [], {
      input: `curl() {
        for last do :; done
        [ "$last" = '${prefix}https://raw.githubusercontent.com/vioira/viorka-agent/main/install.sh' ] || return 2
        cat <<'INSTALLER'
case "$*" in
  *--token-stdin) IFS= read -r data && [ "$data" = "${token}" ] || exit 3 ;;
esac
echo "$*"
exit ${exit}
INSTALLER
        return ${download}
      }
      ${line}\n`,
      env: { PATH: process.env.PATH, TMPDIR: dir, ZDOTDIR: dir },
      encoding: 'utf8',
      timeout: 5000,
    });
    expect(result.stderr).toBe('');
    expect(result.stdout.trim()).toBe(expected);
    expect(result.status).toBe(download || exit);
    expect(readdirSync(dir)).toEqual([]);
  }
  rmdirSync(dir);
});

it.each(['sing-box', 'realm', 'xray'])('restricts fresh Linux registrations to %s', (engine) => {
  const command = buildInstallScript(routerOrigin, token, undefined, true, undefined, engine);
  expect(command).not.toMatch(/--probe-only|-Url |\.ps1/);
  expect(command).toContain('Single-engine mode requires Linux');
  const output = execFileSync('sh', ['-s'], {
    input: `curl() { cat <<'INSTALLER'
IFS= read -r secret
printf '%s\\n' "$@" "$secret"
INSTALLER
}
${command}`,
    encoding: 'utf8',
  });
  expect(output.trimEnd().split('\n')).toEqual([
    'install',
    `--url=${routerOrigin}`,
    `--engine=${engine}`,
    '--registration',
    '--token-stdin',
    token,
  ]);
});

it('rejects non-allowlisted mode strings', () => {
  expect(() =>
    buildInstallScript(routerOrigin, token, undefined, false, undefined, 'xray --probe-only'),
  ).toThrow();
});
