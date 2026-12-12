import { ArrowUpRight, Check } from 'lucide-react';
import { Link } from 'react-router';
import type { TeamRole } from '@/api/users';
import { Badge } from '@/components/arc/badge/badge';
import { type AccountSummary, ROLE_DEFINITIONS, ROLE_ORDER } from '../roles';

export default function RolePermissions({
  isAdmin,
  currentRole,
  summary,
  countsLoaded,
}: {
  isAdmin: boolean;
  currentRole: TeamRole;
  summary?: AccountSummary;
  countsLoaded?: boolean;
}) {
  return (
    <section aria-labelledby="roles-heading" className="v-card">
      <div className="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
        <div className="min-w-0">
          <h2 id="roles-heading" className="v-card-title">
            角色权限
          </h2>
          <p className="v-card-description">
            团队角色仅作用于当前控制台实例，与普通代理订阅用户相互独立。
          </p>
        </div>
        {isAdmin && (
          <Link
            to="/subscriptions"
            className="inline-flex shrink-0 items-center gap-1 self-start text-(length:--text-sm) min-h-10 font-medium text-(--accent-strong) hover:underline sm:min-h-0"
          >
            前往订阅工作台
            <ArrowUpRight size={15} strokeWidth={1.75} aria-hidden="true" />
          </Link>
        )}
      </div>

      <div className="mt-4 grid grid-cols-1 gap-3 md:grid-cols-3">
        {ROLE_ORDER.map((roleKey) => {
          const def = ROLE_DEFINITIONS[roleKey];
          const isCurrent = currentRole === roleKey;
          const count = summary ? summary[roleKey] : undefined;
          return (
            <article
              key={roleKey}
              className={`flex min-w-0 flex-col justify-between gap-3 rounded-(--radius-control) border-[1px] p-4 ${
                isCurrent && !isAdmin
                  ? 'border-(--table-row-selected-border) bg-surface-raised'
                  : 'border-border-subtle bg-surface-muted/40'
              }`}
            >
              <div className="space-y-3">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="flex flex-wrap items-center gap-2">
                    <Badge size="sm" tone={def.tone} outline={def.outline}>
                      {def.label}
                    </Badge>
                    <code className="font-mono text-(length:--text-xs) text-text-muted">
                      {def.role}
                    </code>
                  </div>
                  {isCurrent && !isAdmin ? (
                    <Badge size="sm" tone="info" outline>
                      当前角色
                    </Badge>
                  ) : countsLoaded && count !== undefined ? (
                    <span className="text-(length:--text-xs) text-text-secondary tabular-nums">
                      {count} 位
                    </span>
                  ) : null}
                </div>

                <ul className="space-y-1.5 text-(length:--text-xs) leading-relaxed text-text-secondary">
                  {def.capabilities.map((capability) => (
                    <li key={capability} className="flex items-start gap-2">
                      <Check
                        size={14}
                        strokeWidth={1.75}
                        className="mt-0.5 shrink-0 text-text-muted"
                        aria-hidden="true"
                      />
                      <span>{capability}</span>
                    </li>
                  ))}
                </ul>
              </div>

              <p className="border-t border-border-subtle pt-2.5 text-(length:--text-xs) text-text-muted">
                {def.restriction}
              </p>
            </article>
          );
        })}
      </div>
    </section>
  );
}
