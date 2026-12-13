# Viorka Web Console

React + TypeScript + Vite，使用 pnpm 管理依赖和 Arc 基础组件。

- `pnpm install --frozen-lockfile`
- `pnpm run dev`：默认仅监听本机，`/api` 代理到 `127.0.0.1:8080`。
- `pnpm run typecheck` 和 `pnpm run build`：类型检查和生产构建。

开发服务器默认使用 `@vitejs/plugin-basic-ssl` 自动生成自签名 HTTPS 证书，浏览器首次访问可能提示证书不受信任。需要自定义证书时，在 `.env` 中同时设置 `VITE_TLS_CERTIFICATE` 和 `VITE_TLS_PRIVATE_KEY`（相对路径以 `web/` 为基准），此时不启用自动证书插件。只配置其中一项或证书文件无法读取时，启动会报错。

登录页采用居中双栏卡片，左侧为随主题色变化的品牌区，右侧使用用户名和密码登录；小屏改为上下排列。登录页与面板共用主题，首次访问跟随系统，手动切换后使用本地保存的选择。
请求实际 `/api/v1/auth/login`，由服务端设置 HttpOnly 会话 Cookie；CSRF token 仅保存在内存，退出时通过 `X-CSRF-Token` 发送。凭证不会写入浏览器存储。
登录成功跳转至受保护的面板总览布局；各菜单的接入情况见下文。未提供第三方登录、注册和找回密码入口。
后端的允许 Origin 必须与浏览器访问地址一致，配置方式见 [开发指南](../docs/GETTING_STARTED.md)。

## 路由与会话

使用 React Router，`/login` 为登录页，`/` 为公开状态页，`/overview` 为受保护的面板总览，共享布局下的所有页面沿用会话 loader，未知路径展示 404 插画与返回总览入口。路由 loader 通过 `GET /api/v1/auth/session` 恢复 Cookie 会话，401 跳转登录；网络错误或 5xx 显示可重试错误，不当作退出登录。已登录用户访问登录页会返回 `/overview`。登录、退出成功均使用 replace 导航。

控制台路由在 `src/router/panel-routes.tsx` 声明。导航悬停 100ms、键盘聚焦或指针按下时，`preload.ts` 只调用匹配的布局和页面组件导入函数。代理、运维、订阅入口按角色匹配默认子页。登录后空闲时只补充总览和节点列表。预加载最多并发 2 个模块、排队 4 个，离线、页面隐藏、浏览器报告省流量或 3G 及以下网络时跳过。预加载不调用 loader 或业务 API，也不挂载隐藏页面。

列表入口使用 `useOpenListItem` 或给原生路由链接传入 `useListItemState`，详情切换标签和对象时保留 `listReturn`。节点历史状态只携带来源路径、查询串和历史键。`src/router/scroll.ts` 在路由提交前记录滚动位置，每个登录会话至多保留 64 条，桌面使用 `#panel-content`，移动端使用 `window`。显式返回使用来源键，浏览器前进和后退使用目标条目自己的键。

节点页使用登录布局内的 `NodeSnapshotsProvider`。按用户、角色和会话到期时间隔离，退出或卸载时清除。仅保存一份完整节点列表（60 秒，超过 2048 个节点时跳过缓存）和最多 32 份节点基础资料（30 秒）。字段按白名单复制，列表只附带指标摘要，详情不缓存监控历史、引擎配置或凭据。快照只用于页面初始显示，命中后仍先订阅再读取。实时补丁不会延长列表有效期，较早的采样不能覆盖新值。节点、分类、权限等相关写入成功后，HTTP 和 WS 共用 `onApiWrite` 按路径失效，过期请求不能回填。重连或权限变更触发新的 `ready` 时清除旧快照，活动页面重新校准。通用的有界内存容器见 `src/hooks/snapshot-cache.ts`。

