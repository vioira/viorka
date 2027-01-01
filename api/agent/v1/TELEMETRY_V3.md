# Telemetry v3 contract

Current contract revision 2026-12-03 adds WSS-only reporting and separate user metering pages. Schema and generated models are synchronized between Panel and Agent. Telemetry v3 is the only implemented monitoring protocol and is enabled by default; explicit startup disable does not restore retired monitoring.

## Negotiation and compatibility

Envelope remains 1.0. The Agent advertises `node.telemetry.v3`; the Panel sends `node.telemetry.ready` after `system.hello_ack`. Ready binds the generation and settings. A correlated applied `node.settings.v3_result` activates shared POST/WSS admission. Reconnection negotiates a new session generation while retaining the Agent run. No ready within ten seconds causes a connection error and retry, never legacy fallback. Retired metrics/settings definitions and hello fields are removed. Old monitoring requires upgrading both peers.

Agents that advertise `node.telemetry.activation.v1` receive `activation_ack: true` in Ready from a supporting Panel. After successfully activating POST/WSS admission, the Panel sends `node.telemetry.activated` with the current generation and the applied settings result's message ID as its correlation ID. The Agent continues sampling and buffers points while waiting for that confirmation. The existing ten-second negotiation deadline also bounds the wait for activation. After confirmation, the scheduler can replay buffered observations using the active credential, subject to its retry budget. If either peer lacks the extension, telemetry continues using the existing v3 exchange.

| Message | Payload | Direction |
| --- | --- | --- |
| node.telemetry.ready | TelemetryReady | Panel to Agent |
| node.telemetry.activated | TelemetryActivated | Panel to Agent |
| node.settings.v3 | TelemetrySettings | Panel to Agent |
| node.settings.v3_result | TelemetrySettingsResult | Agent to Panel |
| node.metrics.v3 | TelemetryBatch | Agent to Panel |
| node.metrics.receipt | TelemetryReceipt | Panel to Agent |
| node.metrics.demand | TelemetryDemand | Panel to Agent |
| node.metrics.demand_result | TelemetryDemandResult | Agent to Panel |

The Agent advertises `node.telemetry.wss.v1` to use the management WSS for
ordinary and realtime uploads. A supporting Panel sets `websocket_only: true`
in Ready. Ordinary reporting is admitted without a viewer lease. The lease
changes sampling frequency, and metering pages can be sent with independent
bounded pacing. The active session cannot submit a separate HTTP upload.
If the WSS closes, the Agent continues bounded collection and replays after
activation on the next connection.
The wire and REST mode value `http` still denotes ordinary sampling for
compatibility, including when the samples are carried over WSS. Alert windows
use the ordinary fast sampling cadence unless a realtime lease is active.

### Optional heartbeat diagnostics

An Agent advertising `node.diagnostics.v1` may attach a `TelemetryDiagnostics`
object to `node.heartbeat` after the Panel confirms `diagnostics: true` in
`system.hello_ack` and telemetry activates. Without agreement the Agent omits
the field. A diagnostics snapshot requires no viewer lease or metrics receipt.
It can report backoff while the Panel is refusing metrics.

Optional completion, send and receipt timestamps use Unix seconds.
`traffic_save_at` records the latest verified ledger checkpoint, including a
valid checkpoint read at startup. A skipped or failed write leaves that time
unchanged. The current failure flag is independent of the timestamp. Queue age
and remaining ordinary backoff are durations in seconds at heartbeat time.
The scheduler counts retried FIFO batches separately from requeued samples.
Counters survive a reconnect within a run. The Panel records heartbeat arrival
using its own clock and discards the snapshot on disconnect. Only bounded
fields and enumerated errors are allowed. Raw log messages are excluded.

`ip_at` records completion of the public address check. The Agent sets
`ip_error` if the worker fails or neither address family yields an address.
An IPv4-only or IPv6-only observation retains the other family's
`ipv6_unavailable` or `ipv4_unavailable` code in the sample. Older Agents
may set `ip_error` for either missing family. A receiver may explain that flag
with a fresh single-family sample from the same check.

## Sampling and validation

C is an integer 1–60 (default 30), R 30–180 (default 60), W 1–5 (default 2).
C is independent of R, including C>R. Ordinary WSS uses C for fast and R for full and reporting;
realtime uses W for fast/send, with full still on R. IP refresh is 600 seconds.
On cold start, the Agent schedules one additional fast observation one second after the first network counter reading.
A regular or realtime observation can supply that second reading. The additional sample is sent on the existing reporting schedule. Ordinary management reconnects retain the run's network baseline.
Settings persist in `node-telemetry-settings.json`; retired settings files are no longer read or written.

