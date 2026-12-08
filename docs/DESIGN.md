# Viorka 设计与前端 UI 规范（DESIGN.md）

本文档是 Viorka Web 前端视觉风格、设计令牌、组件选型、四类产品表面布局与交互状态的**单一事实源（SSOT）**，服务于日常研发、代码评审与 AI 编码代理协作。

文档基于当前代码已落地的视觉体系与布局架构编写，严格区分**现行标准**与**历史遗留债务**（见第 7 节），不虚构未实现的能力，也不将过渡补丁视为规范。

---

## 1. 定位、权威层级与设计原则

### 1.1 文档权威层级

当多份规范存在表述差异时，按以下优先级裁决：

1. **`docs/DESIGN.md`（本文件）**：Viorka 前端视觉、样式令牌、组件定制、布局壳层、交互与文案的最高权威规范。
2. **`AGENTS.md` 第 5 节**：本文件的核心强制摘要，供快速检索。
3. **`.agents/skills/arc/SKILL.md`**：Arc UI 官方通用方法论，仅在本文件未作本地覆写时生效。
4. **`web/README.md`**：前端工程运行、API 客户端与业务功能接入说明。

### 1.2 核心视觉与文案原则

1. **不用中点分隔文案**：不使用中文间隔号分隔标签、标题或元信息，改用空格、斜杠、逗号或独立结构（不改动用户输入、真实标识或第三方原文）。
2. **删除冗余解释**：不堆砌“这里可以……”式介绍文案，只保留必要约束、风险提示、单位与上下文。
3. **术语准确克制**：面向 VPS/NAT 与代理运维管理者；按钮采用“动词 + 对象”（如「创建规则」「撤销令牌」）；错误说明给出原因与恢复路径；危险确认写明作用对象与后果。
4. **语义令牌驱动配色**：全站消费全局语义 CSS 变量，严禁在业务组件或页面中手写原始 hex / rgb / hsl / oklch 色值或 Tailwind 原始色阶（第 2.5 节受控白名单除外）。
5. **单层对齐与同心圆角**：保持单层主容器、4px 基础网格、光学对齐与清晰的内外圆角层级，避免卡片套卡片的视觉拥挤。
6. **1px 边框与清晰焦点**：容器、控件、表格统一 1px 语义边框；键盘焦点保留 Arc `:focus-visible` 轮廓，指针点击不显示焦点环。
7. **极简有意义的动效**：禁止装饰性入场、无限循环、发光或 `transition: all`；必要补间使用统一动效令牌并尊重 `prefers-reduced-motion`。
8. **字号克制与等宽数字**：每页控制 3 至 4 种字号、正文最小 `12px`（`--text-xs`），通过 `--text-*`、400/500 字重与留白建立层级；实时指标、计数、版本与时间统一使用 `tabular-nums`。
9. **减少多余选择**：每页唯一 `<h1>`、每区单一主操作；常规可逆操作直接执行，破坏性操作保留明确确认。
10. **受控品牌质感，拒绝局部装饰**：仅通过全局主题令牌呈现品牌渐变与激活态投影（见第 2.4 节），严禁业务页面或卡片自行叠加装饰渐变、侧彩条、彩色阴影、发光或图标圆角底板。
11. **减少 Eyebrow / Overline**：不使用全大写 `uppercase` 或装饰性眉标；仅当主标题未表达关键分类维度时保留极简辅标。

### 1.3 Viorka 对通用 Arc 规范的本地覆写

以下 4 项规则在本项目中**覆盖** `.agents/skills/arc/SKILL.md` 的默认建议：

- **全局消息统一走 Toast**：前台提交成功、失败、警告及请求异常统一通过 `web/src/main.tsx` 挂载的单一 Arc `ToastStack` 反馈（配合按钮 `loading` 态防重提），不用行内结果横幅替换主体内容导致布局跳动。
- **危险操作统一用 Dialog**：所有删除、撤销、覆盖、回滚等高风险操作统一使用 Arc `Dialog` + `Button variant="danger"`，不使用 `confirm-morph`。
- **剪贴板统一收口**：新代码统一复用 Arc `CopyButton` 或 `useCopyFeedback`（含降级能力），不直接手写裸 `navigator.clipboard.writeText`。
- **受控白名单特例**：允许二维码静区使用 `bg-white`（保证深色模式下扫码识别率），允许 `web/public/image/states/` 独立静态 SVG 插画自带浅/深配色并由 `useTheme()` 按路径切换。

---

## 2. 色彩与主题系统

### 2.1 样式入口与层叠顺序

全局样式按固定顺序在 `web/src/main.tsx` 中导入，后加载者覆盖前者：

1. `web/src/assets/styles/index.css`：引入 Tailwind CSS 4、`tw-animate-css`、`shadcn/tailwind.css` 与 `@fontsource-variable/inter`；通过 `@theme inline` 将语义变量绑定为 Tailwind 工具类（如 `bg-surface`、`text-text-secondary`、`border-border`）；定义 `.v-card`、`.v-card-title`、`.v-card-description` 工具类。
2. `web/src/components/arc/foundation.css`：提供 Arc 基础几何、字号、间距、动效令牌与全局 `:focus-visible` 焦点规则。
3. `web/src/assets/styles/theme.css`：最后加载，作为 Viorka 语义令牌的权威覆盖层。顶部 `@import` 引入 `@fontsource-variable/geist` 及 3 套副调色板文件（`theme/cobalt-control.css`、`theme/iris-nebula.css`、`theme/nordic-slate.css`），文件主体定义默认调色板 `emerald-pulse`。

层叠权重规则：
- 默认调色板（`emerald-pulse`）使用 `:root:not([data-theme="dark"])` / `:root[data-theme="dark"]`（选择器权重 `(0,2,0)`）。
- 其余 3 套调色板使用 `:root[data-palette="..."]:not([data-theme="dark"])` / `:root[data-palette="..."][data-theme="dark"]`（选择器权重 `(0,3,0)`），靠更高权重覆盖默认值。

### 2.2 四套正式语义调色板

Viorka 采用 4 套定制语义调色板（各自成对提供浅/深模式），不强求色值机械对应第三方色阶，但要求 4 套主题严格实现同一套语义令牌契约：

