import { Input } from '@/components/arc/input/input';
import { Select } from '@/components/arc/select/select';
import { normalizeGitHubProxy } from './install-script';
export const builtInGitHubProxy = 'https://ghfast.top';
const proxyOptions = [
  { value: 'direct', label: '直连 GitHub（默认）' },
  { value: builtInGitHubProxy, label: builtInGitHubProxy },
  { value: 'https://ghproxy.net', label: 'https://ghproxy.net' },
  { value: 'https://gh.llkk.cc', label: 'https://gh.llkk.cc' },
  { value: 'https://gh-proxy.com', label: 'https://gh-proxy.com' },
  { value: 'custom', label: '自定义' },
];

export function GitHubProxyFields({
  choice,
  custom,
  onChoice,
  onSave,
  onCustom,
  update = false,
  disabled = false,
}: {
  choice: string;
  custom: string;
  onChoice: (value: string) => void;
  onSave?: () => void;
  onCustom: (value: string) => void;
  update?: boolean;
  disabled?: boolean;
}) {
  const options = update
    ? proxyOptions.filter((option) =>
        ['direct', builtInGitHubProxy, 'custom'].includes(option.value),
      )
    : proxyOptions;
  return (
    <>
      <Select
        label={update ? 'Agent 与引擎下载代理' : 'GitHub 下载代理'}
        placeholder="尚未读取"
        disabled={disabled}
        options={options}
        value={choice}
        onValueChange={onChoice}
      />
      {choice === 'custom' && (
        <Input
          disabled={disabled}
          onKeyDown={(event) => {
            if (onSave && event.key === 'Enter') {
              event.preventDefault();
              onSave();
            }
          }}
          maxLength={update ? 512 : undefined}
          label="代理地址"
          placeholder="https://proxy.example.com/github"
          inputMode="url"
          autoCapitalize="none"
          spellCheck={false}
          value={custom}
          aria-invalid={custom.length > 0 && !normalizeGitHubProxy(custom.trim())}
          onChange={(event) => onCustom(event.target.value)}
        />
      )}
    </>
  );
}