桌面侧栏使用 92px 图标窄栏，移动端使用底部悬浮 `GlassDock`（4 个主要入口 +「更多」）配合底部 Arc `Drawer` 承接管理导航、主题色调色板与账户操作，支持遮罩关闭、Escape 和焦点返回；主要分组为总览、节点、代理、订阅（拓扑与中转导航隐藏），管理分组为运维、用户与角色、通知与告警（仅管理员）、系统设置。Header 左侧显示当前菜单名称，内容区不重复展示页面大标题。节点详情通过通用 `<Teleport to="#panel-header">` 将页面内的节点切换器挂载到 Layout 的 Header 容器，仅传递下拉选择器。Header 根据路由的 `headerBreadcrumb` 标记展示父菜单链接与分隔符，标题复用侧栏菜单名称；详情页负责节点读取与切换，离开页面时插槽内容自动移除。切换节点保留当前详情标签，节点列表在打开浮层时读取。完整视觉与布局规范见 [设计规范](../docs/DESIGN.md)。

| 菜单       | 标签     | 路径                      | 页面目录（`src/views/`） |
| ---------- | -------- | ------------------------- | ------------------------ |
| 总览       | 无       | `/`                       | `home/`                  |
| 节点       | 无       | `/nodes`                  | `nodes/`                 |
| 代理       | 服务列表 | `/proxy/services`         | `proxy-services/`        |
| 代理       | 协议配置 | `/proxy/protocol-presets` | `protocol-presets/`      |
| 代理       | 出口配置 | `/proxy/outbounds`        | `outbound-configs/`      |
| 订阅       | 无       | `/subscriptions`          | `subscriptions/`         |
| 运维       | 任务中心 | `/operations/tasks`       | `tasks/`                 |
| 运维       | 审计日志 | `/operations/audit-logs`  | `audit-logs/`            |
| 用户与角色 | 无       | `/users`                  | `users/`                 |
| 系统设置   | 无       | `/settings`               | `settings/`              |

订阅页使用真实订阅、服务及应用规则接口，管理订阅链接并展示最近拉取，支持模板影响预览、版本回退及备份后的只读核对；导出范围、权限、客户端兼容性和各格式的导入方式见 [客户端订阅](../docs/SUBSCRIPTIONS.md)。

代理与运维使用 Arc Tabs 切换嵌套子路由，默认进入服务列表和任务中心，标签选中状态由 URL 决定。协议新建与编辑路径分别为 `/proxy/protocol-presets/new` 和 `/proxy/protocol-presets/:presetId/edit`。

代理服务页通过 `GET /api/v1/proxy/services` 读取服务及其关联中转。浏览器管理连接使用同一处理器的 `listProxyServices` 操作。默认每页 50 条，按引擎 ID、服务 ID 排序，`total` 统计授权范围内符合当前筛选条件的服务数。服务、节点、协议及入口名称在已授权服务范围内搜索，状态计数覆盖所有可见服务。`selected` 可随首屏请求读取不在当前页的服务详情。托管 Realm 规则按草稿指向的落地服务归组，独立转发单列。连接凭证在点击「连接」时单独读取。

每个目录以默认导出的 `index.tsx` 作为页面入口；新增页面目前只说明尚未接入的功能。会话与退出登录由 `src/layouts/AuthenticatedLayout.tsx` 统一管理，侧栏选中状态随路由变化。

生产静态服务器必须为非 API 的前端路径配置 SPA 回退到 `index.html`，保证直接打开和刷新 `/login` 及所有控制台路径可用；`/api/*` 必须继续交给 Go 服务，不能回退成 HTML。

验证路由与认证请求：`pnpm test`（使用模拟 HTTP 响应验证跳转、会话恢复与失败语义，不替代真实后端联调）。

## 通用 API 请求

所有普通 JSON REST 请求通过 `src/api/client.ts` 的 `apiRequest`，业务路径与 DTO 放在 `src/api/<module>.ts` 中。

底层选择 Ky（基于 Fetch），复用其 JSON、超时、取消和 HTTP 错误处理，避免重复实现底层请求生命周期。当前没有需要 Axios 的特殊适配场景；TanStack Query 属于缓存与服务端状态管理层，等列表缓存、失效刷新等需求明确后再引入。