| 调色板标识（`data-palette`） | 中文名 | 定义文件 | 浅色 `--accent` / `--background` | 深色 `--accent` / `--background` | 视觉定位 |
| --- | --- | --- | --- | --- | --- |
| `emerald-pulse`（默认） | 翠脉新生 | `web/src/assets/styles/theme.css` | `#0d9468` / `#eff4f0` | `#34d399` / `#0b0e0c` | 偏绿中性底，亮青绿渐变 CTA + 深墨字 `#071c15` |
| `cobalt-control` | 钴蓝智控 | `web/src/assets/styles/theme/cobalt-control.css` | `#2563eb` / `#f1f5f9` | `#60a5fa` / `#090d16` | 冷蓝灰中性底，钴蓝至天蓝渐变 CTA + 白字 |
| `iris-nebula` | 鸢尾星云 | `web/src/assets/styles/theme/iris-nebula.css` | `#4f46e5` / `#f3f3f8` | `#818cf8` / `#0b0b12` | 紫灰中性底，靛紫渐变 CTA + 白字 |
| `nordic-slate` | 北欧岩灰 | `web/src/assets/styles/theme/nordic-slate.css` | `#18181b` / `#f4f4f5` | `#f4f4f5` / `#09090b` | 极简高对比无彩色，深色下反白 CTA + 深墨字 |

### 2.3 语义 Token 契约分类

禁止页面或局部作用域覆写以下全局主题变量（特殊情况须通过 Arc 组件变体解决）：

| 类别 | 关键 Token | 用途 |
| --- | --- | --- |
| **表面层级** | `--background`, `--surface`, `--surface-raised`, `--surface-muted` | 页面画布、主卡片、浮层/输入抬升面、次级静默块 |
| **文字与图标** | `--foreground`, `--text-secondary`, `--text-muted`, `--icon-disabled` | 主文案、次级说明、弱提示/占位符、禁用图标 |
| **边框与骨架** | `--border`, `--border-subtle`, `--border-strong`, `--skeleton-fill` | 常规 1px 边框、细分隔、强调边框、骨架填充 |
| **品牌与氛围** | `--accent`, `--accent-strong`, `--accent-subtle`, `--accent-foreground`, `--brand-ink`, `--brand-gradient`, `--brand-panel`, `--workspace-wash` | 选中态、品牌渐变、登录品牌面、桌面洗色背景 |
| **控件绑定** | `--button-primary-{background,foreground,shadow}`, `--button-secondary-{background,hover}`, `--input-{background,border,label-foreground,focus-border,focus-shadow,invalid-border,invalid-shadow}`, `--switch-{on,thumb-on,track,track-hover,thumb,thumb-shadow}`, `--control-{track,track-hover,thumb,thumb-shadow}` | 按钮、输入框、开关及表单控件统一外观 |
| **导航与列表** | `--navigation-{foreground,hover,active-shadow}`, `--nav-selected`, `--nav-selected-text`, `--table-row-{background,hover,selected,selected-border}`, `--segmented-{background,border}`, `--tooltip-{background,foreground,border}`, `--dialog-overlay`, `--scrollbar-{thumb,thumb-hover,track}` | 侧栏、移动管理菜单、表格行、分段器、浮层与滚动条 |
| **状态语义** | `--success`, `--warning`, `--danger`, `--info` 及对应 `*-muted` 与 `--status-{positive,warning,negative,information}-text` | 在线/预警/错误/信息徽章、状态条与语义文字 |
| **数据可视化** | `--series-1`, `--traffic-{upload,download}`, `--usage-track`, `--usage-fill`, `--metric-{cpu,memory,swap,load_one,load_five,load_fifteen,disk,disk_read,disk_write,rx,tx,tcp_sockets,udp_sockets,processes}` | 折线图、Sparkline、流量趋势与资源指标色系 |
| **代码与探针** | `--syntax-{string,number,keyword,property}`, `--probe-inactive-opacity`, `--probe-{excellent,good,moderate,elevated,critical,unknown}` | 配置/JSON 语法高亮与 TCP 线路 6 级质量条 |

### 2.4 受控品牌渐变与阴影边界

Viorka 保留现有四套调色板的品牌质感，但严格限定适用位置：

- **允许使用 `--brand-gradient` / `--brand-panel` 的位置**：主按钮（`Button variant="primary"`）、开启态开关（`Switch`）、桌面侧栏导航激活胶囊、分段器选中滑块（`SegmentedControl`）、用量填充条（`--usage-fill`）、登录/认证品牌面板（`--brand-panel`）。
- **允许使用 `--workspace-wash` 的位置**：桌面端控制台外层壳层（`lg:bg-(image:--workspace-wash)`）、桌面端吸顶 `PageTabsList` 背景衬底、认证页画布背景。移动端控制台内容画布保持纯 `bg-background`。
- **允许使用彩色投影的位置**：仅限 `--button-primary-shadow` 与 `--navigation-active-shadow`。
- **明确禁止**：业务卡片顶部/左侧彩条、装饰性背景渐变块、霓虹发光阴影、图标背景底板（圆角彩色方块衬图标）。

### 2.5 受控样式白名单

仅以下两类场景豁免“禁用原始色阶”检查：
1. **二维码白色静区**：渲染可扫描二维码的容器固定使用 `bg-white` 内边距静区，防止深色主题下扫码失败。
2. **状态插画 SVG**：`web/public/image/states/{light,dark}/*.svg` 作为 `<img>` 外链静态资源无法继承宿主 CSS 变量，自带浅/深两套固化配色。

### 2.6 主题持久化与切换机制

- **存储键**：明暗模式写入 `localStorage['viorka.theme']`（缺省跟随系统 `prefers-color-scheme`），调色板写入 `localStorage['viorka.palette']`（缺省 `emerald-pulse`）。退出登录或刷新均保留外观偏好；浏览器存储严禁存放会话或凭据。
- **首屏防闪烁**：`web/index.html` 在 React 挂载前执行内联脚本，同步写入 `document.documentElement.dataset.{theme,palette}` 与 `.dark` 类。
- **状态订阅**：`useTheme`（`web/src/hooks/use-theme.ts`）与 `usePalette`（`web/src/hooks/use-palette.ts`）通过 `useSyncExternalStore` 跨组件同步。
- **明暗切换过渡**：通过 `AppearanceSwitch` 内的 Arc `ThemeSwitch`（`variant="reveal"`）触发；浏览器支持 `document.startViewTransition` 且未开启 `prefers-reduced-motion: reduce` 时，以按钮中心为圆心执行 `clip-path: circle(0 -> 150vmax)` 扩散过渡（`--duration-considered` 480ms，`--ease-enter`），否则立即切换。

---

## 3. 排版、几何、圆角、阴影、动效与 Z-index 分层

### 3.1 字体与字号阶梯