Every group has sequence and sampled_at. A run_id is a fresh UUID v4 per Agent
process. `(authenticated node, run_id, group, sequence)` is the deduplication key;
Each WSS submission (including a retry) uses one fresh ID matching
`^[A-Za-z0-9][A-Za-z0-9_.:-]{0,127}$` as both `message_id` and `payload.batch_id`.
After checking the envelope, size, authentication, activation and generation, the
Panel may reject without decoding the batch when rate credits or parser slots
are exhausted. It returns a fresh receipt message ID, with both `correlation_id`
and `payload.batch_id` set to the request ID, state rejected, both counts zero,
no daily acknowledgments and code `rate_limited` or `overloaded`. No sample or
watermark advances. Management stays connected. Decoded IDs must match before
any business write. The Agent checks both references against its current flight,
requeues unconfirmed samples and backs off without renewing the connection.

batch_id identifies only the submission. Sequence increases strictly within each
batch group; repeated or lower watermarks across batches count as duplicates.
Neither cached observations nor channel changes get a new sequence/timestamp.
The authenticated session owns the active run; superseded runs cannot register
again as new observations after their checkpoint expires.

All structure and context are validated before state changes. Unknown fields,
null numeric values, overflow, fractions in integer fields, wrong node, invalid
identity, unordered groups or invalid times reject the entire batch. Missing
optional measurements mean unknown, never zero. Schema checks are separate from
`TelemetryBatch.ValidateIdentity`, which checks only contextual admission.
The latter is not a substitute for full structural validation at P2 ingress.

Fast/full timestamps lie in `[received_at-(R+315s), received_at+300s]`; IP in
`[received_at-915s, received_at+300s]`. Cached IP keeps its own time; stale data
is not a new history observation. Traffic uses the configured monthly billing cycle and IANA timezone. The wire field
`month_start` now denotes the actual period start; `period_end` reports its next boundary. CPU and util are percentages;
bytes/rates are bytes and bytes/s; IOPS is operations/s; await is milliseconds.
Disk interval averages belong only to full.sampled_at's 30-second bucket.
TCP/UDP remain sockstat inuse.

### Host uptime

The Agent advertises `node.uptime.slow.v1` alongside `node.telemetry.v3`. The Panel echoes
`slow_uptime: true` in `node.telemetry.ready` only for a supported session. The Agent reads
the first Linux `/proc/uptime` value at scheduler startup and every 600 seconds in that mode.
Fast observations may omit both `uptime_seconds` and `uptime_unavailable`.

The public IP group carries an optional `uptime` object with the actual UTC `sampled_at`
and either numeric `seconds` or an `error` of `uptime_unavailable` or `unsupported_platform`.
Uptime uses the public IP time admission window and group sequence. Address lookups and
uptime report their own results. Replaying a cached group preserves both timestamps.
See the [slow uptime example](examples/node.metrics.v3.slow_uptime.json).

Either peer can lack the extension. In that case the base v3 fast contract applies,
and the Panel rejects the slow object. On downgrade, queued fast observations without
a reading report it as unavailable. The Panel stores a valid legacy reading at most
once per ten minutes of sample time. Newer slow observations can record a shorter
uptime after a host reboot. Failed observations preserve the previous asset value.
The Panel records slow uptime in history using the uptime object's `sampled_at`.

### Disk I/O summary (development contract revision 2026-11-03)

`full.disk_io` is one optional node-level object, not a device array. The Agent
retains per-device baselines locally but sends no device identities or cumulative
disk byte counters. Old array-shaped payloads are rejected; deploy matching Panel
and Agent builds together. No historical conversion or database upgrade is supplied.

Linux selects whole leaf block devices using `/sys/class/block`: exclude partitions,
devices with slaves (dm/md stacking), loop, ram, zram and optical sr devices. Virtual
VPS disks such as vda/vdb remain eligible, including idle disks. Missing topology or
malformed records are excluded and mark the remaining summary partial. No eligible
devices means disk_io_unavailable and an omitted summary. No valid interval yet
means an unknown summary with no numeric measurements.

