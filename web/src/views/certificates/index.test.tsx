import { renderToStaticMarkup } from 'react-dom/server';
import { MemoryRouter } from 'react-router';
import { describe, expect, it, vi } from 'vitest';
import type { Session } from '@/api/auth';
import type { CertificateSummary } from '@/api/certificates';
import { ToastStackProvider } from '@/components/arc/toast-stack/toast-stack';
import PanelCertificateField, {
  certificateDomainsWithin,
  coversServerName,
  serviceDomains,
} from '@/components/proxy/PanelCertificateField';
import CertificateSelector, {
  concreteServerName,
  serviceCertificateName,
} from '@/views/node-details/components/CertificateSelector';
import CertificatesPage from './index';

const adminSession: Session = {
  user: { id: 'admin-1', username: 'admin', role: 'admin' },
  csrf_token: 'test-token',
  expires_at: '2026-12-02T00:00:00Z',
};

const operatorSession: Session = {
  user: { id: 'op-1', username: 'operator', role: 'operator' },
  csrf_token: 'test-token',
  expires_at: '2026-12-02T00:00:00Z',
};

let currentSession: Session = adminSession;

vi.mock('react-router', async () => {
  const actual = await vi.importActual('react-router');
  return {
    ...actual,
    useOutletContext: () => currentSession,
  };
});

function renderPage(session: Session) {
  currentSession = session;
  return renderToStaticMarkup(
    <MemoryRouter>
      <ToastStackProvider>
        <CertificatesPage />
      </ToastStackProvider>
    </MemoryRouter>,
  );
}

describe('CertificatesPage', () => {
  it('renders directory scan bar, filters and upload action for admin', () => {
    const html = renderPage(adminSession);
    expect(html).toContain('目录导入与每日扫描');
    expect(html).toContain('立即扫描');
    expect(html).toContain('扫描设置与记录');
    expect(html).toContain('上传证书');
    expect(html).toContain('证书名称');
    expect(html).toContain('覆盖域名');
    expect(html).toContain('签发者');
    expect(html).toContain('到期时间');
    expect(html).toContain('来源');
    expect(html).toContain('最新版本');
    expect(html).toContain('部署进度');
    expect(html).not.toContain('·');
  });

  it('disables admin-only upload button for operator role', () => {
    const html = renderPage(operatorSession);
    expect(html).toMatch(/<button[^>]*disabled=""[^>]*>(?:(?!<\/button>)[\s\S])*?上传证书<\/span>/);
  });
});

