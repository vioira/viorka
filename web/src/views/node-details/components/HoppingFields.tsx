import type { EngineService } from '@/api/engines';
import { Checkbox } from '@/components/arc/checkbox/checkbox';
import { Input } from '@/components/arc/input/input';
import { hoppingUnavailable, parseHoppingPorts } from './hopping';

export default function HoppingFields({
  value,
  onChange,
  capable,
  nat,
}: {
  value: EngineService;
  onChange: (value: EngineService) => void;
  capable?: boolean;
  nat: boolean;
}) {
  const enabled = value.hopping_ports !== undefined;
  const ports = parseHoppingPorts(value.hopping_ports);
  return (
    <div className="min-w-0 space-y-3">
      <Checkbox
        label="启用端口跳跃"
        description={capable ? undefined : hoppingUnavailable}
        checked={enabled}
        disabled={!capable && !enabled}
        onCheckedChange={(checked) =>
          onChange({
            ...value,
            hopping_ports: checked === true ? '' : undefined,
            hop_interval: checked === true ? 30 : undefined,
          })
        }
      />
      {enabled && (
        <>
          <div className="grid min-w-0 gap-3 min-[480px]:grid-cols-[minmax(0,1fr)_minmax(0,0.68fr)]">
            <Input
              label="跳跃端口范围"
              className="font-mono tabular-nums"
              placeholder="20000-30000,40000-45000"
              value={value.hopping_ports}
              maxLength={191}
              spellCheck={false}
              disabled={!capable}
              onChange={(e) =>
                onChange({
                  ...value,
                  hopping_ports: e.target.value.replaceAll('，', ',').replace(/\s/g, ''),
                })
              }
            />
            <Input
              label="跳跃间隔（秒）"
              inputMode="numeric"
              className="tabular-nums"
              maxLength={5}
              value={value.hop_interval || ''}
              disabled={!capable}
              onChange={(e) => {
                if (/^\d*$/.test(e.target.value))
                  onChange({ ...value, hop_interval: Number(e.target.value) });
              }}
            />
          </div>
          <div className="space-y-1 text-(length:--text-xs) text-text-secondary tabular-nums">
            <p role="status">
              {ports
                ? `共 ${ports.count} 个 UDP 端口，保留主端口供单端口连接。`
                : '用逗号分隔端口或范围，最多 16 段。间隔为 5 至 86400 秒。'}
            </p>
            {nat && <p>请在端口池登记主端口和全部跳跃端口，每段须连续映射到同一内网 IP。</p>}
            <p>请在云防火墙和安全组放行对应的 UDP 端口。</p>
          </div>
        </>
      )}
    </div>
  );
}