For each full sample, valid read/write B/s and IOPS are summed independently.
Read/write/combined await use their corresponding completed-operation weights
(equivalent IOPS weights within the shared interval); zero operations have no await.
Utilization is the maximum device busy percentage, not total storage capacity usage.
Invalid fields are omitted, healthy idle rates remain zero, and a partial summary
is never represented as complete. The Panel takes temporal peaks only after this
node aggregation. History stores only six nullable peaks; counts, group timestamps
and quality flags remain live/aggregation concerns and are not persisted.
All disk history lives in metrics_history / metrics_history_old. The UI exposes only
one switchable summary chart, with gaps for unknown fields and partial-data labels.

Counters/revisions/sequences use integers in [0, 2^63-1], with positive identity
sequences. Go uint64 and JSON number parsing retain exact values. Web-facing DTOs
must render large integers as decimal strings rather than convert to JS Number.
The v3 transport is Agent/Panel, not directly consumed by browser clients.

## Bounds and acceptance

POST admission: 1 MiB encoded bytes. Agent sends batches targeting at most 64 KiB,
with 8 KiB reserved for envelope and daily traffic metadata. WSS: 64 KiB per entire envelope,
including metadata. At most 300 fast, 8 full, 2 IP observations per batch; at least
one group must be nonempty. At most 64 interfaces per observation. Disk IO and
capacity are node aggregates; filesystem details are not accepted. JSON nesting remains bounded at 16. Frames must be split by
actual encoded byte size, preserving observation IDs; no oversized observation
is partially admitted. Pending, in-flight, encoding and cached snapshots have
separate bounded ownership, to be verified in P4. A byte limit is not a promise
that a maximum-size device list always fits one WSS frame.

The existing 120 messages/minute per direction is shared by telemetry and control.
P4 reserves 30 messages/minute for control, leaving at most 90 telemetry messages;
metrics must defer/drop with diagnostics when the budget cannot fit split frames.
Task acknowledgements/results keep their existing reliable path.

Accepted receipt has no error_code and accepted_count + duplicate_count equals
the total group observations (not just fast). Rejected receipt has both counts
zero and a stable error_code. ACK means validated and accepted into bounded
memory, not SQLite durability. The Agent retains unconfirmed samples across
connection loss and transient errors. Receipt-confirmed frame prefixes are released;
unknown outcomes are retried with original run/group/sequence/timestamp, oldest
first within each group. Latest snapshots must never bypass a queued group watermark.
No disk sample journal is introduced; process restart loses unconfirmed samples.

The default local queue budget is 512 KiB encoded bytes and 512 observations,
including pending, in-flight and latest snapshots (shared bytes counted once).
A local bootstrap setting can select 1 MiB / 1024 observations; remote settings
cannot raise it. Pending observations expire after five minutes. Capacity pressure
evicts oldest pending samples; in-flight data is immutable. Oversized observations
are rejected locally. Limits/expiry/oversize evictions and retries are counted.
Five minutes is a retention ceiling, not a guaranteed outage coverage interval.
Existing sample-age admission, batch counts and HTTP/WSS pacing remain unchanged.
During ordinary HTTP and WSS reporting, the Agent sends only pending observations.
On reconnect it may attach the latest cached groups once, using their original
sequence and sample time. Cached IP expires after 900 seconds (refresh is 600s).
An accepted metric receipt still does not guarantee SQLite durability across a
Panel crash; daily traffic retains its separate durable acknowledgement contract.

### Replay compatibility (2026-11-15)

No wire fields or timestamp/count limits change. A replay-capable Agent can send
bounded retries to the preceding v3 Panel: its existing per-group watermarks
already deduplicate them. An older Panel's trend renderer may retain obsolete gap
markers until a refresh; deploy the Panel trend fix to repair live gaps. An older
Agent with the updated Panel remains accepted but still drops failed windows;
upgrading the Panel alone does not provide offline replay.

### Offline history replay

Agents advertising `node.telemetry.history.v1` can send independent `history`
batches after the Panel confirms `history_replay` in `node.telemetry.ready`.
A history batch contains at most 16 UTC five-minute buckets and uses the same
authenticated WSS envelope and receipt. Its ordinary sample arrays are empty.
Each finalized bucket carries the original first and last observation times,
quality flags, and per-metric count, minimum, maximum and mean.

