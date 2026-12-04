import { execFileSync, spawnSync } from 'node:child_process';
import { mkdtempSync, readdirSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { describe, expect, it } from 'vitest';
import { buildOwnershipCommand } from './engine-ownership-command';

const origin = 'https://panel.example.com';
const script = 'viorka-engine-ownership.sh';
const shellStubs = `
id() { printf '%s\\n' "$TEST_USER_ID"; }
sudo() { printf 'sudo\\n'; "$@"; }
curl() {
  destination=
  while [ "$#" -gt 0 ]; do
    case "$1" in
      -o|--output) destination=$2; shift ;;
    esac
    shift
  done
  [ -n "$destination" ] || return 90
  cat > "$destination" <<'SCRIPT'
IFS= read -r response || exit 91
printf '%s\\n' "$@" "$response"
SCRIPT
  [ "$TEST_CURL_FAILURE" = '0' ] || return 23
}
`;

function runOwnershipCommand(command, userID = '0', curlFailure = '0') {
  const directory = mkdtempSync(join(tmpdir(), 'viorka-ownership-test-'));
  try {
    const result = spawnSync('sh', ['-c', `${shellStubs}\n${command}`], {
      input: 'uninstall sing-box\n',
      encoding: 'utf8',
      env: {
        ...process.env,
        TMPDIR: directory,
        TEST_USER_ID: userID,
        TEST_CURL_FAILURE: curlFailure,
      },
    });
    expect(result.error).toBeUndefined();
    expect(readdirSync(directory)).toEqual([]);
    return result;
  } finally {
    rmSync(directory, { recursive: true, force: true });
  }
}

describe('engine ownership command', () => {
  it.each([origin, 'https://panel.example.com:8443', 'https://[2001:db8::1]:8443'])(
    'uses the exact HTTPS panel origin %s',
    (panel) => {
      const command = buildOwnershipCommand(panel, 'sing-box', 'test-engine');
      expect(command.direct).toBe(true);
      expect(command.text).toContain(`'${panel}/${script}'`);
      expect(command.text).toContain("--proto '=https'");
      execFileSync('sh', ['-n'], { input: command.text });
    },
  );

  it.each([
    undefined,
    'http://127.0.0.1:8080',
    `${origin}/`,
    `${origin}/path`,
    `${origin}?x=1`,
    `${origin}#fragment`,
    `${origin}\n`,
    'https://user:pass@panel.example.com',
    "https://host'$(id)'",
  ])('offers file download without an acceptable panel origin: %s', (panel) => {
    expect(buildOwnershipCommand(panel, 'sing-box', 'test-engine')).toEqual({
      direct: false,
      text: `sudo sh ./${script} sing-box --panel-id=test-engine`,
    });
  });

  it('keeps engine names and IDs from introducing shell tokens', () => {
    expect(buildOwnershipCommand(origin, 'sing-box; id', 'test-engine')).toBeNull();
    for (const id of ["bad'$(id)", 'line\nbreak', 'i'.repeat(65)]) {
      const command = buildOwnershipCommand(origin, 'sing-box', id);
      expect(command.text).not.toContain('--panel-id');
      expect(command.text).not.toContain(id);
    }
  });

  it.each([
    ['0', []],
    ['1000', ['sudo']],
  ])('preserves stdin for the downloaded script as user %s', (userID, prefix) => {
    const { text } = buildOwnershipCommand(origin, 'sing-box', 'test-engine');
    const result = runOwnershipCommand(text, userID);
    expect(result.status, result.stderr).toBe(0);
    expect(result.stdout.trimEnd().split('\n')).toEqual([
      ...prefix,
      'sing-box',
      '--panel-id=test-engine',
      'uninstall sing-box',
    ]);
  });

  it('cleans up a failed download without executing the partial script', () => {
    const { text } = buildOwnershipCommand(origin, 'sing-box', 'test-engine');
    const result = runOwnershipCommand(text, '1000', '1');
    expect(result.status).toBe(23);
    expect(result.stdout).toBe('');
  });
});
