# sing-box 共享入口实测

在只启用回环接口的临时 Linux 网络命名空间中运行。需要 Python 3.8+、`nft`、`ss`、`conntrack`、`openssl` 和 `CAP_NET_ADMIN`。下载官方 1.14.5 对应架构的 Linux 包，按仓库中固定的 SHA-256 校验后解包。 [官方发布页](https://github.com/SagerNet/sing-box/releases/tag/v1.14.5) [引擎清单](../../api/agent/v1/engine-releases.json)

```sh
python3 -B scripts/sharedsingboxtest/validate.py /path/to/sing-box
```

从 macOS 也可用 Docker 的 Linux 容器复现。以下命令在仓库根目录执行，`SING_BOX_LINUX_BIN` 为已校验解包的 Linux 二进制绝对路径。

```sh
docker build -t viorka-sing-box-validation:bookworm - <<'DOCKERFILE'
FROM debian:bookworm-slim
RUN apt-get update && apt-get install -y --no-install-recommends \
    conntrack iproute2 nftables openssl python3 && rm -rf /var/lib/apt/lists/*
DOCKERFILE

docker run --rm --network=none --cap-drop=ALL --cap-add=NET_ADMIN \
  --security-opt=no-new-privileges \
  --mount "type=bind,src=${SING_BOX_LINUX_BIN:?},dst=/usr/local/bin/sing-box,readonly" \
  --mount "type=bind,src=$PWD/scripts/sharedsingboxtest,dst=/probe,readonly" \
  viorka-sing-box-validation:bookworm python3 -B /probe/validate.py /usr/local/bin/sing-box
```

探针使用合成凭据、回环目标及原生命名计数器 map。`PASS` 行给出两位用户访问默认出口、指定出口及适用的 UDP 目标时，计数器读取的报文字节增量。每种共享配置覆盖零授权、首位开户、同端口双用户、拒绝规则、计数器跨重启保留、轮换、撤销以及同实例另一入口的长连接中断。Hysteria2 和 TUIC 还检查进程停止后旧标记仍可能存活于 conntrack。完整运行另验证 SS2022 ChaCha20 的多用户拒绝及服务级单密钥连接。

独立探针使用 sing-box 客户端配置和 IPv4 回环直连出口。双仓链路由下节测试覆盖。其他客户端、生产分流及 VPS 性能各自验收。

## 双仓端到端测试

以下命令以 Linux ARM64 为例。测试通过 Panel HTTPS/WSS、真实 Agent CLI、官方 sing-box 及 nftables 运行。容器内的监管夹具负责启动真实进程、计数重启和注入启动失败。

```sh
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go test -c -o /tmp/viorka-panel-e2e.test ./internal/httpapi
(cd ../viorka-agent && GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -o /tmp/viorka-agent-e2e ./cmd/viorka-agent)
scripts/sharedsingboxtest/e2e.sh /tmp/viorka-panel-e2e.test /tmp/viorka-agent-e2e "$SING_BOX_LINUX_BIN"
```

双仓测试覆盖共享 SOCKS5 首批双用户开户时的一次重启、配额变更时保留另一用户的活跃和空闲长连接、暂停状态下停止 Agent 并移除测试表后由启动助手恢复拦截、监管命令返回错误和 WSS 丢回执后的状态核对、实际请求、按人入账、撤销时启动失败的安全回滚、尾量确认、Agent 停止后计量表丢失的冷启动恢复，以及最后一笔尾量确认后关闭设置并清理计量表。

## 独享服务限额与容器权限

使用上节构建的 Linux Panel 测试程序、Agent 和同架构、适用于 Alpine 的 sing-box 可执行文件。按[引擎清单](../../api/agent/v1/engine-releases.json)选择 `musl: true` 的包，校验后将解包的二进制绝对路径设置为 `SING_BOX_MUSL_BIN`。本地需已有 `alpine:3.24` 镜像。脚本依次启动四个临时容器，使用只读根文件系统和临时内存盘，只开放回环网络。它不访问现有 Agent 的配置、数据库和服务目录。

```sh
scripts/sharedsingboxtest/dedicated.sh /tmp/viorka-panel-e2e.test /tmp/viorka-agent-e2e "$SING_BOX_MUSL_BIN"
```

[测试](../../internal/httpapi/service_meter_e2e_linux_test.go)预置已安装的引擎和本地托管标识。Agent 从注册开始连接临时 Panel，后续发布、绑定、订阅下载、计量、配额同步和启停走真实调用链。SOCKS5 和 VLESS REALITY 各执行两次，REALITY 使用回环 TLS 目标和独立的 sing-box 客户端。

- Docker 默认权限下验证限额开户与不限量转限额均返回 409，原分配、订阅下载、监听、进程和修订保持不变。再在临时库中模拟旧版遗留的无基线限额分配，核对保护、诊断和启动拦截。
- 仅保留 `NET_ADMIN` 时验证首次关联与基线同时生效，执行真实回显流量并检查超额后停止分发和转发、拦截无效启动、自动恢复、保持停止及手动启动。第二位用户使用独立入口，验证不限量转限额无需重启。测试还故意丢掉一次成功回执，停止并重新启动 Agent，要求只读核对同一策略版本。

## 用户级暂停与恢复

使用上节的 Linux 二进制和本地 `viorka-sing-box-validation:bookworm` 镜像。`quota.sh` 覆盖共享 VLESS REALITY 及独享和共享的 HTTP、Shadowsocks、Hysteria2、TUIC。测试证书、数据库和代理流量都在无外网的临时容器内。仅在脚本创建的容器里运行故障注入。

```sh
scripts/sharedsingboxtest/quota.sh /tmp/viorka-panel-e2e.test /tmp/viorka-agent-e2e "$SING_BOX_LINUX_BIN"
```

设置 `VIORKA_TEST_QUOTA_DRIFT=1` 后，每个场景会在首次暂停后删除一次夹具的在线策略表，等待 Agent 自动恢复。脚本不使用宿主机网络，也不修改已有容器。每个场景执行三轮暂停和恢复，第一轮预留 96 KiB 后用真实的双向代理流量触发超额，后两轮降额触发。每轮均加额恢复，核对服务进程 PID 和启动时间、发布修订、目标用户新连接与活跃及空闲旧连接、其他用户的原始长连接。对照连接不含重拨逻辑。QUIC 额外验证 UDP 子流。直连共享 VLESS、TUIC 增加第三个持续超额的用户，验证其他用户加额时该限制不会被一并解除。开户、永久撤权、手动启停和故障注入的冷启动单独记录。

如需验证端口映射、Realm 单跳中转和带认证的 SOCKS 出口，可传入已核验版本和摘要的 Linux Realm 二进制作为第四个参数。该模式运行独享 HTTP、共享 HTTP 和共享 VLESS。测试进程仅在临时容器内设置回环 DNAT，使用独立计数器核对中转和出口确实经过。其他场景请按上述三个参数单独运行。

```sh
scripts/sharedsingboxtest/quota.sh /tmp/viorka-panel-e2e.test /tmp/viorka-agent-e2e "$SING_BOX_LINUX_BIN" "$REALM_LINUX_BIN"
```
