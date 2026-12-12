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
  probeOnly = false,
): string {
  const url = new URL(origin);
  if (
    url.protocol !== 'https:' ||
    url.origin !== origin ||
    url.username ||
    url.password ||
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

  const proxy = checkedProxy(githubProxy);
  const unix = [
    'install',
    `--url='${origin}'`,
    proxy && `--github-proxy='${proxy}'`,
    probeOnly && '--probe-only',
    registration && '--registration',
    reenrollNode && `--reenroll-node='${reenrollNode}'`,
    token && '--token-stdin',
  ];
  const windows = [
    'install',
    `-Url "${origin}"`,
    proxy && `-GitHubProxy "${proxy}"`,
    registration && '-Registration',
    reenrollNode && `-ReenrollNode "${reenrollNode}"`,
    token && '-TokenStdin',
  ];
  return bootstrap(proxy, unix.filter(Boolean).join(' '), windows.filter(Boolean).join(' '), token);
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

// Both shells parse the same line. In sh, \" keeps the opening string intact,
// and : '...' quotes the PowerShell body. In PowerShell, \ is literal, so
// <# ... #> hides the sh body. The $null assignment brings the two parsers
// back together for the stdin pipe. Only the first helper argument is used:
// the shared URL stem. The last quote closes the PowerShell block inside
// a harmless extra sh argument, even in interactive zsh without # comments.
// Keep all substitutions allowlisted above: no quotes, $, backticks or comments.
function bootstrap(proxy: string, unix: string, windows: string, token?: string) {
  const source = proxy ? `${proxy}/${installerURL}` : installerURL;
  const curl = '-q -gfsSL --proto "=https" --proto-redir "=https" --tlsv1.2 -m90 --max-filesize 1M';
  const shell = [
    'f=$(mktemp)',
    `trap 'rm -f "$f"' 0`,
    `curl ${curl} "$1.sh" </dev/null >"$f"`,
    `sh "$f" ${unix}`,
  ].join(' && ');
  const download = `& "$([Environment]::SystemDirectory)\\curl.exe" ${curl} -o $f "$($args[0]).ps1"`;
  const run = `${token ? '$input | ' : ''}& $f ${windows}`;
  const powershell = [
    '$ErrorActionPreference="Stop"',
    '$f=Join-Path ([Environment]::GetFolderPath("ProgramFiles")) "$([guid]::NewGuid()).ps1"',
    `try { ${download}; if($LASTEXITCODE){throw "Download failed"}; ${run} } finally { if(Test-Path -LiteralPath $f){Remove-Item -LiteralPath $f} }`,
  ].join('; ');

  // Subshell / script block scope keeps the helper and cleanup local. Use
  // echo (shell builtin / Write-Output) only with validated hexadecimal input.
  const pipe = token ? `echo '${token}' | ` : '';
  return String.raw`echo "V\" | Out-Null; <#" >/dev/null; (set +x; viorka_boot() ( ${shell} ); : '#> & { function viorka_boot { ${powershell} }; $null = "'\"; ${pipe}viorka_boot '${source}' "V\" } #" )`;
}
