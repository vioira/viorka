import { useId, useRef, useState } from 'react';
import {
  type EngineDraft,
  type EngineRecord,
  type OutboundIPMode,
  outboundIPModeLabels,
} from '@/api/engines';
import { Button } from '@/components/arc/button/button';
import { Dialog, DialogClose, DialogContent } from '@/components/arc/dialog/dialog';
import { RadioGroup } from '@/components/arc/radio-group/radio-group';

export default function EngineOutboundIPMode({
  engine,
  draft,
  open,
  onChange,
  onClose,
  returnFocus,
}: {
  engine: EngineRecord;
  draft: EngineDraft;
  open: boolean;
  onChange?: (mode: OutboundIPMode) => void;
  onClose: () => void;
  returnFocus: () => void;
}) {
  const formId = useId();
  const form = useRef<HTMLFormElement>(null);
  const [choice, setChoice] = useState<OutboundIPMode>();
  const value = draft.outbound_ip_mode ?? 'dual_stack';
  const editable = onChange && (engine.outbound_ip_mode_capable || value === 'ipv4_only');
  const mode = editable ? (choice ?? value) : value;

  function close() {
    setChoice(undefined);
    onClose();
  }

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!next) close();
      }}
    >
      <DialogContent
        title="出站 IP 模式"
        aria-describedby={undefined}
        onOpenAutoFocus={(event) => {
          const current = form.current?.querySelector<HTMLInputElement>('input:checked');
          if (current) {
            event.preventDefault();
            current.focus();
          }
        }}
        onCloseAutoFocus={(event) => {
          event.preventDefault();
          returnFocus();
        }}
        footer={
          <>
            <DialogClose asChild>
              <Button type="button" variant="ghost">
                {editable ? '取消' : '关闭'}
              </Button>
            </DialogClose>
            {editable && (
              <Button type="submit" form={formId} disabled={mode === value}>
                更新草稿
              </Button>
            )}
          </>
        }
      >
        <form
          ref={form}
          id={formId}
          className="space-y-3 text-(length:--text-sm) text-text-secondary tabular-nums [&_small]:text-text-secondary! [&_input:not(:checked)+span]:border-text-muted! [&_input]:size-4 [&_input]:appearance-none [&_input]:rounded-full [&_input]:opacity-100!"
          onSubmit={(event) => {
            event.preventDefault();
            if (!editable || mode === value) return;
            onChange(mode);
            close();
          }}
        >
          <OutboundIPModeOptions
            engine={engine}
            mode={mode}
            onSelect={editable ? setChoice : undefined}
          />
          {!engine.outbound_ip_mode_capable && onChange && (
            <p>请升级 Agent 并重新连接后再选择「仅 IPv4」。</p>
          )}
          {engine.name === 'sing-box' && !!draft.routing?.outbound_ids.length && (
            <p>选择仅 IPv4 时，共享出口须支持 IPv4。远端出站由上游决定。</p>
          )}
        </form>
      </DialogContent>
    </Dialog>
  );
}

export function OutboundIPModeOptions({
  engine,
  mode,
  onSelect,
}: {
  engine: EngineRecord;
  mode: OutboundIPMode;
  onSelect?: (mode: OutboundIPMode) => void;
}) {
  const published = engine.published_draft
    ? (engine.published_draft.outbound_ip_mode ?? 'dual_stack')
    : undefined;
  if (!onSelect) {
    return (
      <p>
        {engine.name} 草稿为 {outboundIPModeLabels[mode]}。
        {published && published !== mode && `已发布目标为 ${outboundIPModeLabels[published]}。`}
      </p>
    );
  }
  function label(value: OutboundIPMode) {
    return outboundIPModeLabels[value] + (published === value ? '（已发布）' : '');
  }
  return (
    <RadioGroup
      label={`发布后应用于 ${engine.name} 的全部服务`}
      value={mode}
      options={[
        {
          value: 'dual_stack',
          label: label('dual_stack'),
          description: '按节点网络使用 IPv4 或 IPv6。',
        },
        {
          value: 'ipv4_only',
          label: label('ipv4_only'),
          description: '拒绝 IPv6 地址，IPv4 连接失败时不回退。',
        },
      ]}
      onValueChange={(next) => {
        if (next === 'dual_stack' || next === 'ipv4_only') onSelect(next);
      }}
    />
  );
}
