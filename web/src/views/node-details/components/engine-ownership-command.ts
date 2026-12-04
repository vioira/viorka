const scriptName = 'viorka-engine-ownership.sh';
export const ownershipScriptPath = `${import.meta.env.BASE_URL}${scriptName}`;

export function buildOwnershipCommand(origin: string | undefined, engine: string, id: string) {
  if (engine !== 'sing-box' && engine !== 'xray' && engine !== 'realm') return null;

  const validID = id.length > 0 && id.length <= 64 && !/[^A-Za-z0-9_-]/.test(id);
  const args = engine + (validID ? ` --panel-id=${id}` : '');
  const local = { direct: false, text: `sudo sh ./${scriptName} ${args}` };
  const httpsOrigin = /^https:\/\/(?:[A-Za-z0-9.-]+|\[[0-9A-Fa-f:]+\])(?::[0-9]{1,5})?$/;
  if (!origin || httpsOrigin.exec(origin)?.[0] !== origin) return local;

  let source: URL;
  try {
    const panel = new URL(origin);
    source = new URL(ownershipScriptPath, panel);
    if (source.origin !== panel.origin) return local;
  } catch {
    return local;
  }

  // Use a file so the script inherits the terminal for its menu and confirmation prompts.
  const run = `sh "$script" ${args}`;
  const url = source.href.replaceAll("'", "'\\''");
  const download = `curl -q -fsSL --proto '=https' --max-redirs 0 -o "$script" '${url}'`;
  return {
    direct: true,
    text: `(script=$(mktemp) && trap 'rm -f "$script"' 0 && ${download} && [ -s "$script" ] && if [ "$(id -u)" = 0 ]; then ${run}; else sudo ${run}; fi)`,
  };
}