An Agent can retain at most 144 buckets and approximately twelve hours of
summaries. A sample once selected for raw transmission is excluded from
compaction so a lost raw receipt cannot count it again. The Panel commits each
immutable bucket before acknowledging it and deduplicates retries across
restarts. Storage allows one immutable summary per node and five-minute start.
A retry must have the same Agent run ID and content. Historical chart queries
project the summary at its last observed
time. Live samples, alerts, monthly and daily traffic, and individual user
counters continue through their existing admission paths.

## Demand and errors

An enabled demand has exactly 90 seconds TTL; disabled has zero. Renewal every
30 seconds and last-subscriber grace 15 seconds are Panel responsibilities.
Lease duration uses monotonic time from acceptance. Revisions are scoped to
session_generation. Lower revisions and stale generations cannot change state.
An identical revision is idempotent: repeating it does not extend a lease;
renewal requires an increased revision. Same revision/different payload is a
conflict. Restart never restores a lease. A result is applied only after the
bounded in-flight POST transition completes; realtime then pauses new POST.

| Code/class | Action |
| --- | --- |
| invalid_batch | Retain bounded attempted samples until accepted or evicted/expired; transport protocol cooldown 120s |
| overloaded / authenticated 5xx | Shared rejection ladder |
| rate_limited / 429 | Honor Retry-After and R minimum attempt interval |
| session_expired | Serialized session refresh, 120s cooldown |
| session_invalid / identity_revoked / node_disabled | Block identity; no channel bypass |
| unsupported_protocol / missing POST route | Stop unsupported delivery; require a compatible Panel, never legacy fallback |
| stale_session / stale_demand / lease_expired | Reject control transition; never roll back current generation |
| TLS CA/hostname error | Stop origin requests; never bypass TLS |
| DNS/TCP/timeout | Retain unconfirmed samples; next POST no earlier than R from attempt start |

Refusal counts 1–2 use R, 3/4/5/6/7+ pause 2/3/5/7/10 minutes. Both channels
share count and one half-open probe. The next attempt is the latest of R,
protocol cooldown, Retry-After and the refusal deadline. Heartbeat success does
not reset metric rejection counts. A valid accepted metric receipt does.

## Verification and remaining gates

`check_protocol.py` validates the current protocol fixtures. `test_telemetry_contract.py`
covers schema boundaries and `go test ./protocol/v1` covers contextual checks,
lossless counters and capability isolation. These tests do not prove runtime
negotiation, TLS dual-transport behavior, persistence or UI integration. Those
remain P1–P6 work. No release/tag or compatibility claim for deployed binaries
is made by adding these contract definitions.

## Runtime semantic admission

Both peers validate the entire batch before using any observation. Schema-valid
payloads can still be rejected as `invalid_batch`: failure markers must agree
with absent values; RAM/Swap and load/socket tuples must be complete when known;
used plus available capacity cannot exceed total. Available capacity may exclude
reserved blocks. All three capacity counters must be present together or absent
with disk_unavailable. Aggregate counters must fit signed 64-bit storage.
OS text excludes controls.

The Agent probes and deduplicates local filesystems only to calculate disk_total,
disk_used and disk_available; mount points, formats and per-filesystem capacities
are neither reported nor stored by the Panel. Local probes remain bounded at 32
unique filesystems. This development contract removes the filesystems field
without backward compatibility; Panel and Agent must update together. No old
database conversion is provided.

Rate-bearing samples require a positive measured interval. Baseline, reset,
identity-changed and unknown observations carry no rates. Partial observations
may omit individual rates; disk await requires completed operations for its
corresponding direction. Monthly traffic uses the sample's UTC month start and
matching interface-filter revision; unknown traffic carries no counters. Public
addresses must be globally usable addresses of the stated family and unavailable
markers must match missing addresses. These checks are implemented by
`DecodeTelemetryBatch` after strict structural and contextual validation. They
do not grant session, capability, run or lease authorization.

P2 shared ingress implementation uses at most eight concurrent decoders, at most
1024 negotiated nodes, and a per-node shared HTTP/WSS token bucket of 16 attempts
per second (burst 32) and 1 MiB per second (burst 2 MiB). Invalid attempts consume
budget too. Rate rejection maps to `rate_limited`; adapters must emit HTTP 429
with Retry-After. These are admission ceilings, not requested sampling rates.
The first fully validated batch binds the session's run; reconnecting with the
same credential preserves this run and budget. A new credential requires renewed
negotiation. Transport adapters still must enforce the WSS *envelope* size and
re-authenticate credentials before calling ingress.

