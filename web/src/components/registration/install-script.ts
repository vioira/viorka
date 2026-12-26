import type { EngineProfile } from '@/api/nodes';
// The Windows installer test loads this module directly in Node, without Vite aliases.
import { encodeAgentHeader } from '../../utils/agent-user-agent.ts';
import { panelOrigin } from '../../utils/panel-origin.ts';

const installerURL = 'https://raw.githubusercontent.com/vioira/viorka-agent/main/install';

// Match the HTTPS prefix accepted by install.sh.
export function normalizeGitHubProxy(value: string): string {
  const pattern =
    /^https:\/\/([A-Za-z0-9]([A-Za-z0-9.-]*[A-Za-z0-9])?|\[[0-9A-Fa-f:]+\])(:[0-9]{1,5})?(\/[A-Za-z0-9._~/-]*)?$/;
  return pattern.test(value) ? value.replace(/\/+$/, '') : '';
}

export function buildInstallScript(
  origin: string,
  token?: string,
  reenrollNode?: string,
  registration = false,
  githubProxy?: string,
  mode: boolean | EngineProfile = false,
  agentHeader?: string,
): string {
  if (
    panelOrigin(origin).origin !== origin ||
    !/^https:\/\/([A-Za-z0-9]([A-Za-z0-9.-]*[A-Za-z0-9])?|\[[0-9A-Fa-f:]+\])(:[0-9]{1,5})?$/.test(
      origin,
    )
  )
    throw new Error('面板当前公开地址必须为 HTTPS Origin，才能生成安装命令。');
  if (token !== undefined && !/^[a-f0-9]{64}$/.test(token))
    throw new Error('注册令牌格式无效，请重新生成。');
  if (reenrollNode !== undefined && (!token || !/^[a-zA-Z0-9_-]{1,128}$/.test(reenrollNode)))
    throw new Error('重新注册需要有效节点 ID 和令牌。');
  if (registration && (!token || reenrollNode)) throw new Error('批量注册需要有效的批量令牌。');

  if (typeof mode !== 'boolean' && mode !== 'realm' && mode !== 'sing-box' && mode !== 'xray')
    throw new Error('请选择有效的 Agent 运行模式。');
  if (agentHeader !== undefined && !token) throw new Error('设置节点 User-Agent 需要注册令牌。');
  const input = agentHeader === undefined ? token : `${token}.${encodeAgentHeader(agentHeader)}`;
  const proxy = checkedProxy(githubProxy);
  const unix = [
    'install',
    `--url=${quoteURL(origin, 'sh')}`,
    proxy && `--github-proxy=${quoteURL(proxy, 'sh')}`,
    mode === true && '--probe-only',
    typeof mode === 'string' && `--engine=${mode}`,
    registration && '--registration',
    reenrollNode && `--reenroll-node='${reenrollNode}'`,
    token && '--token-stdin',
  ];
  const windows = [
    'install',
    `-Url ${quoteURL(origin, 'powershell')}`,
    proxy && `-GitHubProxy ${quoteURL(proxy, 'powershell')}`,
    registration && '-Registration',
    reenrollNode && `-ReenrollNode "${reenrollNode}"`,
    token && '-TokenStdin',
  ];
  return bootstrap(
    proxy,
    unix.filter(Boolean).join(' '),
    typeof mode === 'string' ? '' : windows.filter(Boolean).join(' '),
    input,
  );
}

export function buildUninstallScript(githubProxy?: string): string {
  return bootstrap(checkedProxy(githubProxy), 'uninstall --agent-only', 'uninstall');
}

function checkedProxy(value?: string) {
  if (value === undefined) return '';
  const proxy = normalizeGitHubProxy(value);
  if (!proxy) throw new Error('GitHub 代理必须是有效的 HTTPS 地址。');
  return proxy;
}

// Two URL fragments can share a line with the node ID and flags. Split only
// validated ASCII, using each shell's literal concatenation for long URLs.
function quoteURL(value: string, shell: 'sh' | 'powershell') {
  const chunks = value.match(/.{1,320}/g) ?? [];
  if (shell === 'sh') return `'${chunks.join("'\\\n'")}'`;
  return chunks.length === 1 ? `"${value}"` : `("${chunks.join('" +\n"')}")`;
}

// Both shells parse the same command. In sh, \" keeps the opening string intact,
// and : '...' quotes the PowerShell body. In PowerShell, \ is literal, so
// <# ... #> hides the sh body. The $null assignment brings the two parsers
// back together for the stdin pipe. The last quote closes the PowerShell block inside
// a harmless extra sh argument, even in interactive zsh without # comments.
// Keep all substitutions allowlisted above: no quotes, $, backticks or comments.
function bootstrap(proxy: string, unix: string, windows: string, token?: string) {
  const source = proxy ? `${proxy}/${installerURL}` : installerURL;
  // Share the URL stem unless it would crowd the final line with the token.
  // Longer URLs need the separate quoting rules of each shell.
  const shared = source.length + Math.max(0, (token?.length ?? 0) - 64) <= 640;
  const shURL = shared ? '"$1.sh"' : quoteURL(`${source}.sh`, 'sh');
  const psURL = shared ? '"$($args[0]).ps1"' : quoteURL(`${source}.ps1`, 'powershell');
  const curl = '-q -gfsSL --proto "=https" --proto-redir "=https" --tlsv1.2 -m90 --max-filesize 1M';
  const shell = [
    'f=$(mktemp)',
    `trap 'rm -f "$f"' 0`,
    `curl ${curl} ${shURL} </dev/null >"$f"`,
  ].join(' && ');
  const download = `& "$([Environment]::SystemDirectory)\\curl.exe" ${curl} -o $f ${psURL}`;
  const run = `${token ? '$input | ' : ''}& $f ${windows}`;
  // A Linux-only choice must not silently install a probe on Windows.
  const powershell = windows
    ? [
        '$ErrorActionPreference="Stop"',
        '$f=Join-Path ([Environment]::GetFolderPath("ProgramFiles")) "$([guid]::NewGuid()).ps1"',
        `try { ${download}; if($LASTEXITCODE){throw "Download failed"};`,
      ].join('; ')
    : 'throw "Single-engine mode requires Linux";';

  // Subshell / script block scope keeps the helper and cleanup local. Use
  // echo (shell builtin / Write-Output) only with validated hex fields separated by an optional dot.
  const pipe = token ? `echo '${token}' | ` : '';
  const parts = [
    String.raw`echo "V\" | Out-Null; <#" >/dev/null; (set +x; viorka_boot() ( ${shell} &&`,
    `sh "$f" ${unix} );`,
    `: '#> & { function viorka_boot { ${powershell}`,
    windows ? run : '',
    (windows ? '} finally { if(Test-Path -LiteralPath $f){Remove-Item -LiteralPath $f} }' : '') +
      String.raw` }; $null = "'\"; ${pipe}viorka_boot${shared ? ` '${source}'` : ''} "V\" } #" )`,
  ];

  // Nwrt's interactive BusyBox ash truncates input at 1022 bytes per line.
  // All input is ASCII. Break only inside the sh subshell and PowerShell's
  // comment or script block so neither can run the installer mid-paste.
  const line = parts.join(' ');
  return line.length <= 1022 ? line : parts.join('\n');
}
