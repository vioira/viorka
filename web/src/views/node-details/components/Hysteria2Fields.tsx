import type { EngineService } from '@/api/engines';
import { Checkbox } from '@/components/arc/checkbox/checkbox';
import { Input } from '@/components/arc/input/input';
import { RadioGroup } from '@/components/arc/radio-group/radio-group';
import { Textarea } from '@/components/arc/textarea/textarea';
import { validDNSHost } from '@/utils/endpoint-host';
import HoppingFields from './HoppingFields';
import { hoppingIssue } from './hopping';

const optionsUnavailable = '请升级 Agent 并等待节点上报 Hysteria2 网站伪装与流量混淆能力。';
const originHint = '请填写可信的公网 HTTPS 域名，仅限 443 端口，不含路径、参数或凭据。';

// Match the raw authority before URL normalization, which can silently turn
// alternative IPv4 spellings, backslashes and dot segments into a valid URL.
function validOrigin(value: string) {
  const host = /^https:\/\/([a-zA-Z0-9.-]+)(?::443)?\/?$/.exec(value)?.[1]?.toLowerCase();
  if (!host || !validDNSHost(host) || !host.includes('.')) return false;
  return (
    /[a-z]/.test(host.slice(host.lastIndexOf('.') + 1)) &&
    !/\.(localhost|local|lan|internal|localdomain|arpa|onion|invalid|test|example)$/.test(host)
  );
}

export function hysteria2Issue(
  value: EngineService,
  hoppingCapable?: boolean,
  optionsCapable?: boolean,
) {
  const hopping = hoppingIssue(value, hoppingCapable);
  if (hopping) return { title: '请检查端口跳跃配置', description: hopping };
  if (!value.masquerade && !value.obfs) return;
  if (!optionsCapable) return { title: '节点尚不支持这些选项', description: optionsUnavailable };
  if (value.masquerade === 'proxy' && !validOrigin(value.masquerade_url ?? '')) {
    return { title: '请检查反向代理地址', description: originHint };
  }
  if (
    value.masquerade === 'static' &&
    (/\p{Cc}/u.test(value.masquerade_title ?? '') ||
      /\p{Cc}/u.test(value.masquerade_body?.replaceAll('\n', '') ?? ''))
  ) {
    return { title: '请检查静态页面', description: '请移除标题或正文中的控制字符。正文支持换行。' };
  }
}

export default function Hysteria2Fields({
  value,
  onChange,
  hoppingCapable,
  optionsCapable,
  nat,
}: {
  value: EngineService;
  onChange: (value: EngineService) => void;
  hoppingCapable?: boolean;
  optionsCapable?: boolean;
  nat: boolean;
}) {
  function changeMode(mode: EngineService['masquerade']) {
    onChange({
      ...value,
      masquerade: mode,
      masquerade_title: mode === 'static' ? value.masquerade_title : undefined,
      masquerade_body: mode === 'static' ? value.masquerade_body : undefined,
      masquerade_url: mode === 'proxy' ? value.masquerade_url : undefined,
    });
  }

  return (
    <>
      <HoppingFields value={value} onChange={onChange} capable={hoppingCapable} nat={nat} />
      <div className="min-w-0 space-y-3 [&_[id$=-description]]:text-text-secondary!">
        <Checkbox
          label="启用网站伪装"
          description={optionsCapable ? '向未认证的 HTTP/3 请求返回公开网页。' : optionsUnavailable}
          checked={!!value.masquerade}
          disabled={!optionsCapable && !value.masquerade}
          onCheckedChange={(checked) => changeMode(checked === true ? 'static' : undefined)}
        />
        {value.masquerade && (
          <fieldset
            className="grid min-w-0 gap-3 [&_label[for]]:text-text-secondary! [&_label:has(input:focus-visible)]:outline-2 [&_label:has(input:focus-visible)]:outline-offset-2 [&_label:has(input:focus-visible)]:outline-(color:--accent-strong)"
            disabled={!optionsCapable}
          >
            <RadioGroup
              label="伪装方式"
              options={[
                { value: 'static', label: '静态页面' },
                { value: 'proxy', label: 'HTTPS 反向代理' },
              ]}
              value={value.masquerade}
              onValueChange={(mode) => changeMode(mode === 'proxy' ? 'proxy' : 'static')}
            />
            {value.masquerade === 'static' ? (
              <>
                <Input
                  label="页面标题（可选）"
                  value={value.masquerade_title ?? ''}
                  maxLength={80}
                  placeholder="Welcome"
                  onChange={(event) =>
                    onChange({ ...value, masquerade_title: event.target.value || undefined })
                  }
                />
                <Textarea
                  label="页面正文（可选）"
                  rows={3}
                  value={value.masquerade_body ?? ''}
                  maxLength={400}
                  placeholder="This website is under construction."
                  onChange={(event) =>
                    onChange({ ...value, masquerade_body: event.target.value || undefined })
                  }
                />
              </>
            ) : (
              <Input
                label="反向代理地址"
                description={originHint}
                type="url"
                spellCheck={false}
                autoComplete="off"
                required
                placeholder="https://www.example.com"
                value={value.masquerade_url ?? ''}
                onChange={(event) =>
                  onChange({ ...value, masquerade_url: event.target.value.trim() || undefined })
                }
              />
            )}
          </fieldset>
        )}
      </div>
      <div className="min-w-0 space-y-2 [&_[id$=-description]]:text-text-secondary!">
        <Checkbox
          label="启用流量混淆"
          description={
            optionsCapable
              ? '面板自动生成 Salamander 密码。更改后请刷新订阅或重新导入链接。'
              : undefined
          }
          checked={!!value.obfs}
          disabled={!optionsCapable && !value.obfs}
          onCheckedChange={(checked) =>
            onChange({ ...value, obfs: checked === true ? 'salamander' : undefined })
          }
        />
        {value.masquerade && value.obfs && (
          <p role="status" className="text-(length:--text-xs) text-text-secondary">
            启用混淆后，普通浏览器无法通过 HTTP/3 访问伪装网站。
          </p>
        )}
      </div>
    </>
  );
}
