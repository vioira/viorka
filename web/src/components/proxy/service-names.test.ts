import { describe, expect, it } from 'vitest';
import { serviceNameIssue, suggestedRelayName, suggestedServiceName } from './service-names';

describe('代理服务与托管中转线路自动命名', () => {
  it('保留节点名中已有的旗帜和协议配置原文', () => {
    expect(suggestedServiceName('🇯🇵甲骨文AMD', 'ss', 'JP')).toBe('🇯🇵甲骨文AMD-ss');
    expect(suggestedServiceName('🇭🇰自定义', 'VLESS + 443', 'US')).toBe('🇭🇰自定义-VLESS + 443');
  });

  it('以实际落地服务名开头，仅在入口节点前加入口旗帜', () => {
    expect(suggestedRelayName('🇺🇸甲骨文ARM-hy2', '广州联通', 'CN')).toBe(
      '🇺🇸甲骨文ARM-hy2→🇨🇳广州联通中转',
    );
    expect(suggestedRelayName('自定义-01', '香港腾讯云', 'HK')).toBe('自定义-01→🇭🇰香港腾讯云中转');
  });

  it('入口地区未知时省略旗帜，已有旗帜和中转后缀不重复', () => {
    expect(suggestedRelayName('落地', '入口')).toBe('落地→入口中转');
    expect(suggestedRelayName('落地', '🇸🇬新加坡中转', 'SG')).toBe('落地→🇸🇬新加坡中转');
  });

  it('按 UTF-8 字节校验，保留超出限制的完整名称供手动修改', () => {
    const service = suggestedServiceName('日'.repeat(39), 'ss', 'JP');
    expect(serviceNameIssue(service, '服务名称')).toBe('');
    expect(serviceNameIssue(`${service}x`, '服务名称')).toContain('128 字节');
    const route = suggestedRelayName(service, '广州联通', 'CN');
    expect(route).toBe(`${service}→🇨🇳广州联通中转`);
    expect(serviceNameIssue(route, '线路名称')).toContain('128 字节');
  });
});