- **字体族**：
  - 标题展示 `--font-display`（Tailwind `font-title`）：`"Geist Variable", "PingFang SC", "Microsoft YaHei", sans-serif`
  - 正文界面 `--font-body`（Tailwind `font-ui` / `font-sans`）：`"Inter Variable", "PingFang SC", "Microsoft YaHei", sans-serif`
- **字号阶梯**（定义于 `foundation.css`，业务中优先使用 `text-(length:--text-*)`）：

| Token | 尺寸 | 典型用途 |
| --- | --- | --- |
| `--text-xs` | `0.75rem` (12px) | 辅助说明、表单帮助、表格次要元信息、时间戳、徽章、版本号（**全站最小可读字号**） |
| `--text-sm` | `0.875rem` (14px) | 控制台全局正文默认字号、表格主单元格、表单标签与输入值、按钮文案 |
| `--text-base` | `1rem` (16px) | 卡片子区标题、抽屉分组标题、中等强调数值 |
| `--text-lg` | `1.125rem` (18px) | 控制台顶栏 `<h1>`、`.v-card-title` 区块标题、弹窗标题 |
| `--text-xl` | `1.375rem` (22px) | 路由错误/引导卡片标题、小型 KPI 数值 |
| `--text-2xl` | `1.75rem` (28px) | 公开状态页/成员端/登录页主 `<h1>`、核心 KPI 指标主数字 |
| `--text-3xl` ~ `--text-5xl` | `2.25rem` ~ `4.5rem` | 仅保留给大型展示场景，控制台常规界面不使用 |

- **排版约束**：
  - 字重仅用 `400`（正文）与 `500`（标题、标签、按钮、强调数值），避免过度加粗（`700`+）。
  - 行高基线：`--leading-display: 1.1`、`--leading-body: 1.4`；字距：`--tracking-display: -0.03em`、`--tracking-body: -0.01em`。
  - 所有变化或可对比的数字（流量、延迟、百分比、端口、计数、日期时间、版本号）必须添加 `tabular-nums`。

### 3.2 间距网格与控件高度

- **间距**：基于 4px 网格（`--space-1` = `0.25rem` 至 `--space-24` = `6rem`）。控制台主内容区模块垂直间距统一 `space-y-6`（24px）；卡片内常规分组间距 `space-y-4`（16px）或 `gap-4`；紧凑控件组 `gap-2`（8px）或 `gap-3`（12px）。
- **控件高度**：
  - `--control-height-sm`：`2.25rem`（36px，紧凑按钮、筛选工具栏）
  - `--control-height-md`：`2.5rem`（40px，默认按钮、输入框、顶栏图标钮；登录页主表单可局部放宽至 `52px`）
  - `--control-height-lg`：`3.125rem`（50px，大型操作按钮）
  - 移动端主要触控目标（底部 Dock 项、管理抽屉菜单钮、表单单选行）最小点击高度不低于 `44px`（`min-h-11` / `min-h-12`）。

### 3.3 三层容器与圆角规范

全站容器按视觉层级划分为三层，禁止新增裸 `rounded-lg` / `rounded-md` / `rounded-2xl` 或任意像素圆角：

| 层级 | 推荐写法 / Token | 圆角值 | 边框与内边距 | 适用范围 |
| --- | --- | --- | --- | --- |
| **L1 页面主分区卡片** | `.v-card`（`--radius-surface`） | `1.5rem` (24px) | `1px border-border`、`bg-surface`、`p-4 sm:p-5` | 页面主分区、设置模块、监控图表卡、详情主体区块 |
| **L2 浮层与独立面板** | `--radius-panel` | `1.5rem` (24px) | `1px border-border`、`bg-surface` / `bg-surface-raised` | `Dialog`、`Drawer`、登录/错误独立大卡片 |
| **L3 内嵌子分组与控件** | `--radius-control`（表格行 `--table-row-radius`） | `0.8125rem` (13px) / `14px` | `1px border-border` 或 `border-border-subtle` | 卡片内子区、列表项、按钮、输入框、筛选条、表格行 |
| **微浮层与胶囊** | `--tooltip-radius` / `--radius-pill` | `9px` / `9999px` | 按组件语义 | Tooltip、状态徽章、分段器滑块、侧栏激活圆钮 |

> **说明**：`--radius-surface` 与 `--radius-panel` 当前取值同为 `1.5rem`，但语义分工不同，代码须按层级选用对应令牌，便于未来独立微调。嵌套在 L1 卡片内的子元素应使用 `--radius-control`（或 `calc(var(--radius-surface) - padding)`）保证同心圆角观感。

### 3.4 阴影与焦点环

- **静息态无投影**：`--shadow-resting: none`，普通卡片仅靠背景差与 `1px border-border` 分离层级。
- **抬升与浮层投影**：`--shadow-raised` 用于吸顶栏（如吸顶 `PageTabsList`）与轻抬升元素；`--shadow-floating` 用于弹窗、下拉、Popover、Tooltip 与通知面板。
- **焦点环**：统一继承 `foundation.css` 的 `:focus-visible` 全局规则（`2px solid color-mix(in oklab, var(--accent-strong) 72%, transparent)`，`offset 2px`）。文本输入框通过 `--input-focus-border` 与 `--input-focus-shadow` 反馈焦点，菜单项通过高亮底色反馈；严禁手写 `outline-none` 抹掉键盘焦点，也不在鼠标点击时强加额外光环。

### 3.5 动效令牌

- **CSS 令牌**（`foundation.css`）：
  - 时长：`--duration-instant` 120ms、`--duration-fast` 160ms、`--duration-standard` 240ms、`--duration-considered` 480ms、`--duration-spring` 580ms。
  - 缓动：`--ease-enter` `cubic-bezier(0.16, 1, 0.3, 1)`、`--ease-standard` `cubic-bezier(0.22, 1, 0.36, 1)`、`--ease-exit` `cubic-bezier(0.7, 0, 0.84, 0)`、`--ease-spring`（临界阻尼，无过冲）。
- **Motion 令牌**（`web/src/components/arc/motion-tokens.ts`）：
  - `spring.responsive`（侧栏激活滑块）、`spring.smooth`（用量进度条）、`spring.snappy`、`spring.gentle`、`spring.morph`。
- **约束**：只对 `transform`、`opacity`、`clip-path` 等合成属性或明确单属性（如 `transition-colors`、`transition-[width]`）做过渡，禁止 `transition-all`；所有动画必须响应 `prefers-reduced-motion: reduce`（退化为瞬时切换或无位移）。

### 3.6 Z-index 全局分层契约

新增或调整定位层必须遵循以下阶梯，避免互相遮挡：

