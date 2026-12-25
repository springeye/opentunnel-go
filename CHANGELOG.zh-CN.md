# 更新日志

本文件记录本项目的所有重要变更。

格式基于 [Keep a Changelog](https://keepachangelog.com/en/1.1.0/)，
版本号遵循 [语义化版本](https://semver.org/spec/v2.0.0.html)。

## [Unreleased]

### 变更

- 部署指南重构为按任务划分的路径页（局域网 / VPS / NAS），并把参
  考手册与运维手册拆分为独立文档。

## [1.0.0] - 2026-12-24

首个发布版本：上游 blind-TLS 隧道服务端的单二进制 Go 重实现，与官方客户端完全互操作。

### 新增

- **HTTP API 与隧道管理**
  - 隧道 CRUD API，支持证书绑定与统一的错误契约，已通过上游兼容性向量验证。
  - 使用 SQLite 存储（纯 Go，禁用 CGO）替代上游的 MySQL，附在线备份/恢复脚本，以及包含 schema 迁移说明的升级与回滚文档。

- **Bridge WebSocket**
  - 控制与数据帧（`attach`、`ping`、`open`、`end`、`reset`），带帧大小限制与 visitor 管线，已通过上游 control/frame 向量验证。

- **SNI 中继与证书签发**
  - TLS ClientHello SNI 解析器，以及监听 `:8443` 的 SNI 中继。
  - 用于自签名运行的本地 CA 签发器：证书自动签名、续期并推进到 `ready` 状态；CA 证书写入客户端可获取的位置。
  - `HTTP_MODE=redirect`：明文 HTTP 监听器应答 `/health`，其余请求 301 跳转到 HTTPS。

- **标准 ACME 签发（RFC 8555）**
  - 完整的 ACME 客户端，支持 DNS-01 挑战与持久化、可重试的证书任务（瞬时失败按指数退避重试；签发失败后自动重新请求服务端证书）。
  - 内置 DNS 提供商：DNSPod、阿里云、Route 53、华为云、Cloudflare、通用 `exec` 钩子，以及用于测试的 `challtestsrv`。
  - 基于 Pebble 的端到端 ACME 测试（含外部账户绑定），并在 CI 中运行。
  - 管理控制台内置 CA 预设：Let's Encrypt（生产与 staging）、通过外部账户绑定的 ZeroSSL、Google Trust Services、SSL.com，以及自定义 ACME 目录。

- **限流、背压与连接治理**
  - 按客户端地址的创建限流（IPv6 按 /64 聚合）、按隧道的签发限流，以及待处理证书任务过多时的 503 签发积压保护。
  - 缓冲字节背压预算、空闲超时与半关闭超时。

- **Web 管理控制台**
  - 账户认证，三种角色（admin、operator、viewer），密码使用 PBKDF2 哈希存储；首次访问的设置向导写入配置文件并重启服务。
  - 仪表盘（实时计数器）、隧道查看与操作、自动刷新的证书任务、数据导出、内存日志环与实时监控，以及管理员操作的审计日志。
  - 国际化（英文与简体中文），支持 cookie/header 语言切换；重新设计的 UI 外壳，对未授权角色隐藏受角色限制的操作。
  - 设置页：配置摘要与手动重签服务端证书；重配置向导支持预填、保留为空的凭证合并，以及域名变更警告。
  - 增强的任务列表：目录与域名列、CA 环境徽章、完成任务过期、相对时间、可展开的完整详情行；隧道详情页展示对应的证书信息块。

- **部署与互操作**
  - 多阶段 Dockerfile，开发与加固生产（redirect 模式、管理控制台独立端口）的 compose 文件，以及生产部署指南。
  - 针对官方客户端 CLI 的端到端冒烟测试。
- 管理控制台备份页：一键在线快照（VACUUM INTO）、浏览器下载、自动保留最近 5 份（仅 admin）。
- Settings 页新增"关于"块：显示应用版本与数据库 schema 版本，并提供"检查新版本"按钮（尽力而为查询 GitHub releases API）。

### 变更

- 存储使用 SQLite 替代上游的 MySQL；磁盘 schema 带版本号，启动时向前迁移。

### 安全

- 密码使用 PBKDF2 存储；静态管理员 token 已被账户认证取代，并提供 `reset user` CLI 用于密码恢复。
- 管理操作记录到审计日志。
- 限流保护隧道创建与证书签发免遭滥用。

[1.0.0]: https://github.com/springeye/opentunnel-go/releases/tag/v1.0.0
