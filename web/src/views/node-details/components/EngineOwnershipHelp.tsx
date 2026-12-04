import { Download, Terminal } from 'lucide-react';
import { useOutletContext } from 'react-router';
import { Button } from '@/components/arc/button/button';
import { CopyButton } from '@/components/arc/copy-button/copy-button';
import { Dialog, DialogContent, DialogTrigger } from '@/components/arc/dialog/dialog';
import type { PanelContext } from '@/layouts/PanelContext';
import { buildOwnershipCommand, ownershipScriptPath } from './engine-ownership-command';

export default function EngineOwnershipHelp({ name, id }: { name: string; id: string }) {
  const panel = useOutletContext<PanelContext | null>();
  const command = buildOwnershipCommand(panel?.panelSettings?.active_origin, name, id);
  if (!command) return null;

  return (
    <Dialog>
      <DialogTrigger asChild>
        <Button type="button" variant="ghost">
          <Terminal size={16} strokeWidth={1.75} aria-hidden="true" />
          排查归属冲突
        </Button>
      </DialogTrigger>
      <DialogContent
        title="排查归属冲突"
        description={`在出现冲突的 Linux 节点上以 root 权限排查 ${name}。`}
        footer={<CopyButton value={command.text} label="复制命令" />}
      >
        <div className="space-y-4 text-(length:--text-sm) text-text-secondary">
          <p>
            {command.direct
              ? '复制命令到节点终端执行，脚本会从面板直接下载并运行。'
              : '下载脚本后上传到节点，在脚本所在目录执行。已用 root 登录时可省略 sudo。'}
          </p>
          <pre className="whitespace-pre-wrap wrap-anywhere rounded-(--radius-control) border border-border bg-surface p-3 text-foreground">
            <code>{command.text}</code>
          </pre>
          <a
            href={ownershipScriptPath}
            download
            className="inline-flex items-center gap-2 rounded-(--radius-control) text-foreground underline underline-offset-4"
          >
            <Download size={16} strokeWidth={1.75} aria-hidden="true" />
            下载排查脚本
          </a>
          <p>根据终端结果处理后，在面板重新核对引擎。托管 ID 不一致时，可使用「恢复托管引擎」。</p>
          {name === 'sing-box' && (
            <p>
              检出可卸载的第三方 sing-box
              软件包时，终端会提供卸载选项并要求确认。卸载会中断该实例的现有连接。
            </p>
          )}
        </div>
      </DialogContent>
    </Dialog>
  );
}