| 层级 | `z-index` 范围 | 归属元素 |
| --- | --- | --- |
| **局部吸顶 / 表格冻列** | `1` – `2` | 表格冻结首列、容器内联提示、局部悬浮标签 |
| **页内吸顶控制条** | `10` – `20` | TCP 探针激活格、`NodeSettings` 底部保存条、`PageTabsList` 吸顶栏、`BatchCategoryBar`、公开详情粘性控制栏 |
| **移动端顶栏** | `30` | `PanelLayout` 移动端 sticky `#panel-top-header` |
| **底部悬浮操作层** | `40` | 移动端 `MobileDock`（`GlassDock`）、底部悬浮草稿条（须与 `MobileDock` 互斥或避让） |
| **模态遮罩与面板** | `50` / `51`（嵌套按 `+2*depth` 递增） | `Dialog`、`Drawer` 遮罩与内容层 |
| **全局通知与下拉菜单** | `60`（子确认层 `70` / `71`） | `ToastStack`、`DropdownMenu`、`UserMenu` |
| **浮层选择器** | `80` | `Popover`、`MultiSelect`、`DatePicker` 弹层（当前 `date-picker` 为 `20`，见第 7 节债务） |
| **顶层提示与通知中心** | `90` | `Tooltip`、`NotificationCenter` 面板 |
| **表单下拉菜单** | `100`+（现状 `1000`） | `Select` 下拉选项列表（确保在 Dialog/Drawer 内不被裁切或遮挡） |

---

## 4. 组件体系与选型指南

### 4.1 Arc 基础组件体系（唯一基础库）

所有基础控件优先复用 `web/src/components/arc/` 中已安装的组件，不从零重写同类基础控件。确需新增官方组件时，在 `web/` 下执行 `pnpm exec shadcn add @uiarc/<id>`。自写业务组件仅使用 Tailwind utility classes，不新增业务 CSS Modules 或独立页面 CSS（现有第三方移植的 `GlassDock.css` 为唯一历史例外）。

**已安装的 37 个标准 Arc 组件 + 1 个本地扩展组件**：
- **操作与导航**：`button`、`toolbar-icon-button`（Viorka 本地新增）、`dropdown-menu`、`tabs`、`segmented-control`、`user-menu`
- **表单与输入**：`input`、`password-field`、`textarea`、`select`、`multi-select`、`search-field`、`checkbox`、`radio-group`、`switch`、`tag-input`、`calendar`、`date-picker`
- **浮层与反馈**：`dialog`、`drawer`、`popover`、`tooltip`、`toast-stack`、`notification-center`、`empty-state`、`skeleton`
- **数据展示与可视化**：`sortable-data-table`、`metric-card`、`animated-counter`、`badge`、`avatar`、`usage-meter`、`line-chart`、`sparkline`、`code-block`、`copy-button`、`theme-switch`

**需知晓的 Viorka 本地定制点**（升级或替换 Arc 组件时不可丢失）：
- `toolbar-icon-button`：统一顶栏 `40×40` 图标按钮（`rounded-[12px]`，`--button-secondary-background`），供 `AppearanceSwitch`、`NotificationCenter`、`ThemeSwitch` 复用。
- `button`：绑定 `--button-primary-*` 与 `--button-secondary-*`；含图标按钮进入 `loading` 态时直接旋转首个 SVG 图标而非叠加居中 spinner。
- `dialog`：扩展 `footer?: ReactNode` 固定底栏槽位（自动负责右对齐、12px 间距与窄屏换行），遮罩绑定 `--dialog-overlay`。
- `drawer`：扩展 `titleDetail?: string` 副标题与 `footer`，遮罩绑定 `--dialog-overlay`。
- `notification-center`：改造为服务端受控模式（`controlled`, `busy`, `status`, `onRefresh`, `renderEmpty`）并中文化。
- `line-chart`：通过 `stream-window.ts` 扩展流式实时窗口、显式 `null` 断线（不补零、显示「无采样」）与刷新保持选中点。
- `sortable-data-table`：扩展 `emptyContent`、`busy`、`showSkeleton`、`minWidth`、`onRowClick` 与中文排序播报。
- `usage-meter`：支持无限额度模式与中文化。

### 4.2 共享业务组件（`web/src/components/`）

多页面复用的模式必须复用以下封装，不得在各 `views/` 内重复造轮子：

| 组件 / 目录 | 职责 |
| --- | --- |
| `data-table/` | 封装 `SortableDataTable`，统一首次骨架屏、刷新保旧行、空态/未知态切换与失败自动推送「重新加载」Toast |
| `pagination/` | 统一游标/页码分页、±5 快跳、每页条数切换与加载期防重复点击 |
| `empty-states/` | 封装 Arc `EmptyState`，接入 12 种浅/深主题 SVG 插画；`variant="unknown"` 不显示插画 |
| `page-tabs.tsx` | 吸顶二级导航 `PageTabsList`，自动监听 `#panel-content` 与页面滚动切换吸顶视觉 |
| `card-kit/` | 卡片列表交互辅助：`shouldHandleCardClick`、`EndpointCopyButton`、`CardGridSkeleton`、`LensStrip`（状态聚合条） |
| `initial-skeleton.tsx` | 延迟 200ms 渲染骨架屏，消除快速响应时的首屏闪烁 |
| `AppearanceSwitch.tsx` | 调色板 Popover + 主题切换按钮组合（支持 `hidePaletteOnMobile`） |
| `glass-dock/` | 移动端底部毛玻璃悬浮导航（支持触摸滑动与 `prefers-reduced-motion` 降级） |
| `teleport/` | React Portal 封装，用于向 `#panel-header` 挂载动态顶栏内容 |
| `usage/` | 5 档语义着色进度条（`UsageBar` + `usageColor`） |
| `node-status.tsx` | 节点 5 态语义圆点与离线最近心跳提示 |
| `tcp-probe-row.tsx` / `tcp-probe-fields.tsx` | 6 级 TCP 延迟/丢包时间色块条（支持键盘方向键/Home/End 巡检）与探测字段 |
| `proxy/` | 代理重型编辑器壳层 `ProxyWorkbench`、REALITY 配置字段、中转链路条 |
| `node-classification/` / `node-inventory/` / `node-summary-table/` / `engine-connections/` / `registration/` | 节点分类、资产网格、连接信息二维码与注册令牌等跨页领域组件 |

### 4.3 图标与状态插画

