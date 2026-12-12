import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it } from 'vitest';
import { ToastStackProvider } from '@/components/arc/toast-stack/toast-stack';
import DataTable, { type DataTableProps } from './index';

type Row = { id: string; name: string };
function render(props: Partial<DataTableProps<Row>> = {}) {
  return renderToStaticMarkup(
    <ToastStackProvider>
      <DataTable<Row>
        rows={[]}
        columns={[{ key: 'name', label: '名称' }]}
        rowKey="id"
        caption="节点"
        {...props}
      />
    </ToastStackProvider>,
  );
}

describe('table data availability', () => {
  it('includes the column headers in every body state', () => {
    for (const props of [
      {},
      { loading: true, loaded: false },
      { loaded: false, error: '读取失败' },
      { rows: [{ id: 'node-1', name: '已有节点' }] },
    ]) {
      expect(render(props)).toMatch(/<thead[^>]*>.*<th [^>]*>.*名称.*<\/thead>/);
    }
  });
  it('illustrates a confirmed empty collection', () => {
    const html = render({ selectable: true });
    expect(html).toMatch(
      /<tbody[^>]*>.*<td [^>]*colSpan="2">.*\/image\/states\/light\/empty\.svg.*<\/tbody>/i,
    );
  });
  it('releases fixed column widths in the empty state', () => {
    const columns = [{ key: 'name', label: '名称', width: 900 }];
    const empty = render({ minWidth: 1040, columns });
    const loading = render({ minWidth: 1040, columns, loading: true });
    const populated = render({ minWidth: 1040, columns, rows: [{ id: '1', name: '节点' }] });
    expect(empty).toContain('data-empty="true"');
    expect(empty).not.toContain('width:900px');
    for (const html of [loading, populated]) {
      expect(html).not.toContain('data-empty=');
      expect(html).toContain('width:900px');
    }
  });
  it('keeps unread and failed data unknown instead of claiming emptiness', () => {
    for (const props of [{ loaded: false }, { error: '读取失败' }]) {
      const html = render(props);
      expect(html).toContain('节点尚未读取');
      expect(html).not.toContain('/image/states/');
      expect(html).not.toContain('暂无数据');
    }
  });
  it('uses skeletons during first load rather than an empty illustration', () => {
    const html = render({
      loading: true,
      loaded: false,
      selectable: true,
      columns: [
        { key: 'name', label: '名称' },
        { key: 'id', label: '标识' },
      ],
    });
    expect(html).toContain('正在加载节点');
    expect(html).toMatch(/<tbody[^>]*aria-busy="true"/);
    const skeletonRows = html.match(
      /<tr data-placeholder="loading" aria-hidden="true"[^>]*>.*?<\/tr>/g,
    );
    expect(skeletonRows).toHaveLength(3);
    for (const row of skeletonRows ?? []) {
      expect(row.match(/<td\b/g)).toHaveLength(3);
    }
    expect(html).not.toContain('/image/states/');
  });
  it('retains confirmed empty results during refresh and after a refresh failure', () => {
    for (const props of [{ loading: true }, { error: '读取失败' }]) {
      const html = render({ loaded: true, ...props });
      expect(html).toContain('/image/states/light/empty.svg');
      expect(html).not.toContain('data-placeholder="loading"');
    }
  });
  it('retains existing rows during refresh and failures', () => {
    for (const props of [{ loading: true }, { error: '读取失败' }]) {
      const html = render({ rows: [{ id: 'node-1', name: '已有节点' }], ...props });
      expect(html).toContain('已有节点');
      expect(html).not.toContain('data-placeholder="loading"');
      expect(html).not.toContain('/image/states/');
    }
  });
  it('shows a distinct no-results scene and a caller supplied action', () => {
    const html = render({
      emptyMessage: '没有匹配的节点',
      emptyState: { variant: 'no-results', action: <a href="/nodes">查看全部节点</a> },
    });
    expect(html).toContain('/no-results.svg');
    expect(html).toContain('查看全部节点');
  });

  it('uses structured cards for labelled columns and respects explicit comparison tables', () => {
    const columns = [
      { key: 'name', label: '名称', mobileRole: 'title' as const },
      { key: 'id', label: '标识', mobileRole: 'wide' as const },
    ];
    for (const state of [{}, { loading: true }, { rows: [{ id: 'n', name: '节点' }] }]) {
      expect(render({ ...state, columns })).toContain('data-mobile-mode="card"');
    }
    expect(render({ columns, mobileMode: 'scroll' })).toContain('data-mobile-mode="scroll"');
  });

  it('keeps simple comparison tables scrollable and supports explicit card mode', () => {
    const defaultHtml = render({
      rows: [{ id: 'node-1', name: '东京节点' }],
      columns: [
        { key: 'name', label: '名称', sortable: false },
        { key: 'id', label: '标识', sortable: false },
      ],
    });
    expect(defaultHtml).toContain('data-mobile-mode="scroll"');
    expect(defaultHtml).not.toContain('data-has-sortable=');
    expect(defaultHtml).toContain('data-has-body-fields="true"');
    expect(defaultHtml).not.toContain('data-has-subtitle=');
    expect(defaultHtml).not.toContain('data-has-status=');
    expect(defaultHtml).toMatch(/data-label="名称"[^>]*data-mobile-role="title"/);
    expect(defaultHtml).toMatch(/data-label="标识"[^>]*data-mobile-role="meta"/);

    type TaskRow = { id: string; op: string; state: string; note: string };
    const cardHtml = renderToStaticMarkup(
      <ToastStackProvider>
        <DataTable<TaskRow>
          mobileMode="card"
          rows={[{ id: 't-1', op: '安装引擎', state: 'failed', note: '校验失败' }]}
          rowKey="id"
          caption="任务"
          columns={[
            { key: 'id', label: '任务 ID', sortable: false, mobileRole: 'subtitle' },
            { key: 'op', label: '类型', mobileRole: 'title' },
            { key: 'state', label: '状态', mobileRole: 'status' },
            { key: 'note', label: '说明', sortable: false, mobileRole: 'wide' },
          ]}
        />
      </ToastStackProvider>,
    );
    expect(cardHtml).toContain('data-mobile-mode="card"');
    expect(cardHtml).toContain('data-has-sortable="true"');
    expect(cardHtml).toContain('data-has-subtitle="true"');
    expect(cardHtml).toContain('data-has-status="true"');
    expect(cardHtml).toContain('data-has-body-fields="true"');
    expect(cardHtml).toMatch(/data-label="任务 ID"[^>]*data-mobile-role="subtitle"/);
    expect(cardHtml).toMatch(/data-label="类型"[^>]*data-mobile-role="title"/);
    expect(cardHtml).toMatch(/data-label="状态"[^>]*data-mobile-role="status"/);
    expect(cardHtml).toMatch(/data-label="说明"[^>]*data-mobile-role="wide"/);
  });
});