Known expired sessions now remain stored until the same node replaces its
session or deletes/revokes its identity. This preserves safe expiration
classification while other nodes authenticate; session creation still replaces
all sessions belonging to that node. Unknown/deleted tokens never qualify for
expiry refresh. Revoked/disabled status takes precedence over expiration and all
classifications remain unauthorized to existing callers.

The POST adapter requires exactly one Bearer Authorization value, rejects Origin,
Cookie and query parameters, and accepts only uncompressed `application/json`
without media-type parameters. It limits concurrent body reads to eight and
reauthenticates after the bounded body read. Successful receipts return HTTP 200;
known batch rejection receipts use 400/409/429/503. Rejections before a safe batch
ID is decoded use the ordinary API error object instead. 429 and overload 503
include `Retry-After: 1`. Session expiration returns 401 `session_expired`;
missing/deleted sessions return 401 `session_invalid`. Admission never changes
management online status. TLS integration tests exercise the POST adapter with
an explicitly activated negotiation; this does not prove the pending real WSS
ready exchange or Agent dual-channel scheduler.

The Gateway now implements the ready/settings-result exchange behind an explicit
startup-only ConfigureTelemetry gate. Ready follows hello_ack; no fields
are added to the hello message. A correlated applied result activates shared
ingress. Pending settings time out after 30 seconds. Settings updates and metric
receipts use the existing single writer; metric receipt correlation refers to
the upload envelope message ID. V3 settings use independent SQLite storage and
revision space. Revoke/reset/delete cleanup fences delayed settings activation.
Production enables v3 by default. Full Linux/NAT long-duration acceptance remains a separate requirement.

Web management can GET/PUT `/api/v1/nodes/{id}/telemetry-settings` and GET its
`/status` subresource. GET requires viewer; PUT requires admin and the existing
Origin/CSRF protection. Requests reject query parameters and follow strict v3
settings Schema validation, including duplicate/unknown keys and missing/null
fields. PUT checks the expected revision and returns the next desired revision;
this is not proof of Agent application. Status remains pending until a matching
result arrives. These settings can be prepared before upgrading an Agent, and
saving them does not notify or disconnect management-only connections.

## 节点日志等级（开发协议更新）

`TelemetrySettings.log_level` 可选值为 `debug/info/warn/error`，省略默认 `warn`。
随现有 ready/settings 消息及 revision 下发，Agent 耐久写入成功后即时切换并回执，重启恢复。
Panel 节点设置提供等级选择，与监控周期共用保存、审计、冲突检查和确认状态。
本次按测试开发环境直接更新 Schema 和 0010 表定义，不提供旧节点兼容或数据库迁移；
使用本次完整 Schema 的新建测试数据库，既有数据库不会自动增加该列。需同时更新 Panel 和 Agent。

## Traffic configuration and calibration (development contract)

`node.traffic.v1` gates remote traffic configuration and `traffic.calibrate` tasks.
`TelemetrySettings.traffic` contains `interfaces` (comma-separated exact names; empty
uses system defaults), `reset_day` (1–31), `reset_hour` (0–23), `reset_minute` (0–59),
`timezone` (IANA), `billing_mode` (`both` default, `outbound`, `inbound`) and
`quota_bytes` (decimal string, zero means unset). Missing configuration defaults to
UTC day 1 at 00:00, both directions and no quota. Explicit names override the
default selection; missing interfaces reject settings instead of selecting all.

Short months clamp the day to the last calendar day. Starting with the first
observation after a schedule change or restart, both boundaries come from the
applied schedule in its IANA zone. The interval includes its start and excludes
its end. A previous UTC reset or a shortened transition period cannot override
either boundary. The Panel uses the actual reported instants, including those
from older Agents, for display and calibration.

Moving the start earlier retains measured totals. Moving it later excludes an
old aggregate that may include usage before the new start. The Agent counts
the latest delta only if both readings are in the period. It marks missing
boundary coverage with `boundary_estimated` and never interpolates bytes.
The scheduler requests a fast sample when the schedule changes and at each
reset, including resets outside local midnight. Until a new sample arrives,
the Panel withholds cached totals from a different schedule or interface set.
Changing network selection rebaselines counters without clearing accumulated
period usage. A change of period start invalidates old calibration targets.