- **图标库**：唯一矢量图标库为 `lucide-react`，推荐 `strokeWidth={1.75}`。
  - 标准尺寸：`16px`（按钮、顶栏与主要操作，主力尺寸）、`14px`（行内辅标、徽章、表单内、复制钮）、`15px`（紧凑列表与 OS 图标）、`12px`（极小状态指示/趋势箭头）、`20px`（`GlassDock` 与侧栏大图标）。
  - 辅助图标：`flag-icons` 4:3 国旗（`20×15`）；`web/src/assets/os-icons/` 26 个系统图标（`15×15`，深色下按需反色）。
- **状态插画**（`web/public/image/states/{light,dark}/`）：
  - 统一 `320×216` 透明背景 1px 细线平面 SVG，无渐变、无阴影、无自动循环动画。
  - 支持 12 种场景：`empty`、`no-results`、`offline`、`not-found`、`bad-gateway`、`success`、`error`、`forbidden`、`maintenance`、`pending`、`partial`、`unconfigured`。
  - 始终通过 `EmptyStates` 组件按当前浅/深主题自动匹配路径，禁止在页面中硬编码单一主题路径。

---

## 5. 四类产品表面与页面布局规范

前端由 4 类不同职责的产品表面构成，共享底层设计令牌与组件体系，各自拥有清晰的壳层边界。

### 5.1 表面一：管理员控制台（`AuthenticatedLayout` + `PanelLayout`）

- **桌面端壳层（`>= 1024px / lg:`）**：
  - 外层锁定视口高度 `lg:h-svh lg:flex-row lg:overflow-hidden lg:bg-(image:--workspace-wash)`，仅 `<main id="panel-content">` 内部垂直滚动。
  - **侧栏**：固定 `92px`（`lg:w-23`）极简图标窄栏（Icon Rail），右侧 `1px border-border`。顶部 40×40 Logo + `v{version}`；中间分「主要」（总览、节点、代理、订阅）与「管理」（运维、用户与角色、通知与告警 `adminOnly`、系统设置）两组，项为 `52×52` 圆形按钮 + 右侧 `Tooltip`，激活态由 `motion/react` 弹簧驱动 `--brand-gradient` 胶囊与反色遮罩；底部居中挂载 `UserMenu`（修改密码 + 退出登录）。
  - **顶栏**（`#panel-top-header`）：静态居顶，透明底无下边框，左侧展示当前菜单 `<h1>`（`--text-lg font-medium`），右侧固定 `AppearanceSwitch` + `Notifications` 铃铛。
- **移动端壳层（`< 1024px`）**：
  - 文档流 `window` 滚动，纯 `bg-background` 画布（无 `--workspace-wash`）。
  - **顶栏**：`sticky top-0 z-30`，高度 `3.5rem + safe-area-top`，滚动超过 `6px` 时呈现 `1px` 底边框与毛玻璃半透明背景；右侧 `AppearanceSwitch` 自动隐藏调色板（移入底部抽屉），仅留明暗切换与通知铃铛。
  - **导航**：底部悬浮 `GlassDock`（`z-40`，展示「主要」4 项 +「更多」），点击「更多」拉起底部 `Drawer`（`max-h-[min(82dvh,38rem)]`），内含 2 列「管理」入口、2 列主题色调色板单选组与底部账户区（修改密码/退出登录）。
  - **底部避让契约**：`PanelLayout` 动态维护 `:root` 变量 `--mobile-dock-offset`，主内容区自动避让底部 Dock。全局 `ToastStack` 固定在视口顶部居中，避开顶部安全区，多条通知向下展开。**凡独立子编辑流或页内自带底部悬浮操作栏的页面，必须设置 `hideMobileDock: true` 或消费 `--mobile-dock-offset` 避让，严禁与 `GlassDock` 在 `z-40` 重叠。**
- **单 `<h1>` 与 `#panel-header` 面包屑插槽**：
  - 顶栏独占页面唯一 `<h1>`，主内容区内严禁重复渲染 `<h1>`（从 `<h2>` 起）。
  - 二级详情/编辑器路由配置 `handle: { headerBreadcrumb: true, backTo, backLabel, hideMobileDock? }`：桌面端显示「可点击父级 `<h1>` / `#panel-header` 插槽」，移动端显示 `ArrowLeft` 返回钮 + `#panel-header` 撑满中间（原 `<h1>` 变为 `sr-only`）。
- **主内容区宽度与密度**：
  - 容器采用全宽流式布局（不设全局 `max-w-*`），内边距 `p-4 sm:p-6 lg:px-6 lg:pt-2 lg:pb-8`，模块垂直间距 `space-y-6`。
  - 仅在纯阅读或单列设置表单列（如节点设置右栏）施加 `max-w-3xl`（768px）以保障可读性。
- **二级模块 Tabs 契约**：
  - 所有页面级二级分区统一使用吸顶 `PageTabsList`（`web/src/components/page-tabs.tsx`），且选中态必须与 URL 同步（子路由，如 `/proxy/*`、`/operations/*`、`/subscriptions/*`；或 Query 参数 `?tab=`，如节点详情与系统设置），确保刷新和深链直达。
  - 局部 2 至 5 项同源数据视角切换（时间范围、图表/色块模式）使用 `SegmentedControl`，不混用 `Tabs`。

### 5.2 控制台页面原型矩阵

新增或重构控制台页面时，应归入以下 6 类标准原型之一。

| 原型 | 典型页面 | 标准结构 |
| --- | --- | --- |
| **A. 仪表盘总览** | `home/` | 顶部视角 `SegmentedControl` + 主操作 → 4 列 KPI `MetricCard`（`sm:2 xl:4`）→ `1.9fr : 1fr` 主趋势图与关注事项 → 底部核心实体摘要 |
| **B1. 卡片网格筛选页** | `nodes/`、`proxy-services/`、`relay-routes/`、`protocol-presets/`、`outbound-configs/`、`subscriptions/templates` | 可选 `LensStrip` 状态聚合条 → 搜索/筛选/操作工具栏 → 响应式卡片网格（常规 `md:2 xl:3`，宽内容如中转用 `lg:2`）→ 共享分页 |
| **B2. 表格筛选页** | `tasks/`、`audit-logs/`、`users/`、`certificates/` | 可选顶部摘要条 → 筛选工具栏 → `DataTable`（容器 `<= 620px` 自动折卡片）→ 共享 `Pagination` |
| **C. 主从分栏工作台** | `subscriptions/`（用户工作台、恢复核对）、`status-page-settings/`（`/nodes/public-status` 公开状态页编排） | 顶部状态条 → 桌面左列表右工作区两栏（如 `lg:5/7` 或 `lg:4/8`）；移动端切单视图（带返回钮）或底部切换 `Drawer` |
| **D. 对象详情多 Tab 页** | `node-details/` | `#panel-header` 挂对象切换器 + 吸顶 `PageTabsList`（`?tab=`）+ 异常状态条（如离线）+ 各子 Tab 按上述原型组合 |
| **E. 独立全屏编辑器** | `protocol-preset-new/`、`outbound-configs/OutboundEditPage`、`subscriptions/TemplateWorkbenchPage` | 隐藏二级 Tabs 与 `MobileDock`；`#panel-header` 输出二级面包屑；页内动作栏（返回/标题/取消/保存）+ 左主表单右预览/审查栏（`xl:1.45fr/1fr` 或 `xl:7/5`）+ `useBlocker` 脏数据离开确认 |
| **F. 分区表单设置页** | `settings/`、`notification-settings/` | 顶部 `PageTabsList` + 纵向堆叠 `.v-card` 设置区块（表单列宽限 `max-w-3xl`） |

