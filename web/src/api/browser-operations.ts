// Explicit browser WS operation names share the REST operation IDs.
const operations: [string, RegExp, string][] = [
  ['GET', /^\/nodes\/([^/]+)\/agent-update$/, 'getAgentUpdate'],
  ['PUT', /^\/nodes\/([^/]+)\/agent-update$/, 'setAgentUpdatePolicy'],
  ['POST', /^\/nodes\/([^/]+)\/agent-update$/, 'startAgentUpdate'],
  ['PATCH', /^\/nodes\/([^/]+)\/settings$/, 'saveNodeSettings'],
  ['PUT', /^\/nodes\/([^/]+)\/billing$/, 'saveNodeBilling'],
  ['PATCH', /^\/nodes\/([^/]+)$/, 'renameNode'],
  ['POST', /^\/node-registration-tokens$/, 'createRegistrationToken'],
  ['GET', /^\/node-registration-tokens$/, 'listRegistrationTokens'],
  ['DELETE', /^\/node-registration-tokens\/([^/]+)$/, 'revokeRegistrationToken'],
  ['GET', /^\/node-registration-tokens\/([^/]+)\/nodes$/, 'listRegistrationRecords'],
  ['GET', /^\/nodes\/([^/]+)$/, 'getNode'],
  ['DELETE', /^\/nodes\/([^/]+)$/, 'deleteNode'],
  ['POST', /^\/nodes\/batch-delete$/, 'batchDeleteNodes'],
  ['POST', /^\/nodes\/([^/]+)\/revoke$/, 'revokeNode'],
  ['POST', /^\/nodes\/([^/]+)\/reenrollment$/, 'resetEnrollment'],
  ['POST', /^\/nodes\/([^/]+)\/enrollment-token$/, 'renewEnrollment'],
  ['DELETE', /^\/nodes\/([^/]+)\/enrollment-token$/, 'revokeEnrollment'],
  ['GET', /^\/nodes\/([^/]+)\/tasks$/, 'listNodeTasks'],
  ['POST', /^\/nodes\/([^/]+)\/tasks$/, 'createTask'],
  ['GET', /^\/tasks\/(?!summary$)([^/]+)$/, 'getTask'],
  ['POST', /^\/tasks\/([^/]+)\/cancel$/, 'cancelTask'],
  ['GET', /^\/nodes\/([^/]+)\/engine-access$/, 'listNodeEngineAccess'],
  ['GET', /^\/users\/([^/]+)\/engine-access$/, 'listUserEngineAccess'],
  ['DELETE', /^\/users\/([^/]+)\/engine-access\/([^/]+)$/, 'removeUserEngineAccess'],
  ['POST', /^\/users\/([^/]+)\/subscription-ownership$/, 'transferSubscriptionOwnership'],
  ['GET', /^\/search$/, 'searchEntities'],
  ['GET', /^\/proxy\/services$/, 'listProxyServices'],
  ['GET', /^\/nodes\/([^/]+)\/engine-catalog$/, 'nodeEngineCatalog'],
  ['POST', /^\/nodes\/([^/]+)\/engine-catalog\/refresh$/, 'refreshNodeEngineCatalog'],
  ['GET', /^\/nodes\/([^/]+)\/engines$/, 'listEngines'],
  ['POST', /^\/nodes\/([^/]+)\/engines$/, 'installEngine'],
  ['GET', /^\/engines\/([^/]+)$/, 'getEngine'],
  ['PUT', /^\/engines\/([^/]+)\/draft$/, 'saveEngineDraft'],
  ['POST', /^\/engines\/([^/]+)\/actions$/, 'engineAction'],
  ['GET', /^\/engines\/([^/]+)\/presence$/, 'getEnginePresence'],
  ['POST', /^\/engines\/([^/]+)\/connections$/, 'engineConnections'],
  ['POST', /^\/engines\/([^/]+)\/sync$/, 'retryEngineSync'],
  ['PUT', /^\/nodes\/([^/]+)\/engine-access$/, 'grantEngineAccess'],
  ['GET', /^\/nodes\/([^/]+)\/telemetry-settings$/, 'getTelemetrySettings'],
  ['GET', /^\/nodes\/([^/]+)\/telemetry-settings\/status$/, 'getTelemetrySettingsStatus'],
  ['PUT', /^\/nodes\/([^/]+)\/telemetry-settings$/, 'saveTelemetrySettings'],
  ['POST', /^\/nodes\/([^/]+)\/traffic-calibrations$/, 'calibrateTraffic'],
  ['GET', /^\/nodes\/([^/]+)\/metrics\/history$/, 'nodeMetricHistory'],
  ['GET', /^\/nodes\/([^/]+)\/metrics\/trends$/, 'nodeMetricTrends'],
  ['GET', /^\/nodes\/([^/]+)\/tcp-probes\/history$/, 'nodeTCPProbeHistory'],
  ['GET', /^\/certificates$/, 'listCertificates'],
  ['GET', /^\/certificates\/scanner$/, 'getCertificateScanner'],
  ['PUT', /^\/certificates\/scanner$/, 'updateCertificateScanner'],
  ['POST', /^\/certificates\/scanner\/run$/, 'runCertificateScan'],
  ['GET', /^\/certificates\/([^/]+)$/, 'getCertificate'],
  ['PUT', /^\/certificates\/([^/]+)\/grants$/, 'setCertificateGrants'],
  ['POST', /^\/certificates\/([^/]+)\/versions\/revoke$/, 'revokeCertificateVersion'],
  ['POST', /^\/certificates\/([^/]+)\/deploy$/, 'deployCertificate'],
  ['POST', /^\/certificates\/([^/]+)\/nodes\/([^/]+)\/reconcile$/, 'reconcileCertificateNode'],
  ['GET', /^\/nodes\/([^/]+)\/port-allocations$/, 'listPortAllocations'],
  ['GET', /^\/nodes\/([^/]+)\/available-ports$/, 'listAvailablePorts'],
  ['POST', /^\/nodes\/([^/]+)\/port-allocations$/, 'createPortAllocation'],
  ['POST', /^\/nodes\/([^/]+)\/port-allocations\/import$/, 'importPortAllocations'],
  ['PUT', /^\/nodes\/([^/]+)\/port-allocations\/([^/]+)$/, 'updatePortAllocation'],
  ['DELETE', /^\/nodes\/([^/]+)\/port-allocations\/([^/]+)$/, 'deletePortAllocation'],
  ['DELETE', /^\/protocol-presets\/([^/]+)$/, 'deleteProtocolPreset'],
  ['POST', /^\/protocol-presets\/([^/]+)\/copy$/, 'copyProtocolPreset'],
  ['GET', /^\/protocol-presets$/, 'listProtocolPresets'],
  ['GET', /^\/protocol-presets\/([^/]+)$/, 'getProtocolPreset'],
  ['GET', /^\/outbounds$/, 'listOutbounds'],
  ['GET', /^\/engines\/([^/]+)\/configuration\/([^/]+)$/, 'getEngineConfiguration'],
  ['POST', /^\/subscription-rules\/swap$/, 'swapSubscriptionRules'],
  ['GET', /^\/subscription-recovery$/, 'listSubscriptionRecoveries'],
  ['GET', /^\/subscription-recovery\/([^/]+)$/, 'getSubscriptionRecovery'],
];
export function browserOperation(
  method: string,
  path: string,
): { method: string; id?: string; task?: string; node_id?: string } | undefined {
  for (const [verb, pattern, operation] of operations) {
    const match = verb === method && pattern.exec(path);
    if (match && (operation.includes('PortAllocation') || operation === 'listAvailablePorts'))
      return { method: operation, node_id: match[1], id: match[2] };
    if (
      match &&
      (operation === 'reconcileCertificateNode' || operation === 'removeUserEngineAccess')
    )
      return { method: operation, id: match[1], node_id: match[2] };
    if (match) return { method: operation, id: match[1], ...(match[2] ? { task: match[2] } : {}) };
  }
}
