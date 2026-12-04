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

双仓测试覆盖共享 SOCKS5 首批双用户一次重启、监管命令返回错误和 WSS 丢回执后的状态核对、实际请求、按人入账、撤销时启动失败的安全回滚、尾量确认、Agent 停止后计量表丢失的冷启动恢复，以及最后一笔尾量确认后关闭设置并清理计量表。
