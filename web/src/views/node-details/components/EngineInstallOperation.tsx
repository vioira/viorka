import { Download } from 'lucide-react';
import { useRef, useState } from 'react';
import { Checkbox } from '@/components/arc/checkbox/checkbox';
import EngineOperation from './EngineOperation';

export default function EngineInstallOperation({
  name,
  title,
  description,
  disabled,
  capable,
  variant,
  run,
  onDone,
}: {
  name: string;
  title: string;
  description: string;
  disabled: boolean;
  capable: boolean;
  variant?: 'primary' | 'secondary';
  run: (key: string, metering?: boolean) => Promise<{ id?: string; local_only?: boolean }>;
  onDone: () => Promise<void>;
}) {
  const [metering, setMetering] = useState(false);
  const submitted = useRef(false);
  return (
    <EngineOperation
      title={title}
      icon={Download}
      description={description}
      variant={variant}
      disabled={disabled || (!submitted.current && metering && !capable)}
      onOpenChange={(open) => {
        if (!open && !submitted.current) setMetering(false);
      }}
      run={(key) => {
        submitted.current = true;
        return run(key, name === 'sing-box' && metering ? true : undefined);
      }}
      onDone={async () => {
        submitted.current = false;
        setMetering(false);
        await onDone();
      }}
    >
      {name === 'sing-box'
        ? (locked) => (
            <Checkbox
              label="启用共享开户与按用户计量"
              description={
                capable
                  ? '安装时检查 nftables、连接跟踪和打标权限。'
                  : '此 Agent 未声明 sing-box 共享开户能力。'
              }
              checked={metering}
              disabled={locked || !capable}
              onCheckedChange={(checked) => setMetering(checked === true)}
            />
          )
        : undefined}
    </EngineOperation>
  );
}
