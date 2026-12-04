import { Download } from 'lucide-react';
import { useRef, useState } from 'react';
import type { Session } from '@/api/auth';
import { Checkbox } from '@/components/arc/checkbox/checkbox';
import EngineOperation from './EngineOperation';
import SingboxMeteringHelp, {
  singboxMeteringCheck,
  singboxMeteringUnavailable,
  useSingboxMeteringRecheck,
} from './SingboxMeteringHelp';

export default function EngineInstallOperation({
  name,
  nodeId,
  session,
  title,
  description,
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
  title: string;
  description: string;
  disabled: boolean;
  capable: boolean;
  variant?: 'primary' | 'secondary';
  run: (key: string, metering?: boolean) => Promise<{ id?: string; local_only?: boolean }>;
  onDone: () => Promise<void>;
  onEnvironmentChecked?: () => Promise<void>;
}) {
  const [metering, setMetering] = useState(false);
  const submitted = useRef(false);
  const { checking, recheck } = useSingboxMeteringRecheck(nodeId, session, onEnvironmentChecked);
  return (
    <EngineOperation
      title={title}
      icon={Download}
      description={description}
      variant={variant}
      disabled={disabled || checking || (!submitted.current && metering && !capable)}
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
          )
        : undefined}
    </EngineOperation>
  );
}
