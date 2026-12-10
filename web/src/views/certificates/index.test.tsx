import { renderToStaticMarkup } from 'react-dom/server';
import { MemoryRouter } from 'react-router';
import { describe, expect, it, vi } from 'vitest';
import type { Session } from '@/api/auth';
import { ToastStackProvider } from '@/components/arc/toast-stack/toast-stack';
import CertificateSelector from '@/views/node-details/components/CertificateSelector';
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
  it('falls back to legacy local certificate ID input when node lacks certificate capability', () => {
    const html = renderToStaticMarkup(
      <MemoryRouter>
        <ToastStackProvider>
          <CertificateSelector
            candidates={{
              items: null,
              loading: false,
              selected: false,
              verified: false,
              loadCandidates: async () => {},
            }}
            serverName="hy2.edge.example.com"
            certificateCapable={false}
            source="panel"
            certificateId="edge"
            onChange={() => {}}
          />
        </ToastStackProvider>
      </MemoryRouter>,
    );
    expect(html).toContain('节点证书标识');
    expect(html).toContain('尚未支持面板证书');
    expect(html).not.toContain('选择面板证书');
  });

  it('renders panel certificate selector and source switch on capable nodes', () => {
    const html = renderToStaticMarkup(
      <MemoryRouter>
        <ToastStackProvider>
          <CertificateSelector
            candidates={{
              items: null,
              loading: false,
              selected: false,
              verified: false,
              loadCandidates: async () => {},
            }}
            serverName="hy2.edge.example.com"
            certificateCapable
            source="panel"
            certificateId=""
            error="请选择有效的面板证书。"
            onChange={() => {}}
          />
        </ToastStackProvider>
      </MemoryRouter>,
    );
    expect(html).toContain('面板证书');
    expect(html).toContain('节点本地证书');
    expect(html).toContain('选择面板证书');
    expect(html).toContain('管理证书');
    const trigger = html.match(/<button[^>]*role="combobox"[^>]*>/)?.[0];
    expect(trigger).toContain('aria-invalid="true"');
    const description = trigger?.match(/aria-describedby="([^"]+)"/)?.[1];
    const [hint, error] = description?.split(' ') ?? [];
    expect(html).toContain(`id="${hint}"`);
    const message = html.match(/<p[^>]*role="alert"[^>]*>请选择有效的面板证书。<\/p>/)?.[0];
    expect(message).toContain(`id="${error}"`);
    expect(message).toContain('tabindex="-1"');
  });
});