```ts
import { apiRequest } from '@/api/client';

const result = await apiRequest<NodeList>('/nodes', {
  query: { pageIndex: 1, pageSize: 20 },
  signal, // 传入 React Router loader 的 request.signal
});

await apiRequest('/auth/logout', {
  method: 'POST',
  csrfToken: session.csrf_token,
  responseType: 'void', // 204 等无数据响应，不尝试解析 JSON
});
```

- 固定请求当前站点的 `/api/v1`；传入规范的 API 相对路径，例如 `/auth/session`。查询参数使用 `query` 自动编码，不拼接 URL。禁止外部 URL 和重定向。
- 默认携带同源 Cookie；写操作通过 `csrfToken` 显式传入当前会话令牌，不使用全局可变令牌或浏览器持久化存储。登录接口本身不需要 CSRF。
- `json` 自动序列化并设置 Content-Type；`headers` 接受标准 HeadersInit；默认 12 秒超时，可用 `timeoutMs` 调整。超时覆盖响应体读取；调用者取消保留原始 abort reason。
- `ApiError` 区分 `http/network/timeout/invalid-response`，HTTP 错误保留 `status/code` 和后端安全 `message`。若响应提供 `X-Request-ID` 或 `Retry-After`，分别保存至 `requestId/retryAfter`。当前后端尚未统一输出 request ID。
- 不自动重试、不跳转页面、不弹 Toast；任务等有副作用操作由业务层决定恢复策略，401 由会话/路由层处理。
- 泛型只提供编译期类型，不等于运行时校验；认证模块单独校验关键 Session 字段。需要严格验证的其它 DTO 应在业务 API 层校验。
- 此方法只覆盖 JSON REST 和无数据响应；SSE、文件下载及流式传输需要各自的生命周期策略，不套用普通请求超时。

## 目录与命名规范

```text
src/
├── api/                  # Ky 通用请求、各业务 API、模块 DTO 和请求测试
├── assets/styles/        # Tailwind 入口、共享主题与字体
├── components/arc/       # Arc 导入组件，保留官方文件结构与 CSS Modules
├── layouts/              # 多页面共用的展示布局
├── router/               # 路由配置、会话 loader、加载/错误反馈及路由测试
├── utils/                # 无业务状态的纯工具，如 cn
├── views/
│   ├── home/index.tsx    # 真实总览统计及前 5 个节点
│   └── login/index.tsx   # 登录页
├── App.tsx               # 根 Provider 装配
└── main.tsx              # 挂载与全局样式导入
```

- 页面文件夹使用 kebab-case，默认从 `index.tsx` 导出页面，例如 `import LoginPage from '@/views/login'`。组件文件用 PascalCase，普通业务模块用 kebab-case。
- 页面就近管理局部状态；具有独立职责的局部展示模块放到该页面的 `components/`，复杂交互按职责提取为页面 Hook。不要按行数机械拆分，目录嵌套通常控制在 3–4 层。
- 多页面复用的组件才上提到 `components/`；共享布局放 `layouts/`。所有自写页面、布局和业务组件使用 Tailwind，Arc 原有 CSS Modules 保留。
- `api/` 不依赖页面或路由；`router/` 编排 loader 与页面；布局只接收展示内容。测试与被测试模块就近放置。
- DTO 优先与模块 API 放在一起；跨领域共用类型出现后再建 `types/`。可复用 Hook 出现后再建 `hooks/`，不预建空目录。
- `public/image/` 保留现有固定 URL 资源；需要打包导入的图片再放到 `assets/`。Arc 安装配置的样式入口和 utils 别名已同步。

### 状态管理与 Zustand

当前不引入 Zustand，也不创建空 `store/` 或 `context/`：表单输入、提交状态和错误由页面管理，会话由 React Router loader 从服务端读取，不维护第二份全局会话副本。

出现跨页面共享且独立于服务端的客户端状态（例如布局偏好、多页面工作草稿）时，再评估 Zustand，并按业务职责组织 `store/<domain>.ts`。服务端列表缓存、查询去重与失效刷新优先评估 TanStack Query。密码、会话凭证与 CSRF Token 不使用持久化 store。

