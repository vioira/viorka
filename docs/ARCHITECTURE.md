# 架构总览

Viorka Panel 是单进程控制平面，独立的 [Viorka Agent](https://github.com/vioira/viorka-agent) 是节点执行平面。两个仓库独立构建和发布，共用 [Agent v1 协议](../api/agent/v1/README.md)。

```text
浏览器 ──HTTPS / 浏览器 WebSocket──▶ Panel ──事务──▶ SQLite 或 PostgreSQL
Agent ──出站 HTTPS / WSS────────────▶ Panel
客户端 ──代理业务流量───────────────▶ 节点代理进程
```

代理进程独立于 Panel 和 Agent 的管理连接，管理进程中断时继续转发业务流量。Agent 使用类型化任务管理自有的代理进程，第三方服务只读发现。单进程部署使调度、事件广播和采样需求可在进程内协调。数据库切换不改变单 Panel 实例要求。

引擎草稿描述拟议配置，发布形成加密目标与不可变修订。Agent 回报推进观测状态。目标已提交、任务已受理与配置已生效是三个不同阶段。连接中断时先核对任务和观测状态，再处理重试。

静态控制台由 Panel 托管。登录后的实时交互使用[浏览器 WebSocket](BROWSER_WS.md)，公开页使用独立的[公开状态流](PUBLIC_STATUS.md)。线上调用方的兼容约束见对应协议。

产品发布版本、REST 版本、Agent Envelope 和能力版本独立演进。Schema 同步后仍需分别核对运行中的 Panel 与 Agent 制品。运行装配见 [internal/app](../internal/app/)，部署和恢复见[运维手册](DEPLOYMENT.md)。
