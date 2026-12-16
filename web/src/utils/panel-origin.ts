// URL alone silently accepts empty delimiters, credentials, legacy IPv4
// spellings and paths that collapse to "/". Check the input before conversion.
export function panelOrigin(value: string, activeOrigin = '') {
  const invalid = (error: string) => ({ origin: '', error });
  if (!value) return invalid('请填写公开 Origin。');
  if (value.includes('@')) return invalid('公开 Origin 不能包含认证信息。');
  if (/[/?#\\]/.test(value.replace(/^https?:\/\//, '')))
    return invalid('公开 Origin 不能包含路径、末尾斜杠、查询参数或片段。');
  const authority = /^(https?):\/\/(\[[a-fA-F0-9:.]+\]|[^:\s%]+)(?::(\d+))?$/.exec(value);
  if (!authority || new TextEncoder().encode(value).length > 2048)
    return invalid('请填写有效的主机名或 IP 地址，IPv6 地址需加方括号。');
  if (authority[3] && (+authority[3] === 0 || +authority[3] > 65535))
    return invalid('端口必须为 1 至 65535 之间的整数。');
  let parsed: URL;
  try {
    parsed = new URL(value);
  } catch {
    return invalid('请输入合法地址，例如 https://panel.example.com。');
  }
  const host = parsed.hostname.replace(/\.$/, '');
  if (!host.startsWith('[')) {
    if (
      host.length > 253 ||
      host
        .split('.')
        .some(
          (label) =>
            !/^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/.test(label) ||
            (label.slice(2, 4) === '--' && !label.startsWith('xn--')),
        ) ||
      (/^[0-9.]+$/.test(host) && authority[2].replace(/[。．｡]/g, '.').replace(/\.$/, '') !== host)
    )
      return invalid('请检查主机名、域名标签长度或 IPv4 地址格式。');
  }
  if (parsed.protocol !== 'https:') {
    if (activeOrigin.startsWith('https://'))
      return invalid('当前已启用 HTTPS，公开 Origin 必须保持使用 HTTPS。');
    if (
      host !== 'localhost' &&
      host !== '[::1]' &&
      !/^127(?:\.\d+){3}$/.test(host) &&
      !/^\[::ffff:7f[0-9a-f]{2}:/.test(host)
    )
      return invalid('生产环境必须使用 HTTPS，仅本地回环地址允许 HTTP。');
  }
  return {
    origin: `${parsed.protocol}//${host}${parsed.port ? `:${parsed.port}` : ''}`,
    error: '',
  };
}