## 面板布局

`PanelLayout` 提供侧栏、顶栏和单层内容容器，无 macOS 彩色窗口圆点。桌面使用 92px（`lg:w-23`）图标侧栏，用户头像位于侧栏底部，点击 Arc UserMenu 查看身份、修改密码和退出登录；移动端使用底部悬浮 `GlassDock` 与「更多」底部抽屉导航，Escape 收起并返回焦点。支持深浅色切换及真实会话退出；明暗模式保存在 localStorage 的 `viorka.theme`，主题色保存在 `viorka.palette`，在页面首次绘制前恢复，登录、退出及刷新均保留，不存储会话或凭证。完整视觉令牌、布局与交互契约见 [设计规范](../docs/DESIGN.md)。

基础交互复用 Arc Button，内容空态使用官方 EmptyState。登录页和控制台顶栏的调色板按钮可选择翠脉新生（默认）、钴蓝智控、鸢尾星云或北欧岩灰。明暗切换使用官方 ThemeSwitch，保留太阳/月亮动画，并通过 View Transitions 从按钮位置圆形展开新主题；减少动态效果或浏览器不支持时直接切换。侧栏由免费 primitives 组合，未复制 Pro block。总览已接入 `/api/v1/overview` 和 `/api/v1/overview/traffic`，展示真实节点、授权范围内的代理服务、任务统计及最多 10 条关注事项。底部复用节点列表，按节点 ID 顺序读取前 5 条，不提供分页或查看更多。流量范围为今日、近 7 天、近 30 天，按浏览器时区中日记录起始日期归组，不拆分跨日累计；总量与图表使用同一批已落库记录，字节数使用十进制字符串。缺报、历史补报缺口、结束时未结清的日记录，以及超过 5 分钟未更新的当前日记录会标记为不完整；全网流量折线图按 1024 进位显示字节单位，无采样日期保留断线。区间总量在尚无记录时显示未知。节点统计覆盖所有节点，流量统计覆盖当前在线和离线的已注册节点。任务成功率沿用任务中心近 24 小时口径，无已完成任务时显示未知。

按钮外观统一由 `theme.css` 的 `--button-*` token 定义：主按钮随当前主题色变化，次按钮使用主题抬升表面与细边框。Arc Button 保留加载、禁用与键盘行为；未开放操作继续禁用。

侧栏菜单使用 Arc Tooltip，在悬浮或键盘聚焦时于右侧显示名称。未开放菜单项保持 `aria-disabled` 且没有操作处理器，允许聚焦以读取提示；移动端导航保留可见名称。

## 列表分页

列表请求统一传 `pageIndex`（从 1 起）和 `pageSize`，返回 `items` 和当前权限及服务端筛选条件下的 `total`。超过末页返回空数组和实际总数。前端共享分页控件显示总条数、页码和每页条数。切换每页条数回到首页。

节点清单按每批 100 条取齐可见节点及指标摘要，再统一排序、筛选和分页，默认每页显示 50 条。节点选择器的请求批量仍为 50 条。

## 任务中心

`/operations/tasks` 已接入全局任务列表、近 24 小时统计与任务详情，支持状态筛选、页码分页、自动刷新、复制幂等键和失败后重新提交只读检查。数据来自 Panel API，不使用原型的静态统计或模拟日志。接口口径、权限与能力边界见 [任务中心说明](../docs/TASK_CENTER.md)。

## 通知中心

顶部通知采用官方 Arc `notification-center`，支持全部/未读筛选、单条标记已读或未读、全部标记已读和刷新。已读状态由服务端按用户持久化；全部标记将当前列表的未读 ID 一次提交，服务端在一个事务内批量写入，成功后统一更新界面；失败时整批不变，新到通知保持未读。首次加载未知状态不冒充空列表，请求失败保留内容并使用全局 Toast；没有接入删除接口，因此不展示移除/清除动作。