`POST /api/v1/nodes/{id}/traffic-calibrations` requires admin and CSRF, persists a
node-scoped idempotency key plus `TrafficCalibration`, and returns 202 with a task.
The task carries period_start and exact decimal RX/TX targets. Agent journals
intent before mutation and persists targets plus an idempotency receipt with its
ledger; retries only finish durability, never reset new increments. Period
mismatch/unknown state cannot succeed. At most 64 distinct calibrations per
period are retained. Result correlation includes node, task, attempt and exact
target; the terminal receipt also includes `traffic_before` with the pre-calibration
RX/TX totals for audit. ACK is not success. Quotas only affect display, never network service.

Development-only change: use matching Panel/Agent builds and a fresh development
Panel database. There is no old-history conversion or production migration.
History REST now returns `{avg}` and `{max}` objects without sample counts and
uses `traffic_period_start`. It retains only bucket-level `last_sample_at`.

## TCP 线路质量扩展（2026-11-12）

Envelope 与 Telemetry v3 保持不变。Agent 额外声明 `node.tcp_probe.v2`，Panel 只对声明该能力的 Agent 在 `node.telemetry.ready` 中发送可选 `tcp_probe: true`。缺省为不支持；旧 Agent 不收到新字段，新 Agent 对未确认的 Panel 不探测、不发送扩展。重连时重新协商，发送端剥离缓存中未协商的扩展；HTTP/WSS 共用的接收绑定拒绝未协商探测数据。

`TelemetryFull.tcp_probes` 为可选批次对象 `{sampled_at, targets:[{target, loss, ping}]}`，最多 30 个目标。每 20 秒独立探测一轮，每个目标每轮最多探测一次，不重试。各目标保留最近 120 秒、最多 6 个样本。ping 为成功连接耗时中位数（ms，偶数样本取中间两项平均），loss 为失败数 × 100 / 总数的整数商。DNS 失败或仅返回未指定（`0.0.0.0`、`::`）/多播地址时计失败。解析到回环、内网、CGNAT 等单播受限地址时正常探测并上报实测延迟与丢包率。DNS 不计入 RTT。全失败为 ping=-1、loss=100，无样本不上报，取消不计失败。每轮结束时仅发布本轮取得有效样本的目标，共用 UTC sampled_at。重复上报不改变此时间，复用 full 序号、去重和发送链路。Panel 按节点和 UTC 分钟保存最新一轮快照，每行包含最多 30 个目标。目标地址变化重建对应历史，改名和重排保留。窗口满 120 秒过期。仅协商 v2 时启用，不将旧 v1 数组解释为新结构。

### 全局与节点目标设置（2026-11-12）

支持 `node.tcp_probe.settings.v2` 的 Agent 接受 `TelemetrySettings.tcp_probe`（`targets`、`use_global` 与可选 `names`）。Panel 解析全局继承后下发实际目标，`use_global` 只表达配置来源。全局预置电信、联通和移动三项目标，节点默认继承。节点独立设置空列表可关闭探测。全局目标变化在同一事务中仅递增继承节点的监控版本、清除旧回执并发布设置变更。恢复继承使用保存时的最新全局目标，旧版本写入返回冲突。

Panel 按节点将继承或独立的目标转换为所选方式，默认使用 ICMP。支持托管探测但未声明 `node.icmp_probe.v1` 的 Agent 只接收 TCP 目标。若所有目标都是 ICMP，下发空列表。只要过滤了目标，即使 Agent 确认已应用该子集，Panel 仍将该版本记录为 `failed`，错误码为 `invalid_settings`。正常遥测继续运行。

扩展上限通过 `node.tcp_probe.expanded.v1` 协商。配置超过 3 项时，旧版支持托管探测的 Agent 继续接收前 3 项，Panel 将该修订记录为未完整应用。升级 Agent 后重新下发完整目标。

节点设置与全局设置均仅允许管理员写入，最多 30 个 `host:port` 或 `icmp:host`。两端共用目标校验，允许域名及单播 IP（含回环、内网等受限地址），仅过滤未指定地址（`0.0.0.0`、`::`）与多播地址；Agent 在 DNS 解析后按同一规则跳过未指定与多播地址并对首个可用地址执行探测。目标变化经现有持久化、版本与应用回执生效，无需重启；周期固定为 20 秒、窗口固定为 120 秒，本地超时配置继续生效（默认 1000 毫秒）。只改变其它监控设置不会清空 TCP 窗口。

旧 Agent 不收到新字段。若存在非空面板目标，Panel 将配置状态记为失败而保留原监控链路，升级 Agent 后重新协商即可应用。旧 Panel 未下发字段时，新 Agent 继续使用本地 bootstrap 目标。新 Panel 显式下发空继承列表时关闭本地目标。指定单引擎的 Agent 在继承模式下继续使用本地目标。新建节点自动继承全局设置。

