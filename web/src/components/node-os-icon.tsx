import { Monitor } from 'lucide-react';

const icons = import.meta.glob<string>('/src/assets/os-icons/*.{svg,png}', {
  eager: true,
  import: 'default',
  query: '?url&no-inline',
});

function icon(file: string): string {
  return icons[`/src/assets/os-icons/${file}`] ?? '';
}

const apple = icon('apple.svg');
const linux = icon('linux.svg');

const systems: [RegExp, string, string][] = [
  [/\b(?:alibaba|alinux)\b/i, icon('alibaba.svg'), 'Alibaba Cloud Linux'],
  [/\barmbian/i, icon('armbian.png'), 'Armbian'],
  [/\bistore/i, icon('istoreos.png'), 'iStoreOS'],
  [/\bkali/i, icon('kali.svg'), 'Kali Linux'],
  [/\bmanjaro/i, icon('manjaro.svg'), 'Manjaro'],
  [/\b(?:linux\s*)?mint\b/i, icon('linuxmint.svg'), 'Linux Mint'],
  [/\bopencloud/i, icon('opencloudos.svg'), 'OpenCloudOS'],
  [/\bopenwrt/i, icon('openwrt.svg'), 'OpenWrt'],
  [/\boracle/i, icon('oracle.svg'), 'Oracle Linux'],
  [/\b(?:proxmox|pve)\b/i, icon('proxmox.png'), 'Proxmox VE'],
  [/\b(?:synology|dsm)\b/i, icon('synology.png'), 'Synology DSM'],
  [/\balpine/i, icon('alpinelinux.svg'), 'Alpine Linux'],
  [/\bubuntu/i, icon('ubuntu.svg'), 'Ubuntu'],
  [/\bdebian/i, icon('debian.svg'), 'Debian'],
  [/\bcentos/i, icon('centos.svg'), 'CentOS'],
  [/\bfedora/i, icon('fedora.svg'), 'Fedora'],
  [/\bred\s*hat|\brhel\b/i, icon('redhat.svg'), 'Red Hat Enterprise Linux'],
  [/\brocky/i, icon('rockylinux.svg'), 'Rocky Linux'],
  [/\barch(?:linux|\b)/i, icon('archlinux.svg'), 'Arch Linux'],
  [/\bfreebsd\b/i, '', 'FreeBSD'],
  [/\bwindows/i, icon('windows11.svg'), 'Windows'],
  [/\bmac\s*os|\bos x\b|\bdarwin\b/i, apple, 'macOS'],
  [/\balma\s*linux/i, icon('almalinux.svg'), 'AlmaLinux'],
  [/\bopensuse/i, icon('opensuse.svg'), 'openSUSE'],
  [/\bsuse/i, icon('opensuse.svg'), 'SUSE Linux'],
  [/\bnixos/i, icon('nixos.svg'), 'NixOS'],
  [/\bgentoo/i, icon('gentoo.svg'), 'Gentoo'],
  [/\blinux\b/i, linux, 'Linux'],
];

function SystemIcon({ src }: { src?: string }) {
  if (!src) return <Monitor size={15} className="shrink-0" aria-hidden />;
  return (
    <img
      src={src}
      loading="lazy"
      decoding="async"
      className={
        src === apple || src === linux ? 'shrink-0 in-[[data-theme=dark]]:invert' : 'shrink-0'
      }
      width={15}
      height={15}
      alt=""
    />
  );
}

export function NodeOSIcon({ os }: { os: string }) {
  return <SystemIcon src={systems.find(([pattern]) => pattern.test(os))?.[1]} />;
}

export function NodeOSLabel({ os, compact = false }: { os: string; compact?: boolean }) {
  const system = systems.find(([pattern]) => pattern.test(os));
  const reportedName =
    /^(windows|darwin|freebsd)$/i.test(os.trim()) && system ? system[2] : os.trim();
  const shortName =
    system && system[1] !== linux ? system[2] : reportedName.replace(/\s+v?\d.*$/i, '').trim();
  return (
    <span className="inline-flex min-w-0 max-w-full items-center gap-1.5 align-middle">
      <SystemIcon src={system?.[1]} />
      <span className="min-w-0 wrap-anywhere">
        {(compact ? shortName : reportedName) || '尚未上报'}
      </span>
    </span>
  );
}