官方源码保留在 `src/components/arc/notification-center`，本地适配包括中文、受控实时数据、等待异步保存结果、加载/刷新入口、Radix Trigger 的 asChild 兼容。实时更新关闭时仍在挂载及打开通知时读取状态。


### 节点实时更新

节点详情概览采用四项资源指标与双栏布局：CPU、内存使用 Arc Sparkline，趋势请求 `range=10m&period_seconds=60`，直接使用服务端返回的最近 10 个已结束分钟均值；收到新一分钟的实时采样时刷新历史。使用组件自带平滑曲线，隐藏标签，悬浮、触摸与键盘选点时在右上角显示对应值和时间；文件系统显示占用，当月流量沿用 Agent 已应用的计费方向、额度及月度重置周期。四项资源主数值使用 Arc AnimatedCounter；断联或采样过期时保留最近一次采样，并显示最近采样时间，缺失数值默认显示 0。概览复用 `live` 指标订阅和最近 10 分钟历史接口，不新增实时连接；网络趋势复用指标页的 Arc LineChart，两处实时网络图均直接消费 WS `metric_trends.network`，按点等距排列并显示各点的真实时间。后端维护最多 120 点的窗口，首帧包含已结束的 30 秒历史峰值和当前桶内已收到的实时采样，后续只推送新增点和移除 ID；前端按帧更新窗口。TCP 线路质量复用现有色块组件，固定最近 1 小时，每格 3 分钟，保留键盘与触摸查询；完整时间范围和折线视图仍在指标页。引擎摘要读取真实引擎列表及服务数量，缺失、过期和权限不足分别显示对应状态。

登录布局挂载一个 `RealtimeProvider`，通过 `/api/v1/ws` 订阅业务事件和节点指标。节点列表与详情合并节点事件，任务和历史在相关事件后查询。`realtime_updates` 控制控制台实时订阅。公开状态页使用 `/api/v1/status/events`。

指标默认显示最近 10 分钟的实时窗口，支持暂停和恢复显示。资源图表由服务端独立保留最多 120 点；历史范围支持 1 小时/6 小时/24 小时/2 天/7 天，快速组分别按 30/180/720/1440/5040 秒聚合，完整组最小 180 秒。指标页实时图从首个有采样的历史桶或首个实时点开始绘制，按点等距排列，保留之后的采样缺口和各点的真实时间。连接失败保留数据，首次读取失败保持未知；关闭实时更新时不隐式启用轮询。

## 审计操作文案

`GET /api/v1/audit-logs` 保留 `action` 操作标识，并返回必填的 `action_label` 中文文案。列表、详情、复制和导出统一使用后端文案，前端不维护翻译表。未知操作显示“未知操作”，原始标识仍保留在接口与数据库中。引擎及流量任务文案明确表示提交，不代表执行成功。

审计列表和详情抽屉在来源 IP 下方展示国旗和近似归属地。接口读取记录时按已保存的 `source_ip` 解析 `source_location`，与登录会话共用本地 GeoIP 库。内网地址和未知地区仅显示文字，来源 IP 缺失时显示“未记录”。

## 弹框布局

弹框统一使用 `src/components/arc/dialog/dialog.tsx` 的 `DialogContent`：`title` / `description` 放在固定头部，`children` 是唯一滚动区域，弹框级操作通过 `footer` 传入。footer 统一负责右对齐、12px 间距和窄屏换行，调用方直接传按钮或 Fragment，不再添加操作行布局和分隔线。只有确认操作时可以省略 `children`；记录内的复制等局部操作保留在对应内容旁。

表单位于 body 时，用 React `useId()` 生成表单 ID，设置 `<form id={formId}>`，并给 footer 提交按钮设置 `type="submit" form={formId}`，保留浏览器字段校验和回车提交。取消按钮使用 `type="button"`。不要通过按钮 `onClick` 绕过表单提交。