describe('CertificateSelector', () => {
  const names = ['*.vioira.ggff.net', 'vioira.ggff.net'];
  function renderSelector(domains: string[], serverName = '', bound = true, capable = true) {
    const certificate = domains.length
      ? ({
          id: 'cert_edge',
          name: 'Edge',
          domains,
          not_after: '2027-12-01T12:00:00Z',
        } as CertificateSummary)
      : undefined;
    const candidates = {
      items: certificate ? [certificate] : [],
      verified: true,
      loading: false,
      certificateId: 'cert_edge',
      certificate,
      domains,
      serverName: serviceCertificateName(domains, serverName),
      ready: true,
      loadCandidates: async () => {},
    };
    return renderToStaticMarkup(
      <MemoryRouter>
        <ToastStackProvider>
          <CertificateSelector
            candidates={candidates}
            bound={bound}
            certificateCapable={capable}
            onChange={() => {}}
          />
        </ToastStackProvider>
      </MemoryRouter>,
    );
  }
  it('enforces certificate scope for replacement and pinned node versions', () => {
    expect(certificateDomainsWithin(names, names)).toBe(true);
    expect(certificateDomainsWithin(['jp.vioira.ggff.net'], names)).toBe(true);
    for (const list of [
      ['*.ggff.net'],
      ['*.a.vioira.ggff.net'],
      ['a.b.vioira.ggff.net'],
      ['vioira.ggff.net', 'other.example'],
      [],
    ])
      expect(certificateDomainsWithin(list, names)).toBe(false);
    expect(certificateDomainsWithin(names, ['jp.vioira.ggff.net'])).toBe(false);
    expect(serviceDomains(['*.vioira.ggff.net'], ['jp.vioira.ggff.net'])).toEqual([
      'jp.vioira.ggff.net',
    ]);
    expect(serviceDomains(['other.test'], names)).toEqual([]);
    expect(serviceDomains(names, ['*.vioira.ggff.net'])).toEqual(['*.vioira.ggff.net']);
  });
  it('composes exactly one concrete subdomain label and blocks invalid or nested input', () => {
    expect(concreteServerName(names[0], 'ToKyo-01')).toBe('tokyo-01.vioira.ggff.net');
    expect(concreteServerName(names[0], '7')).toBe('7.vioira.ggff.net');
    expect(concreteServerName(names[1], 'ignored')).toBe(names[1]);
    for (const prefix of [
      '',
      'a.b',
      '*.x',
      '-a',
      'a-',
      'a_b',
      'jp.vioira.ggff.net',
      'a'.repeat(64),
      'jp ',
    ])
      expect(concreteServerName(names[0], prefix)).toBe('');
    expect(serviceCertificateName(names, '')).toBe('');
    expect(serviceCertificateName(names, 'outside.example')).toBe('');
    expect(serviceCertificateName([names[1]], '')).toBe(names[1]);
  });
  it('matches only concrete DNS names and a single wildcard label', () => {
    const names = ['*.JP.example', 'hk.example'];
    expect(coversServerName(names, 'OSAKA.jp.example')).toBe(true);
    expect(coversServerName(names, 'hk.EXAMPLE')).toBe(true);
    for (const name of [
      '',
      'jp.example',
      'a.b.jp.example',
      '*.jp.example',
      '192.0.2.1',
      'hk.example:443',
      ' hk.example',
      'https://hk.example',
    ]) {
      expect(coversServerName(names, name)).toBe(false);
    }
  });

  it('only exposes a prefix input with a read-only suffix, and allows the apex separately', () => {
    const html = renderSelector(names, 'osaka.vioira.ggff.net');
    expect(html).toContain('子域名前缀');
    expect(html).toContain('value="osaka"');
    expect(html).toContain('>.vioira.ggff.net<');
    expect(html).not.toContain('value="osaka.vioira.ggff.net"');
    expect(html).toContain('跟随协议配置');
    expect(renderSelector(names, names[1])).not.toContain('子域名前缀');
    expect(renderSelector([names[0]])).toContain('子域名前缀');
  });
  it('locks a single exact name, and only offers a list for multiple exact names', () => {
    const exact = renderSelector(['jp.example']);
    expect(exact).toMatch(/<input[^>]*readOnly=""[^>]*value="jp.example"/);
    expect(exact).not.toContain('role="combobox"');
    const many = renderSelector(['jp.example', 'hk.example']);
    expect(many).toContain('role="combobox"');
    expect(many).not.toContain('子域名前缀');
  });
  it('requires a granted panel certificate with no directory fallback', () => {
    const unavailable = renderSelector([]);
    expect(unavailable).toContain('协议配置绑定的证书不可用');
    expect(unavailable).not.toContain('子域名前缀');
    expect(renderSelector([], '', false, false)).toContain('节点不支持面板证书');
    const picker = renderSelector(['jp.example'], '', false);
    expect(picker).toContain('role="combobox"');
    expect(picker).not.toContain('节点本地证书');
  });
  it('offers an unbound template choice only when there is no prior scope', () => {
    const render = (originalDomains?: string[]) =>
      renderToStaticMarkup(
        <MemoryRouter>
          <PanelCertificateField
            mode="preset"
            originalDomains={originalDomains}
            candidates={{
              items: [],
              loading: false,
              verified: true,
              loadCandidates: async () => {},
            }}
            onChange={() => {}}
          />
        </MemoryRouter>,
      );
    expect(render()).toContain('默认域名证书（可选）');
    expect(render()).toContain('在添加服务时选择');
    expect(render(names)).not.toContain('在添加服务时选择');
    expect(render(names)).toContain('原范围');
  });
});
