[English](README.md) | 简体中文

# opentunnel-go

![CI](https://github.com/springeye/opentunnel-go/actions/workflows/ci.yml/badge.svg)
![License](https://img.shields.io/badge/license-MIT-blue.svg)

[anomalyco/opentunnel](https://github.com/anomalyco/opentunnel) blind-TLS
隧道服务端的单二进制 Go 重实现。与官方客户端完全互操作：Rust CLI、
`@opentunnel/client` SDK，以及托管服务自身的协议。

blind-TLS 隧道让 NAT 后面的设备获得一个公网 HTTPS URL，而隧道服务端
完全看不到流量。设备（即 *client*）持有隧道私钥并在本地终止 TLS；
服务端只转发加密记录：

```text
visitor                          server                       your machine
   |                               |                               |
   |  TLS SNI: app.<id>.localhost  |                               |
   |  -------------------------->  :8443  SNI relay picks tunnel   |
   |                               |  --- open conn over WS --->   bridge
   |                               |                               |  TLS handshake
   |                               |     <== encrypted bytes ==>   |  (blind to server)
   |                               |                               |
   |                               |                          local app :4096
```

与上游服务端的差异：用 SQLite 替代 MySQL，基于 Docker 部署。支持
ACME 签发（`ISSUER=acme`，RFC 8555 + DNS-01）——见
[docs/acme.zh-CN.md](docs/acme.zh-CN.md)；其中 Cloudflare DNS provider
按上游实现逐行编写，但尚未用真实凭证验证过。

## 特性

- **blind-TLS 隧道**，与官方客户端完全互操作：HTTP API 供应、
  local CA 证书签发、每个客户端会话一条 bridge WebSocket。
- **标准 ACME 签发**（`ISSUER=acme`，RFC 8555，DNS-01）：支持
  Let's Encrypt、ZeroSSL 及其他合规 CA；签发任务持久化、重启后
  续跑、自动续期；内置 DNS provider（Cloudflare、DNSPod、阿里云、
  Route 53、华为云、exec、challtestsrv）。
- **本地测试 CA**（`ISSUER=local`）：开发用，零配置、即签即用。
- **Web 管理控制台**：账户登录（admin/operator/viewer）、纯浏览器
  的 setup 与 reconfigure 向导、仪表盘、隧道操作、签发任务、JSONL
  导出、日志环形缓冲与实时监控——支持英文与简体中文。
- **生产级细节**：限流、背压预算、空闲/半关闭超时、trusted proxy
  处理、SQLite 在线备份、只向前推进的 schema 迁移。
- **与上游的差异**：SQLite（纯 Go，禁用 CGO）替代 MySQL；基于
  Docker 的开发与部署；用 Web 管理控制台替代上游的 admin API 与
  export。无 mesh（多区域）、analytics、官网；ingress 不支持
  PROXY protocol（路由仍支持客户端侧 `--proxy-protocol`）。

## 快速开始

**TL;DR：三条命令加一个浏览器向导即可跑起来 —— 见[选择你的部署路径](docs/deploy.zh-CN.md)。**

```sh
docker compose up -d server
curl http://localhost:8080/health
```

compose 文件会从项目根目录的 `.env` 文件插值读取全部配置变量（模板：
[`.env.example`](.env.example)；`docker compose config` 可预览解析
结果）——见[部署 › 用 Docker Compose 与 .env 自托管](docs/deploy.zh-CN.md)。
这是跳过 setup 向导的高级路径：不写 `.env`（或保持全空），配置就由
向导（`http://<host>:9090/setup`）决定。

把官方 CLI（来自上游仓库）指向服务端，并将本机 4096 端口上的应用
暴露出去：

```sh
export OPENTUNNEL_API=http://localhost:8080
opentunnel --ca-cert data/local-ca.pem route add 4096
```

CLI 会打印路由 URL `https://<route>.<id>.localhost:8443`。多数系统
会把 `*.localhost` 解析到 loopback，因此访客无需任何 DNS 配置即可
访问：

```sh
curl --resolve '<route>.<id>.localhost:8443:127.0.0.1' \
  --cacert data/local-ca.pem \
  https://<route>.<id>.localhost:8443/
```

把本地应用暴露出去：安装官方 CLI、指向你的服务器（CA 信任、企业
代理）、管理路由、PROXY protocol、TypeScript SDK，以及在 OpenCode
会话中使用——见 [docs/using.zh-CN.md](docs/using.zh-CN.md)。

## 文档

本文档亦有网站版本：<https://springeye.github.io/opentunnel-go/>

VPS/NAS 生产部署只需三条命令和一个浏览器向导——见
[选择你的部署路径](docs/deploy.zh-CN.md)。家宽 NAS 上注意：运营商
普遍封锁入站 80/443/8080，所以服务器**永久**跑在 **8443**，分享出
去的每个 URL 都必须带 `:8443`——
[为什么链接需要 :8443](docs/deploy-nas.zh-CN.md#为什么链接需要-8443)。

| 文档 | 内容 |
| --- | --- |
| [docs/configuration.zh-CN.md](docs/configuration.zh-CN.md) | 全部环境变量、默认值与含义 |
| [docs/acme.zh-CN.md](docs/acme.zh-CN.md) | 标准 ACME 签发、DNS provider、CSR 要求、已知兼容 CA |
| [docs/admin-console.zh-CN.md](docs/admin-console.zh-CN.md) | 账户、setup 向导、设置与重新配置、控制台各页面 |
| [docs/deploy.zh-CN.md](docs/deploy.zh-CN.md) | 选择你的部署路径（局域网试跑 / VPS / NAS），另含参考、运维与 FAQ |
| [docs/using.zh-CN.md](docs/using.zh-CN.md) | 客户端如何使用你的服务器：安装 CLI、指向你的服务器、路由、PROXY protocol、SDK、OpenCode |
| [CHANGELOG.md](CHANGELOG.md) | 版本历史 |
| [CONTRIBUTING.md](CONTRIBUTING.md) | 构建、测试、参与贡献 |
| [SECURITY.md](SECURITY.md) | 安全策略与漏洞报告 |
| [LICENSE](LICENSE) | MIT 许可证 |
| 上游 [`docs/protocol.md`](https://github.com/anomalyco/opentunnel/blob/dev/docs/protocol.md) | 线上协议（事实来源） |

## 互操作基线

- 官方 CLI：**v0.7.0**。
- 上游服务端：[`anomalyco/opentunnel`](https://github.com/anomalyco/opentunnel)
  dev 分支 HEAD `2a550bf`（2026-12-17）。
- 线上协议遵循上游 `docs/protocol.md`。上游 dev 分支变动后，应先
  重跑 `spec/` 中的一致性向量和下文的端到端冒烟，再声明互操作性。

## 端到端冒烟

`e2e/smoke.sh` 在容器里运行官方 Rust CLI（v0.7.0）对本服务端做冒烟：
创建隧道、attach、并经 visitor 路径取回 echo 页面。先下载 Linux x64
CLI 二进制（通过 `.gitignore` 不进 git）：

```sh
gh release download v0.7.0 -R anomalyco/opentunnel \
  -p 'opentunnel-linux-x64.tar.gz' -D e2e
tar -xzf e2e/opentunnel-linux-x64.tar.gz -C e2e
sh e2e/smoke.sh
```

标准 Go 命令同样可用（`go test ./...`、`go build`）；把工具链放进
容器运行只是可选方式——见 [CONTRIBUTING.md](CONTRIBUTING.md)。

## 许可证

MIT —— 见 [LICENSE](LICENSE)。
