import { ArrowUpCircle, Download } from 'lucide-react';
import { useRef, useState } from 'react';
import type { Session } from '@/api/auth';
import { engineUpgradeVersions, type NodeEngineCatalog } from '@/api/engines';
import { Checkbox } from '@/components/arc/checkbox/checkbox';
import { Select } from '@/components/arc/select/select';
import EngineOperation from './EngineOperation';
import SingboxMeteringHelp, {
  singboxMeteringCheck,
  singboxMeteringUnavailable,
  useSingboxMeteringRecheck,
} from './SingboxMeteringHelp';

export default function EngineVersionOperation({
  name,
  nodeId,
  session,
  catalog,
  installed,
  running,
  meteringEnabled,
  title,
  disabled,
  capable,
  variant,
  run,
  onDone,
  onEnvironmentChecked = onDone,
}: {
  name: string;
  nodeId: string;
  session: Session;
  catalog?: NodeEngineCatalog;
  installed?: string;
  running?: boolean;
  meteringEnabled?: boolean;
  title: string;
  disabled: boolean;
  capable?: boolean;
  variant?: 'primary' | 'secondary';
  run: (
    key: string,
    version: string,
    metering?: boolean,
  ) => Promise<{ id?: string; local_only?: boolean }>;
  onDone: () => Promise<void>;
  onEnvironmentChecked?: () => Promise<void>;
}) {
  const [version, setVersion] = useState('');
  const [metering, setMetering] = useState(false);
  // A network failure may follow task creation. Retry exactly the original
  // version, metering option and observed draft, even after a realtime update.
  const submitted = useRef<((key: string) => ReturnType<typeof run>) | null>(null);
  const { checking, recheck } = useSingboxMeteringRecheck(nodeId, session, onEnvironmentChecked);
  const entry = catalog?.items.find((item) => item.name === name);
  const upgrading = installed !== undefined;
  const versions =
    upgrading && entry ? engineUpgradeVersions(installed, entry) : (entry?.versions ?? []);
  const latest = versions[0];
  if (upgrading && (!catalog || session.user.role !== 'admin')) return null;
  if (upgrading && !latest && !submitted.current) return null;

  const block =
    session.user.role !== 'admin' || !catalog
      ? ''
      : !latest
        ? '当前节点暂无可安装版本，请检查更新。'
        : upgrading && meteringEnabled
          ? '请先关闭共享开户与按用户计量，再升级引擎。'
          : '';
  const options = versions.map((value, index) => ({
    value,
    label: index === 0 ? `v${value}（最新可用）` : `v${value}`,
  }));
  if (version && !versions.includes(version))
    options.push({ value: version, label: `v${version}（目录已变更）` });
  const fieldLabel = upgrading ? '升级到版本' : '安装版本';
  const versionLabel = entry
    ? `${fieldLabel}（${entry.minimum_version.split('.')[0]}.x，最低 v${entry.minimum_version}）`
    : fieldLabel;
  const validChoice = submitted.current !== null || (!!version && versions.includes(version));

  return (
    <div className="flex min-w-0 flex-wrap items-center justify-center gap-2">
      <EngineOperation
        title={title}
        icon={upgrading ? ArrowUpCircle : Download}
        description={
          upgrading
            ? `${name} 将从 v${installed} 升级到 v${version || latest}。${running ? '引擎将重启，现有连接会中断。' : '升级后保持停止。'}`
            : `安装前会校验 ${name} 官方制品的摘要。节点已有同类第三方实例时会拒绝安装。`
        }
        variant={variant}
        confirmVariant={upgrading ? 'danger' : 'primary'}
        disabled={
          disabled ||
          checking ||
          (!submitted.current && (!latest || !!block || (metering && !capable)))
        }
        confirmDisabled={!validChoice}
        onRejected={() => {
          submitted.current = null;
        }}
        onOpenChange={(open) => {
          if (!submitted.current) {
            setVersion(open ? (latest ?? '') : '');
            setMetering(false);
          }
        }}
        run={(key) => {
          submitted.current ??= (requestKey) =>
            run(
              requestKey,
              version,
              !upgrading && name === 'sing-box' && metering ? true : undefined,
            );
          return submitted.current(key);
        }}
        onDone={async () => {
          submitted.current = null;
          setMetering(false);
          setVersion('');
          await onDone();
        }}
      >
        {(locked) => (
          <div className="space-y-4">
            <Select
              label={versionLabel}
              value={version}
              className="border-text-muted! tabular-nums"
              onValueChange={setVersion}
              options={options}
              disabled={locked}
            />
            {!upgrading && name === 'sing-box' && (
              <div className="space-y-3">
                <Checkbox
                  label="启用共享开户与按用户计量"
                  description={capable ? singboxMeteringCheck : singboxMeteringUnavailable}
                  checked={metering}
                  disabled={locked || checking || !capable}
                  onCheckedChange={(checked) => setMetering(checked === true)}
                />
                {(!capable || checking) && (
                  <SingboxMeteringHelp
                    checking={checking}
                    disabled={disabled || locked}
                    recheck={recheck}
                  />
                )}
              </div>
            )}
          </div>
        )}
      </EngineOperation>
      {block && <p className="text-(length:--text-xs) text-text-secondary">{block}</p>}
    </div>
  );
}