名称与目标在界面中分列填写，`names` 按 `targets` 顺序对应，每项最多 64 字符；省略或空名称时显示地址。全局名称保存于 `system_settings.tcp_probe_names`，节点独立名称随 `tcp_probe_json` 保存；名称变化与目标变化使用相同的版本及继承规则。Panel 与 Agent 需配套使用 `node.tcp_probe.settings.v2`，旧能力不会收到新配置。名称仅用于展示，改名不改变 Agent 的探测时间参数和窗口。

Agent 在内存中保存探测原始窗口，重启后重新积累。Panel 保存最新 full 内存快照，并将每节点、UTC 分钟内最新的探测批次写入独立周表。历史查询支持最近 7 天，Panel 重启和浏览器刷新后可读取已提交历史。探测与上报周期独立，HTTP 上报间隔改变不影响每 20 秒一轮的探测。上报复用最新完成的批次及原始时间。

### 实际探测目标来源

同时支持 `node.tcp_probe.v2`、`node.tcp_probe.settings.v2` 和 `node.tcp_probe.status.v1` 时，Panel 在 `node.telemetry.ready` 中启用 `probe_status: true`。Agent 在 `applied` 配置回执中附带 `probe_status` 对象。未协商或应用失败时省略该对象。

- `source` 为 `global`（继承 Panel 全局目标）、`node`（节点独立目标）或 `local`（单引擎继承时保留本地目标）。
- `count` 为生效的目标数，范围 0 至 30。回执只传来源和数量，不附本地地址列表。实际探测记录仍按原采样协议上报。
- Panel 仅在当前会话和对应配置生效后展示该回执，连接更换后重新协商。节点详情的 `telemetry.last_probe` 来自最近一次含目标记录的有效采样，保留采样时间、记录数、失败数和过期标记。收到配置回执本身不会生成探测记录。

### 探测并发上限

Agent 在 `system.hello` 中同时声明 `node.tcp_probe.settings.v2` 和 `node.tcp_probe.concurrency.v1` 后，Panel 可在 `node.telemetry.ready` 的 `settings.tcp_probe` 和后续 `node.settings.v3` 的 `tcp_probe` 中下发以下字段。

| 字段 | 适用模式 | 省略时的上限 |
| --- | --- | --- |
| `concurrency` | 普通模式 | 8 |
| `low_resource_concurrency` | 仅探测或指定单引擎的低资源模式 | 2 |

两项分别接受 1 至 30 的整数，TCP 和 ICMP 共用每个节点的上限。Panel 对每项单独省略默认值，显式发送 0 无效。并发上限由全局配置决定，独立设置目标的节点也会收到更新。仅修改并发时，Agent 保留已有目标的探测窗口。

未声明并发能力的 Agent 继续按自身行为探测。Panel 省略两个字段，若存在自定义上限则将该修订记为未完整应用，保留正常遥测。每次连接重新协商。Panel 在发送前记录目标子集及是否下发自定义并发，升级或降级导致同一修订的下发内容变化时先递增修订并清除旧回执。下发内容不变的重连沿用原修订。

## 日流量扩展 node.traffic.daily.v1

双方协商 `node.traffic.daily.v1`，Panel 在 `TelemetryReady.daily_traffic` 返回 true 后，Agent 才可在 `TelemetryBatch.daily_traffic` 上报日记录。每批最多 16 条，不计入 fast/full/public_ip 的 accepted_count。记录含 UTC RFC3339 day_start/day_end/sampled_at、十进制字符串 rx_bytes/tx_bytes、持久化递增 revision、整数 quality 位标记（1 采样不完整、4 网卡口径变化、8 历史缺口）。质量位 2 保留用于读取旧 Agent 记录，当前 Agent 不再生成。Agent 在日界线触发一次强制采样，日增量按实际采样所属区间归账。每个节点的日区间不得重叠，长度最多 26 小时；sampled_at 在实际采样所属区间内。补报日结束时刻可回溯 366 天，不受普通 fast 采样新鲜度窗口限制。

