import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it, vi } from 'vitest';
import type { Catalog, Category } from '@/api/public-status';
import { ToastStackProvider } from '@/components/arc/toast-stack/toast-stack';
import { BillingInputError, billingValues } from '@/utils/node-billing';
import { TrafficCycleError, trafficValues } from '@/utils/traffic-settings';
import EnrollmentForm, { enrollmentSettings } from './EnrollmentForm';

const group: Category = { kind: 'group', id: 'g', name: 'Tokyo', shared: false };
const tag: Category = { kind: 'tag', id: 't', name: 'Asia', shared: true };
const draft: Category = { kind: 'tag', id: '', name: 'Fast', shared: false };
const catalog = { revision: 7, items: [group, tag] };

function render(catalog: Catalog | null, loading = false) {
  return renderToStaticMarkup(
    <ToastStackProvider>
      <EnrollmentForm
        formId="enrollment"
        pending={false}
        catalogState={{ catalog, loading, refresh: vi.fn(), setCatalog: vi.fn() }}
        onGenerate={vi.fn()}
        reportError={vi.fn()}
      />
    </ToastStackProvider>,
  );
}

describe('single node enrollment', () => {
  it('offers initial metadata and traffic settings without requiring telemetry or a category', () => {
    const html = render({ revision: 1, items: [] });
    for (const label of [
      '节点名称',
      '节点类型',
      '节点域名',
      '未分组',
      '选择标签',
      '费用与续期',
      '每期总价',
      '货币',
      '计费周期',
      '到期日期',
      '永不过期',
      '流量与配额',
      '每周期流量额度（GB）',
      '流量计费方式',
      '账期与网卡',
      '每月重置日期',
      '重置时间',
      '计费时区',
      '统计网卡',
    ]) {
      expect(html).toContain(label);
    }
    expect(html).not.toContain('用量预览');
    expect(html).not.toContain('需点击底部保存生效');
    expect(enrollmentSettings('  ', trafficValues(), [], null, billingValues())).toEqual({});
  });

  it('submits rental costs and local end-of-day expiry independently of the traffic cycle', () => {
    const zone = Intl.DateTimeFormat().resolvedOptions().timeZone;
    const flow = { ...trafficValues(), timezone: zone === 'Asia/Tokyo' ? 'UTC' : 'Asia/Tokyo' };
    const values = billingValues();
    values.expiry = '2028-02-29';
    const submit = () => enrollmentSettings('', flow, [], null, values);
    expect(submit().billing).toEqual({ expires_on: '2028-02-29', time_zone: zone });
    values.fee = { price: '900719925474099.17', currency: 'USD', period: '12' };
    expect(submit().billing).toEqual({
      price: '900719925474099.17',
      currency: 'USD',
      period_months: 12,
      expires_on: '2028-02-29',
      time_zone: zone,
    });
    expect(submit().traffic?.timezone).toBe(flow.timezone);
    values.expiry = '';
    values.fee = { price: '0', currency: 'JPY', period: '3' };
    expect(submit().billing).toEqual({ price: '0', currency: 'JPY', period_months: 3 });
    values.fee.price = '';
    expect(submit()).not.toHaveProperty('billing');
  });

  it.each([
    ['5', '', '1'],
    ['5', 'CNY', ''],
    ['1.50', 'JPY', '1'],
    ['-1', 'CNY', '6'],
    ['7.001', 'EUR', '12'],
    ['92233720368547758.08', 'USD', '12'],
    ['9223372036854775808', 'JPY', '12'],
  ])(
    'rejects invalid rental prices or incomplete selections (%s %s / %s)',
    (price, currency, period) => {
      const values = { fee: { price, currency, period }, expiry: '' };
      expect(() => enrollmentSettings('', trafficValues(), [], null, values)).toThrow(
        BillingInputError,
      );
    },
  );

  it('keeps basic enrollment available when the catalog is loading or unavailable', () => {
    const loading = render(null, true);
    expect(loading).toContain('正在读取分组与标签');
    expect(loading).not.toContain('未分组');
    const failed = render(null);
    expect(failed).toContain('重新读取分组与标签');
    expect(failed).toContain('节点域名');
    expect(failed).not.toContain('未分组');
  });

  it('routes invalid dates through form validation so collapsed fields can be revealed', () => {
    expect(render(catalog)).toContain('noValidate');
    for (const day of ['', '0', '32', '1.5']) {
      expect(() => enrollmentSettings('', { ...trafficValues(), day }, [], null)).toThrow(
        TrafficCycleError,
      );
    }
  });

  it('preserves the catalog revision, sends only IDs for existing items and converts GB exactly', () => {
    const flow = {
      ...trafficValues(),
      quota: '1.5',
      billing: 'outbound' as const,
      day: '31',
      time: '02:45',
      timezone: 'Asia/Shanghai',
      interfaces: 'eth1, eth0,eth1',
    };
    expect(enrollmentSettings(' edge.example.com ', flow, [group, tag, draft], catalog)).toEqual({
      domain: 'edge.example.com',
      categories: {
        revision: 7,
        items: [
          { kind: 'group', id: 'g' },
          { kind: 'tag', id: 't' },
          { kind: 'tag', name: 'Fast' },
        ],
      },
      traffic: {
        interfaces: 'eth0,eth1',
        reset_day: 31,
        reset_hour: 2,
        reset_minute: 45,
        timezone: 'Asia/Shanghai',
        billing_mode: 'outbound',
        quota_bytes: '1610612736',
      },
    });
    expect(catalog.items).toEqual([group, tag]);
  });

  it('does not silently drop stale choices or create duplicates when the catalog changes', () => {
    const submit = (item: Category) => enrollmentSettings('', trafficValues(), [item], catalog);
    expect(() => submit({ ...tag, id: 'removed' })).toThrow('已变化');
    expect(() => submit({ ...tag, shared: false })).toThrow('已变化');
    expect(() => submit({ ...draft, name: 'Asia' })).toThrow('已存在');
    expect(() => enrollmentSettings('', { ...trafficValues(), quota: '-1' }, [], null)).toThrow(
      '非负',
    );
    expect(() =>
      enrollmentSettings('', { ...trafficValues(), interfaces: 'bad name' }, [], null),
    ).toThrow('网卡');
  });
});
