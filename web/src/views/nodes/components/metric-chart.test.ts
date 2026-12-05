import { expect, it } from 'vitest';
import { metricCharts } from './metric-chart';

it('uses bytes per second for network charts and leaves unknown values unknown', () => {
  expect(metricCharts().find((chart) => chart.key === 'network')).toMatchObject({
    unit: 'B/s',
    value: '未知 / 未知',
  });
});