### 5.3 表面二：成员端门户（`/member`）

- **定位**：成员用个人订阅链接直接打开门户，完成客户端一键导入或扫码配置、查看流量配额周期与消耗分布，以及检视直连和独享中转服务状态。页面使用根路由的独立布局。
- **标准布局**：
  - 居中流式 `<main className="mx-auto min-h-svh max-w-5xl space-y-6 px-4 py-6 sm:px-6 sm:py-8">`，纯 `bg-background` 画布（无 `--workspace-wash`）。
  - 流式 `<header>` 左侧显示 Viorka 标志、`<h1>`（`font-title text-(length:--text-2xl) font-medium`，优先展示订阅名）、整体运行状态 `Badge`，以及账号、可用服务比与最近拉取摘要；右侧显示 `AppearanceSwitch` 与刷新状态。异常或余量预警时于顶栏下方条件呈现语义提示条。
  - 首屏采用 12 列 Bento 双栏（`lg:grid-cols-12`，移动端单列）：左 7 列为「订阅导入」`.v-card`（客户端格式选择、兼容节点计数、脱敏/完整地址切换、一键深链导入/复制链接与 `Dialog` 扫码弹窗）；右 5 列为「配额驾驶舱」`.v-card`（未分配独享中转时聚焦单配额与主要消耗分布，已分配中转时以 `SegmentedControl` 切换订阅/中转双配额）。
  - 下方承接「服务节点」`.v-card`（支持类型 `SegmentedControl`、异常筛选与 `SearchField`），单行呈现国旗、协议、状态、中转 `入口 → 落地` 链路与按需导出操作，点击任意行通过右侧 `Drawer` 检视公网入口与全客户端兼容清单。

### 5.4 表面三：公开状态页（`/status` 与 `/status/:nodeId`）

- **定位**：面向访客的高密度只读监控展示页，无鉴权、无登录/管理入口，通过公开 SSE `/api/v1/status/events` 获取增量更新并在页面隐藏时自动断流省资源。
- **双宽度画布**：
  - 列表页 `/status`：最大宽度 `max-w-[112rem]`（1792px），内边距 `px-3 py-4 sm:px-6 sm:py-6 lg:px-8`，纯 `bg-background`。顶栏左 `<h1>`（`--text-2xl`），右 `AppearanceSwitch` + 刷新按钮；主体为 4 列汇总卡（`grid-cols-2 lg:grid-cols-4`）→ 分组/地区筛选条 → 节点卡片网格（`md:2 lg:3 2xl:4`）。离线节点卡片使用 `bg-(--danger-muted) border-danger` 强警示。
  - 详情页 `/status/:nodeId`：收窄至 `max-w-[88rem]`（1408px）。双行顶栏（第一行返回全部 + 公开节点切换器 + 实时徽章/复制链接/`AppearanceSwitch`/刷新；第二行国旗 + 节点 `<h1>` + 在线徽章 + 元信息 + 采样新鲜度 Popover）；主体为 4 列实时体征条 → `xl:12`（7:5）流量账期与资产运行环境 → 粘性时间窗控制栏（`md:sticky md:top-3 md:z-20`，同步 `?range=`）→ TCP 线路质量（色块/折线切换）→ 资源趋势图网格。

### 5.5 表面四：认证与异常页（`/login`、`/accept-invitation`、`404`、`RouteFeedback`）

- **认证类表面**（`/login`、`/accept-invitation`）：
  - 统一规范为居中视口（`grid min-h-svh place-items-center bg-background bg-(image:--workspace-wash) p-4 sm:p-8`）+ 卡片容器 + `AppearanceSwitch`。
  - `/login` 为双栏品牌卡片（`max-w-200`，宽屏左 `--brand-panel` 品牌区 + 右账密/Passkey 登录表单，表单控件局部加高至 `52px`；窄屏折单列）。
  - `/accept-invitation` 应向同一居中卡片 + `--workspace-wash` + `AppearanceSwitch` 壳层收敛（当前裸页状态列入第 7 节债务）；邀请 token 从 URL hash 读取后立即 `history.replaceState` 抹除。
- **异常与会话加载页**：
  - `404`（`NotFoundPage`）：通过 `web/src/layouts/StatusLayout.tsx`（`max-w-160` 居中）渲染 `EmptyStates variant="not-found"` + 返回入口。**明确约定：`StatusLayout.tsx` 仅用于系统异常页，不服务于 `/status` 公开状态页。**
  - `RouteFeedback`（会话恢复加载 / 路由错误边界）：居中紧凑卡片（`max-w-88`，`--radius-panel`），顶部 Logo + 分隔线 + `<h1>`（`--text-xl`）+ 状态说明与重试按钮，路由错误同步推送至全局 `ToastStack`。

### 5.6 响应式断点策略

全站重点验证 **390px / 768px / 1024px / 1440px** 四个基准宽度：

| 断点 | 作用 |
| --- | --- |
| `< 640px`（`max-sm`） | 单列布局、次级筛选收入底部 `Drawer`、编辑器隐藏页内重复返回钮（依赖顶栏 `ArrowLeft`） |
| `<= 620px`（CSS `@container`） | `SortableDataTable` 自动将表格行切换为移动端卡片流与横向排序条 |
| `640px`（`sm:`）/ `768px`（`md:`） | 内边距从 `16px` 升至 `24px`；卡片网格升为 2 列；部分设置页启用左侧子导航 rail |
| `1024px`（`lg:`） | **桌面/移动壳层分界线**：隐藏底部 `GlassDock` 与粘性移动顶栏，启用 `92px` 图标侧栏、`--workspace-wash` 与 `<main>` 内部滚动 |
| `1280px`（`xl:`）/ `1536px`（`2xl:`） | 常规卡片网格升为 3 列、KPI 卡 4 列、编辑器左右分栏、公开状态页网格升为 4 列 |