指标页 CPU、内存、网络、连接数、负载、文件系统容量、磁盘 IO 和进程数统一使用 `metric_trends`。每项包含 `{reset, period_seconds, statistic, points, removed_ids}`，点为 `{id, at, source, values, partial?}`，`values` 为可直接展示的数值或 `null`。后端独立维护每张图最近 10 分钟、最多 120 点。负载、文件系统容量、磁盘 IO 和进程数在首次订阅和重新同步时读取内存中保留的原始采样，无采样时显示等待。快速采集组首屏和重连保留已结束的 30 秒聚合桶，并按原始时间追加历史截止点起已收到的采样。Panel 优先取采样记录器中该桶的完整聚合值，已接收的网络峰值和 CPU 均值在刷盘前即可显示。缺少有效观测的指标保留空值。后续按实际采样时间逐点发送新增观测和删除 ID，同一分钟内的多次采样分别展示；`view=live` 的原始 `telemetry.points` 为空。历史图使用 `GET /api/v1/nodes/{id}/metrics/trends?range=...`，每张图同样最多 120 点，7 天范围采用 5040 秒桶。均值、峰值、最新值、缺口和保留窗口均由后端计算，浏览器只应用增量和绘图。

## 状态插画

共享 `components/empty-states` 使用 Arc `EmptyState` 的本地 `illustration` 插槽与 `/image/states/` SVG，根据现有主题自动切换浅深版本。插画无模拟操作、视差或循环动画；场景与按钮由业务调用方传入。设计总览与配色说明见[状态插画资料](design/state-illustrations/README.md)。

`DataTable` 在表格滚动区域外展示空态，节点列表的桌面与移动端共用同一空态。通过 `loaded` 区分尚未读取与成功读取的空集合；首次加载使用 Arc Skeleton，刷新和失败保留已有行。筛选结果使用 `no-results`，其恢复按钮调用已有的筛选处理器。设置、连接信息、权限与未知路由也使用共享展示。请求异常和操作结果继续使用全局 Toast，不用插画替换已有页面。未接入模块仍明确说明尚未接入，不伪装成未配置。

本次浏览器检查使用 Chrome 的 `https://local.vioira.com:8143/`：验证节点无结果及清除筛选、服务/协议配置空态、通知空态和 404 键盘返回；节点空态检查 390/768/1024/1440px，浅深主题均有检查。未人为制造生产请求失败或修改节点状态；加载、失败保留数据由组件回归测试验证。未做完整读屏及全页面状态组合验收。

## 批量注册与节点名称

管理员在节点页「批量注册」中创建、查看、撤销有有效期和配额的令牌，并分页查看注册节点。有效期内且未撤销的令牌可通过「查看命令」再次读取并复制。服务端加密保存，管理员专用读取接口禁止缓存。弹层关闭或到期时清除组件内的明文，不写浏览器存储。列表需手动刷新以获取最新使用次数，节点在线状态仍使用共享实时连接。节点详情「设置」中的「修改名称」通过 `expected_name` 拒绝并发覆盖，失败保留输入，使用全局 Arc Toast。

单节点、批量注册和换钥重注册均无需选择操作系统。批量命令可在剩余配额内跨系统复用。注册令牌经标准输入传给安装器，但可能随命令留在剪贴板和终端历史中。管理员可在「节点详情 → 设置 → Agent 与运行」复制不含令牌的通用卸载命令，由用户在目标节点执行。支持的终端和脚本要求见[运行指南](../docs/GETTING_STARTED.md#通用安装与卸载命令)。

修改通用命令时，在 `web/` 下运行 `pnpm exec vitest run src/components/registration`。Windows PowerShell 5.1 和 PowerShell 7 分别运行 `./scripts/test-install-command.ps1`，需要支持 `--experimental-strip-types` 的 Node.js 22。测试只使用本地夹具，验证命令解析、安装参数、标准输入和临时文件清理。

节点详情的「设置 → Agent 与运行」显示 Agent 版本与更新信息。支持远程更新的节点可查看按架构匹配的稳定版及上次检查时间。管理员可保存节点级自动更新策略，或在确认版本后提交更新。任务详情显示更新方式、原版本、目标版本及制品 SHA-256，回滚和等待确认超时有各自的状态说明。
