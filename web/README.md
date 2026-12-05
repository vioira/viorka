# Viorka Web Console

```bash
pnpm install --frozen-lockfile
pnpm run dev
```

开发服务器默认用自签名 HTTPS 证书并代理本地 Panel API。自定义证书时，一起设置 `VITE_TLS_CERTIFICATE` 和 `VITE_TLS_PRIVATE_KEY`，相对路径以 `web/` 为准。将浏览器实际访问的 Origin 加入 Panel 允许列表。见[入门指南](../docs/GETTING_STARTED.md#启动前端开发服务)。

生产静态托管必须将非 API 前端路径回退到 `index.html`，将 API 流量交给 Panel。参见[部署与运维手册](../docs/DEPLOYMENT.md)。

普通 JSON 请求走 [apiRequest](src/api/client.ts)，会话由路由恢复，实时操作参见[浏览器 WebSocket](../docs/BROWSER_WS.md)。持久保存主题偏好时，保持会话凭据与 CSRF token 在浏览器持久存储之外。

新增 Arc 组件可在本目录运行 `pnpm exec shadcn add @uiarc/<id>`，注册表由 [components.json](components.json) 配置。

本地验证命令见[开发、验证与发布](../docs/DEVELOPMENT.md#前端验证)。