---

## 6. 交互模式、状态契约与数据可视化规范

### 6.1 详情、创建与编辑载体三分矩阵

| 交互载体 | 适用场景 | 强制规范 |
| --- | --- | --- |
| **`Dialog`** | 中断性确认（全部危险操作）、单步短表单（通常 ≤ 5 个主字段，如添加节点、上传证书、邀请用户、修改密码）、一次性凭据签发 | 使用 `DialogContent` 的 `title` / `description` 固定头 + `children` 唯一滚动体 + `footer` 统一操作栏；表单体使用 `useId()` 绑定 `<form id={formId}>` 与底部提交按钮 `type="submit" form={formId}`，取消钮用 `type="button"`，保留原生校验与回车提交 |
| **`Drawer`** | 全部对象详情检视；不需离开当前列表上下文的中长表单创建与编辑（中转线路、订阅用户、分发规则、告警规则/渠道、节点引擎服务与路由规则） | 桌面端从右侧滑出，移动端导航/筛选从底部滑出；含长表单时同样走统一 `footer` 动作区与脏数据保护 |
| **独立全屏编辑器路由** | 多区块复杂配置、需实时配置预览/影响审查或脏数据离开拦截的重型编辑器（协议配置、出口配置、订阅模板） | 必须配置 `headerBreadcrumb: true` 与 `hideMobileDock: true`；以 `ProxyWorkbench` 为行为标准（桌面端向 `#panel-header` 输出可点击二级面包屑、`< sm` 隐藏页内重复返回钮）；必须挂载 `useBlocker` 与 `beforeunload` 防止未保存丢失 |

### 6.2 列表展示、筛选条与分页选型

- **展示形态**：
  - 高密度同构记录、日志或强排序对比（任务、审计日志、用户、证书）→ 优先用 `DataTable`（依赖其 `@container <= 620px` 自动折叠，**不得再额外手写一套 `md:hidden` 移动列表**）。
  - 复合状态实体（节点、代理服务、中转线路、配置预设/出口/模板）→ 响应式卡片网格（`md:2 xl:3`，中转等宽卡片 `lg:2`）。
  - 强关联主从操作（订阅用户工作台、恢复核对）→ 桌面双栏工作台 + 移动端单视图/底部切换抽屉。
- **筛选条**：
  - 顶部状态聚合概览优先复用 `card-kit/LensStrip`。
  - 当次级筛选条件 ≥ 2 项时，移动端应将次级筛选收纳至底部 `Drawer`，并在筛选触发按钮上显示当前生效筛选数。
- **分页**：
  - 优先复用共享 `Pagination`（支持游标翻页或页码 + 每页条数）。
  - 仅在纯流式追加且无需回翻的历史/核对列表使用「加载更多」按钮；避免无限滚动。

### 6.3 表单、反馈、剪贴板与敏感凭据

- **提交与反馈**：
  - 写操作在请求期间通过 `Button loading={busy}` 防止重复提交，失败时完整保留用户输入与已有页面数据。
  - 请求结果与异常统一走 `useToastStack` / `useToastFeedback`：错误使用稳定 ID 去重并在状态清除时自动 `dismiss`，成功作为独立事件提示；主动取消请求（`AbortError`）不弹 Toast。
  - 任务提交返回 `202` / ACK 仅表示“已提交”，文案不得宣称“已执行成功”。
- **危险确认**：全站统一使用 `Dialog` + `Button variant="danger"`，明确写出操作对象和不可逆后果（如“撤销后该令牌无法再注册新节点，已注册节点不受影响”）。
- **剪贴板**：行内复制按钮用 Arc `CopyButton`；自定义触发按钮用 `useCopyFeedback`（带 `execCommand` 降级与反馈）；不再新增裸 `navigator.clipboard.writeText`。
- **敏感凭据**：
  - 密码、私钥、令牌输入统一用 Arc `PasswordField`。
  - 一次性签发凭据仅在签发 `Dialog` 中以只读 `Input`（聚焦全选）+ 复制按钮呈现，关闭弹层或到期即清理组件内明文；严禁写入 `localStorage`、URL 或 Toast。

### 6.4 加载、空态、失败与未知态契约

页面数据状态必须严格区分四态，禁止混淆：

| 状态 | 判定条件 | 表现规范 |
| --- | --- | --- |
| **首次加载** | `loaded === false && loading` | 使用 `InitialSkeleton`（200ms 延迟）或 `CardGridSkeleton` / 表格骨架，不显示空态插画 |
| **刷新中** | `loaded === true && loading` | 保留已有列表/图表内容，仅在操作钮或表格上标示刷新态，不清空画面闪烁 |
| **真实空集合** | `loaded === true && items.length === 0 && !error` | 展示 `EmptyStates`（无数据用 `empty`，筛选无结果用 `no-results` 并提供一键清除筛选按钮） |
| **加载失败 / 未知态** | 请求异常 | 首次加载失败保持 `unknown` 态（**不冒充空列表、不显示空态插画**），禁用依赖该数据的操作，通过全局 Toast 提供原因与「重新加载」动作；刷新失败保留旧数据并弹 Toast |

### 6.5 数据可视化与监控口径

- **缺失采样绝不补零**：实时与历史折线图（`LineChart`）遇到缺失桶传 `null` 形成断线，Tooltip 显示「无采样」；节点断联或采样过期时保留最近一次采样并显示采样时间，明确标注不完整/过期状态。
- **增量流式窗口**：实时网络与资源趋势图由后端维护最多 120 点窗口，前端仅按帧应用增量增删，不自行估算或伪造插值。
- **固定视觉语义**：
  - 流量折线：上传 `--traffic-upload`，下载 `--traffic-download`。
  - 资源用量条（`UsageBar` / `usageColor`）：沿用 5 档语义着色（安全 → 预警 → 危险）。
  - TCP 线路质量（`TCPProbeRow`）：固定 6 级色彩 `--probe-{excellent,good,moderate,elevated,critical,unknown}`，支持键盘方向键 / Home / End 巡检与悬停/触控提示。
  - 实时流（WS / SSE）断开时展示真实连接状态与重同步机制，**不擅自降级为隐式定时轮询**。

---

## 7. 已知设计债务与待修复清单

以下为当前代码审计实测出的真实偏差与缺陷，后续改动触及相关区域时按优先级顺手收敛，不作为新功能仿效模板：