`TelemetryReceipt.daily_traffic_acks` 为 `{day_start, revision}` 数组，仅在日记录事务提交后返回，并与本批日记录逐项对应；普通指标回执继续仅表示内存接收。Agent 只能用匹配发送记录的确认清理已结束待报日，当前日始终保留。重复/旧版本幂等确认，同一注册代次内，同版本不同内容、新版本计数或采样时间回退及重叠区间返回 invalid_batch；存储失败返回 overloaded，不返回日确认。丢失回执可重报累计快照，禁止将快照相加。协议示例见 `examples/node.metrics.daily.json`。

Panel 按注册代次隔离日账本：重新注册后，新 Agent 的日累计及 revision 独立于旧身份。旧记录保留，读取重叠日期时取最新注册代次，不相加累计快照。该归属由 Panel 已认证的节点注册状态确定，不接受客户端指定注册代次；wire 字段与能力版本不变。

### 日流量对账 node.traffic.daily.reconcile.v1

Agent 同时声明两项日流量能力，且 Panel 在 `node.telemetry.ready` 启用 `daily_traffic` 和 `daily_traffic_reconcile` 时，使用逐日对账。未协商时沿用上述 v1 回执。每条结果的 `day_start` 和 `revision` 始终匹配本帧上报的记录。普通采样仍按原有序号去重和计数。

- 同一节点、注册代次及计费区间内，任一方向回退时，Panel 分别取 RX 和 TX 的较大值，保留最新采样时间和已有质量位，在日记录事务提交后用 `daily_traffic_acks[].correction` 返回完整的已存日记录。重传同一快照可再次取得校准结果。
- 对区间重叠等无法校准的业务冲突，以该项的 `conflict` 返回原因，该日留待重报。确认冲突后，积压的历史日可按顺序轮换，保留最新一日，回执丢失时仍重放原快照。其他正常日及普通采样继续接收。数据库事务失败时整组日记录仍可重试，未提交时不发持久回执。
- Agent 将最多 16 条待确认的日记录与网卡基线一起写入检查点，丢失回执或重启后重发原快照。收到校准后立即原子保存日账本、网卡基线和下一份待报记录。发送后观测到、且晚于校准基准的增量继续计入对应日。Panel 已覆盖本地采样区间的一部分时，以已知累计下限恢复并标记 `partial`。对已结束且没有新增量的旧日，Agent 把最终累计和待报队列的移除一起落盘。若发送后跨午夜又产生增量，继续上报该日的新版本。

### Linux resource scope

A Linux Agent can advertise `node.resources.v1`. A supporting Panel enables `resources` in `node.telemetry.ready`. The full group may then include `resources.agent_rss_bytes` and the independent cgroup v2 budgets `memory` (bytes) and `pids` (kernel tasks, including threads). Each budget samples `current` at the same visible cgroup as its lowest finite `max`. When all visible levels are unlimited, it reports the local current value and omits `max`. Unavailable controllers or unreadable limits omit the budget. Private cgroup namespaces can hide outer limits.

`scope` is `node` for a group shared with PID 1 of the visible PID namespace, `service` for an Agent systemd service group, and `group` for other subgroups. `node_memory` and `node_pids` retain a wider finite node quota when a subgroup has a tighter limit. The fast RAM series retains the system view from procfs. On reconnect to a peer without the extension, the Agent strips resource data from replayed full samples.

## 个人订阅用量

Linux Agent 声明 `engine.user.xray.v1`，Panel 在本次 `node.telemetry.ready` 返回 `user_traffic=true` 后，完整样本可携带 `user_traffic`。每个条目包含 `engine_id`、`service_id`、`grant_id`、凭据 `version`、计数代次 `generation` 和用户的累计 `uplink`、`downlink` 字节。每个完整样本最多 96 条，已撤销版本与新版本可并存。计量续页使用 `user_traffic_only=true`，共享完整组的递增序号并保留计数快照的采样时间。计量页只携带用户计数，Panel 为它推进接收水位并提交额度数据，主机快照和历史采样仍按原周期更新。采集失败时省略对应读数。Panel 在 WebSocket 和 HTTP 两种上报路径均检查协商状态，用户级读数只进入私有额度仓储。

Linux Agent 也可通过 `engine.user.singbox.v1` 协商 `user_traffic`。sing-box 条目使用 `version` 表示授权意图版本，并同时携带 `credential_version` 与 `engine_revision`。Panel 按授权和计数代次提交累计读数，计数器重建造成的缺测区间记为未知。撤销和轮换后的冻结尾量通过 `engine.singbox.users` 的 `collect` 读取，用量事务提交后再用 `settle` 确认。
