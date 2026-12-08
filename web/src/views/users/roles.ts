import type { Account, TeamRole } from '@/api/users';
import type { BadgeTone } from '@/components/arc/badge/badge';

export type UserLens = 'all' | 'admin' | 'operator' | 'viewer' | 'invited';

export interface RoleDefinition {
  role: TeamRole;
  label: string;
  tone: BadgeTone;
  outline?: boolean;
  summary: string;
  capabilities: string[];
  restriction: string;
}

export const ROLE_ORDER: readonly TeamRole[] = ['admin', 'operator', 'viewer'];

export const ROLE_DEFINITIONS: Record<TeamRole, RoleDefinition> = {
  admin: {
    role: 'admin',
    label: '管理员',
    tone: 'info',
    summary: '拥有当前实例完整管理权限，可管理团队成员、订阅用户、节点与系统设置。',
    capabilities: [
      '邀请或移除团队成员，调整实例角色',
      '管理普通订阅用户、分发规则与注册令牌',
      '操作节点引擎、证书、系统设置与备份恢复',
    ],
    restriction: '实例至少保留一名已启用的管理员',
  },
  operator: {
    role: 'operator',
    label: '操作员',
    tone: 'neutral',
    summary: '在已授权的节点范围内管理代理引擎、分发规则与运维任务。',
    capabilities: [
      '配置与维护授权节点上的代理引擎与服务',
      '管理授权范围内的中转链路与分发规则',
      '派发并跟踪授权节点的运维任务',
    ],
    restriction: '不可调整团队角色、订阅成员或系统设置',
  },
  viewer: {
    role: 'viewer',
    label: '只读',
    tone: 'neutral',
    outline: true,
    summary: '查看节点、任务与实时监控状态，不能执行任何变更操作。',
    capabilities: ['查看节点状态、资产信息与实时监控曲线', '查看任务执行记录与历史状态'],
    restriction: '不可发起变更、导出凭据或修改配置',
  },
};

export const ROLE_RADIO_OPTIONS = ROLE_ORDER.map((role) => ({
  value: role,
  label: `${ROLE_DEFINITIONS[role].label} (${role})`,
  description: ROLE_DEFINITIONS[role].summary,
}));

export interface AccountSummary {
  total: number;
  admin: number;
  operator: number;
  viewer: number;
  invited: number;
  activeAdmins: number;
}

export function summarizeAccounts(items: readonly Account[]): AccountSummary {
  const summary: AccountSummary = {
    total: items.length,
    admin: 0,
    operator: 0,
    viewer: 0,
    invited: 0,
    activeAdmins: 0,
  };
  for (const item of items) {
    summary[item.role] += 1;
    if (item.status === 'invited') {
      summary.invited += 1;
    } else if (item.status === 'active' && item.role === 'admin') {
      summary.activeAdmins += 1;
    }
  }
  return summary;
}

export function filterAccounts(
  items: readonly Account[],
  lens: UserLens,
  query: string,
): Account[] {
  const normalized = query.trim().toLowerCase();
  return items.filter((item) => {
    if (lens === 'invited') {
      if (item.status !== 'invited') return false;
    } else if (lens !== 'all' && item.role !== lens) {
      return false;
    }
    if (!normalized) return true;
    return (
      item.username.toLowerCase().includes(normalized) ||
      item.email.toLowerCase().includes(normalized)
    );
  });
}

export function formatUtcTimestamp(value: string): string {
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return value;
  return date.toISOString().slice(0, 16).replace('T', ' ');
}

export function formatLocalTimestamp(value: string, compact = false): string {
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return value;
  return compact
    ? date.toLocaleString('zh-CN', {
        month: '2-digit',
        day: '2-digit',
        hour: '2-digit',
        minute: '2-digit',
        hour12: false,
      })
    : date.toLocaleString('zh-CN', {
        year: 'numeric',
        month: '2-digit',
        day: '2-digit',
        hour: '2-digit',
        minute: '2-digit',
        hour12: false,
      });
}