### P1：功能/渲染缺陷类

1. **翠脉新生深色骨架令牌拼写错误**：`web/src/assets/styles/theme.css:157` 误写为 `--skeleton: #27302b`（漏掉 `-fill`），导致默认深色主题下 `sortable-data-table` 的 `var(--skeleton-fill)` 失效。
2. **三套副调色板 TCP 探针变量孤儿化**：`web/src/assets/styles/theme/{cobalt-control,iris-nebula,nordic-slate}.css`（第 79–92、172–185 行）定义了 14 个未被消费的 `--probe-*-{fill,text}` 变量，缺少运行时实际消费的 `--probe-{excellent,good,moderate,elevated,critical,unknown}`，导致非默认主题下探针色回退至翠脉新生。
3. **告警规则列表窄屏重复渲染**：`web/src/views/notification-settings/components/RuleList.tsx:63,132` 既渲染了手写 `<ul className="... md:hidden">`，又未给下方 `DataTable` 加 `hidden md:block`（或直接移除冗余手写列表，统一依赖 `SortableDataTable` 自带 `<= 620px` 折卡片能力）。
4. **节点详情页移动端底部条与 Dock 重叠**：`/nodes/:nodeId` 未启用 `hideMobileDock`，移动端编辑引擎草稿时 `web/src/views/node-details/components/StickyDraftDock.tsx:47`（`fixed bottom-4 z-40`）与 `MobileDock`（`z-40`）发生层叠冲突。
5. **DatePicker 弹层层级过低**：`web/src/components/arc/date-picker/` 弹层 `z-index` 为 `20`，低于移动顶栏（`30`）与 `Dialog`/`Drawer`（`50+`），在弹窗内使用存在被遮挡风险。

### P2：跨表面与壳层一致性类

6. **独立全屏编辑器壳层分裂**：`web/src/views/subscriptions/components/EditorWorkspace.tsx` 未对齐 `web/src/components/proxy/ProxyWorkbench.tsx`——移动端未隐藏页内返回按钮（与顶栏 `ArrowLeft` 重复），桌面端 `#panel-header` 未输出可点击二级面包屑。
7. **邀请接受页缺少外观控制与壳层对齐**。 `web/src/views/accept-invitation/index.tsx` 为无边框裸页，缺少居中卡片、`--workspace-wash` 与 `AppearanceSwitch`。
8. **通知与告警页 Tabs 未接入 `PageTabsList` 与 URL 同步**：`web/src/views/notification-settings/index.tsx` 使用普通 `TabsList` 与本地 state，刷新丢失当前标签。
9. **页面标题中点残留**：`web/index.html:24` 仍为 `<title>Viorka · by Vioira</title>`（`web/src/` 内已清零）。
10. **Arc 组件残留少量英文无障碍/回退文案**：`web/src/components/arc/toast-stack/toast-stack.tsx` 内部 `typeLabels` 与关闭按钮 `aria-label`，以及 `notification-center.tsx:236` 回退文案尚未中文化。

### P3：样式令牌与工程清理类

11. **`index.css` 残留 29 个未消费的 shadcn 默认 oklch 变量**：`web/src/assets/styles/index.css:63-131` 中的 `--card`、`--popover`、`--primary`、`--chart-1..5`、`--sidebar*`、`--radius` 等在全仓 0 引用，易误导后续开发。
12. **零散非令牌字号/圆角与 `transition-all`**：
    - `views/public-status/`（`StatusOverview.tsx`、`NodeCard.tsx`、`RenewalReminder.tsx`）等处存在少量 `rounded-2xl` / `rounded-[14px]` / 原始字号类及 2 处 `tracking-wider`（`StatusOverview.tsx:65,190`）。
    - `views/login/index.tsx` 使用硬编码 `rounded-[30px]` 与定制断点 `min-[800px]:`。
    - `layouts/PanelNavigation.tsx:141` 内联覆写 6 个主题变量（属于激活滑块特殊实现，后续可抽象为专用导航变体）。
13. **剪贴板写法未收口**：11 个文件仍直接调用裸 `navigator.clipboard.writeText`，缺少降级保护，应逐步收敛到 `CopyButton` / `useCopyFeedback`。
14. **历史空目录与分页不统一**：`web/src/components/arc/card/`、`web/src/components/config-inspector/`、`web/src/components/discard-changes/` 为 0 文件空目录；部分资源列表（协议预设、出口配置、证书、恢复核对）仍使用「加载更多」而非统一 `Pagination`。

---

## 8. 交付与 UI 验收清单

任何前端 UI 改动交付前，必须逐项核对以下条目（未做浏览器实测的项须在交付说明中如实注明）：

### 8.1 代码与规范检查

- [ ] 无原始 hex / rgb / hsl / oklch 色值与 Tailwind 原始色阶（二维码 `bg-white` 静区除外）
- [ ] 未新增页面专属配色变量或局部覆写全局主题变量，未新增业务 CSS Modules / 页面 CSS
- [ ] 容器与圆角符合 L1（`.v-card` / `--radius-surface`）、L2（`--radius-panel`）、L3（`--radius-control`）三层规范
- [ ] 无中点分隔文案、无冗余解释、无全大写 eyebrow、无 `transition-all`、无业务侧装饰渐变或彩色阴影
- [ ] 变化数字均带 `tabular-nums`，页面唯一 `<h1>`，`Dialog` 表单通过 `useId()` 关联底部 `footer` 提交按钮
- [ ] `web/` 下通过 `pnpm run typecheck`、`pnpm run test`、`pnpm run build` 与改动文件的 `pnpm exec biome check <files>`

### 8.2 多端视觉、状态与无障碍核对

- [ ] **四档视口无横向溢出与重叠**：`390px`（移动）、`768px`（平板）、`1024px`（桌面临界点）、`1440px`（宽屏）
- [ ] **双模与调色板**：浅色 / 深色模式及至少 2 套调色板（含默认 `emerald-pulse` 与 `nordic-slate`）视觉正常
- [ ] **对比度**：正文文字 ≥ `4.5:1`，大字、图标与控件边框 ≥ `3:1`
- [ ] **键盘与焦点**：Tab 路径顺畅、`:focus-visible` 清晰可见、弹层/抽屉 Escape 关闭并正确归还焦点
- [ ] **完整状态覆盖**：首次加载（骨架）、刷新中（保旧数据）、空态（插画）、筛选无结果（可一键清除）、失败/未知态（Toast + 禁用依赖操作，不冒充空态）、离线/断联态与超长文本截断/换行
