import type { Session } from './auth';
import { ApiError, apiRequest } from './client';
import { isNodeBilling, type NodeBilling } from './node-billing';
import { isTelemetrySettings, type TelemetrySettings } from './telemetry';

export type BillingUpdate = Omit<NodeBilling, 'revision' | 'expires_at'> & {
  expected_revision: number;
  expires_on?: string;
  time_zone?: string;
  keep_expiry?: boolean;
};
type Update = {
  probe_method?: 'icmp' | 'tcp';
  kind?: string;
  expected_kind?: string;
  domain?: string;
  expected_domain?: string;
  billing?: BillingUpdate;
  telemetry?: TelemetrySettings;
};
type Result = {
  probe_method?: TelemetrySettings['probe_method'];
  probe_source?: TelemetrySettings['probe_source'];
  kind?: string;
  domain?: string;
  billing?: NodeBilling;
  telemetry?: TelemetrySettings;
};

export async function saveNodeSettings(
  session: Session,
  id: string,
  update: Update,
  signal?: AbortSignal,
): Promise<Result> {
  const result = await apiRequest<Result>(`/nodes/${encodeURIComponent(id)}/settings`, {
    method: 'PATCH',
    csrfToken: session.csrf_token,
    json: update,
    signal,
  });
  if (result?.telemetry && result.probe_method !== undefined) {
    result.telemetry = {
      ...result.telemetry,
      probe_method: result.probe_method,
      probe_source: result.probe_source,
    };
  }
  if (
    !result ||
    (update.kind !== undefined && result.kind !== update.kind) ||
    (update.domain !== undefined && typeof result.domain !== 'string') ||
    (update.billing && !isNodeBilling(result.billing)) ||
    (update.telemetry && !isTelemetrySettings(result.telemetry))
  ) {
    throw new ApiError('节点设置响应无效，请重新读取。', 'invalid-response');
  }
  return result;
}
