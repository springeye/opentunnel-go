[English](admin-console.md) | 简体中文

# 管理控制台

服务端自带一个小型 Web 管理控制台，运行在独立端口。`ADMIN_LISTEN`
默认为 `off`，此时控制台完全不存在——没有监听器、没有路由。生产
compose 默认开启并发布 `:9090`；开发 compose 默认关闭：

```sh
ADMIN_LISTEN=:9090 ./opentunnel-server
```

## 界面截图

以下截图由一次性的演示环境生成，全部为合成数据
（`tunnel.example.com`、`admin@example.com`）；可用
`website/screenshot.sh` 重新生成。

![仪表盘](/screenshots/dashboard.png)
*仪表盘——隧道列表与流量卡片。*

![新建隧道](/screenshots/tunnels.png)
*新建隧道：服务端分配随机主机名与一次性 token。*

![隧道详情](/screenshots/tunnel-detail.png)
*隧道详情——证书状态、连接 token 与操作。*

![任务](/screenshots/jobs.png)
*证书签发与续期任务。*

![设置](/screenshots/settings.png)
*设置——服务器证书、域名与 CA 环境。*

![备份](/screenshots/backups.png)
*备份——导出与恢复服务端数据。*

## 账户与 setup 向导

控制台没有共享 token，而是用**用户名 + password** 的账户登录
（PBKDF2-HMAC-SHA256，210k 轮，随机盐；password最短 8 位），分三种
角色：

| 角色 | 权限 |
| --- | --- |
| `admin` | 全部权限，包括创建和删除账户 |
| `operator` | 创建/删除/续期隧道；查看仪表盘、任务、日志、实时监控、导出 |
| `viewer` | 只读（仪表盘、任务、日志、实时监控、导出） |

首次访问：当**账户数为零**时，所有控制台页面都会重定向到
`/setup`，在那里创建第一个账户——它即成为 `admin`。此后 `/setup`
永久关闭（404），除非把所有账户都删掉。

紧跟账户步骤之后，**setup 向导**会收集（面向纯浏览器的 NAS/面板
部署，无需 shell）：

1. 公网域名，
2. DNS provider（cloudflare / dnspod / aliyun / route53 / huawei /
   exec）及其凭证字段（按 provider 分别显示），
3. ACME 联系邮箱，
4. 确认摘要。

四步进度指示器显示当前步骤与已完成项；提交按钮在请求期间显示
spinner；校验错误连同原因内联显示。

Apply 会写入 `data/config.json`（权限 0600），随后服务端用新配置
**重新执行自身**；apply 页面随后实时跟踪进度（配置已保存 → 重启中
→ 签发中 → 已签发，轮询 `/setup/status/json`；重启造成的空窗期内
会持续重试并明示状态，而不是白屏），公网的 `/setup/status` 页面会
持续报告证书状态直到就绪（含有效期）。选择 "Skip" 则保留不安全的
本地测试 CA——`local` 零配置，从不使用向导。

在 Docker Compose 下，`docker-compose.yml` 从 shell 透传
`ADMIN_LISTEN`（默认关闭；pwsh：`$env:ADMIN_LISTEN=":9090"`）；生产
compose 默认开启并发布 9090。

登录地址为 `http://<host>:9090/login`。会话是随机 HttpOnly
`SameSite=Lax` cookie，由内存表支撑（24 小时滑动过期）；每个表单
携带会话级 CSRF token，所有响应带 `X-Frame-Options: DENY`、
`X-Content-Type-Options: nosniff` 和 `Cache-Control: no-store`。

## 界面语言与外观

控制台支持**英文与简体中文**，默认中文。通过页面头部的 中文 /
English 控件切换（存于 `admin_lang` cookie）。所有页面共享同一套
设计系统（侧边栏导航、卡片、语义化状态徽章——绿色 ready/online、
amber issuing/pending、红色 failed——以及内联告警）。当前角色无法
执行的操作根本不渲染。写操作以 toast 回馈（绿色成功、红色失败并
附原因），忙碌按钮显示 spinner；jobs 页面在打开期间每隔几秒自动
刷新。

## Settings、重签与重新配置

**Settings** 页面（`/settings`，仅 admin 可见——operator 与 viewer
既看不到导航项也打不开页面）展示生效配置：公网域名、issuer 模式、
证书颁发机构（production/staging 徽章）、DNS provider、已存服务端
证书及其有效期，以及启动时是否应用了 `config.json`。页面顶部的
**关于** 块显示服务端版本（发布构建时打上标签；源码构建显示
`dev`）与数据库 schema 版本，旁边是 **检查新版本** 按钮：它向
GitHub 的 releases API 查询最新发布版本，回答"已是最新版本"、
带发布链接的新版本提示，或失败文案。该检查是**尽力而为**——
离线或受限网络下会失败（成功结果缓存一小时复用）。按钮只做
提示；升级动作仍在服务器上执行（见运维手册
[升级与回滚](operations.zh-CN.md#升级与回滚)）。提供两个
操作：

- **立即重签证书** —— 通过任务队列为 API 域名签发新证书
  （`POST /settings/reissue`，写入审计）。当前证书持续服务，直到
  任务完成时新证书安装到位，因此重签不会中断服务。需要
  `ISSUER=acme`（本地测试 CA 与显式证书文件没有可重签的对象）；
  任务已在途时再次触发会返回 "already pending"。
- **重新配置服务端** —— 与首次 setup 相同的四步向导，位于
  `/reconfigure`，预填当前 `config.json` 的值。凭证字段从不回显：
  已配置的显示 "already configured — leave empty to keep"，空提交
  保留已存值。Apply 重写配置文件（向导不收集的条目如
  `admin_listen` 原样保留）、记录审计、重启服务端；进度页面——这
  次是 admin 门控的，重启后重新登录会直接落回该页——按同样的
  saved → restarting → issuing → ready/failed 状态推进。

证书颁发机构步骤用 **CA 预设下拉框**取代了原先的 staging 复选框：

| 预设 | 写入内容 |
| --- | --- |
| Let's Encrypt (production) — 默认 | 清空 `acme_url` / EAB |
| Let's Encrypt (staging — test) | `acme_url` = LE staging directory |
| Google Trust Services (production) | `acme_url` = GTS 生产 ACME directory（自动填好）；需填 **EAB 字段组**——凭证可经 `gcloud publicca`（Public CAs）免费获取 |
| Google Trust Services (test) | `acme_url` = GTS 测试 ACME directory（自动填好）；同样需要 EAB |
| ZeroSSL | `acme_url` = ZeroSSL 的 ACME directory（自动填好），需填 **EAB Key ID** + **EAB HMAC key**（在 ZeroSSL 控制台 Dashboard → Developers → ACME 生成） |
| SSL.com | `acme_url` = SSL.com 的 ACME directory（自动填好）；需填 EAB 字段组（付费 CA） |
| Custom | 自定义 `acme_url`（https://），EAB 可选 |

所有需要 external account binding 的预设（ZeroSSL、两个 Google
Trust Services 预设、SSL.com）共用同一组 EAB 字段，各自显示对应
的提示。

切换 CA 会在重启时向新 directory 重新注册 ACME 账户（ACME 账户按
directory 区分；账户密钥复用，注册步骤从不跳过）。已有证书仍然
有效，但续期从此走新 CA。

修改**域名**是向导在确认页明确警告的单向门：隧道位于
`<random>.<domain>` 之下，换新域名会使所有既有隧道主机名及其 DNS
记录失效——之后客户端必须重新创建隧道。

## 备份

**备份** 页面（`/backups`，仅 admin）提供一键在线备份 SQLite
数据库：**创建备份** 执行 `VACUUM INTO`——即使服务端正在写入也能
得到一致性快照——写入
`data/backups/<UTC时间戳>-opentunnel.db`，返回文件名，
并列出所有快照（文件名、大小、创建时间），每行附 **下载**
链接，可通过浏览器把文件带离服务器。保留策略自动执行：最多保留
最近 **5** 份备份，创建新备份时删除最旧的一份。该目录位于数据库
旁边、`data/` bind mount 之内，快照与其余数据一样持久化。
**恢复** 请按
[运维手册](operations.zh-CN.md#备份与恢复) 的"备份与恢复"操作——停
服务端、用快照替换 `data/opentunnel.db`、删除残留的
WAL 边车文件后重新启动。

## 账户管理

admin 在 `/users` 页面管理 operator/viewer 账户（无开放注册）。
忘了 admin password？在容器内使用 CLI（NAS 面板通常有"容器命令"
输入框）：

```sh
opentunnel-server reset user                # 列出账户
opentunnel-server reset user -yes admin     # 删除一个账户
opentunnel-server reset user -all -yes      # 全部删除：向导重新打开
```

账户清零后，下次访问控制台会打开 setup 向导，第一个注册者即成为
新的 admin。该命令与 SQLite 存储安全共存（WAL + busy timeout），
但先停服务端（`docker compose stop server`）是最干净的做法。

<!-- screenshot: placeholder — dashboard at / with the tunnel table and top cards -->

## 功能一览

- **仪表盘**（`/`）：每条隧道一行——主机名、实时状态、证书状态
  徽章（challenge / issuing / renewing / ready / failed）及 ready
  后的有效期、bridge 在线标志、已认领的路由、创建与最近连接时间
  ——外加顶部卡片（在线隧道数、活动连接数、待处理任务数、限流
  事件数）。
- **隧道页**（`/tunnel/{id}`）：证书详情（ID、状态、链摘要与有效
  期）、CSR 标识、该隧道存活的 bridge 会话与被承载的连接（含双向
  字节计数）、原始记录 JSON，以及操作 **Renew now**（强制用已存
  CSR 续签一次——`ISSUER=local` 下进程内直接重签，`acme` 下创建
  `renew` 任务）和 **Delete**（二次确认页；软删除隧道并关闭其存活
  bridge，行为与 API 的 `DELETE` 一致）。
- **创建**（`/tunnels/new`）：与 API 的 `POST /api/tunnel` 同一
  逻辑；token 只在成功页显示**一次**。
- **任务**（`/jobs`）：持久化签发任务——以证书域名开头（服务端
  任务为 API 域名），每行带签发时所对 CA 环境的徽章
  （production / staging / ZeroSSL / custom，记录在任务行上）、签
  发完成后的证书有效期，以及以相对时间显示的下一次重试。点击行
  展开完整错误、精确时间戳（创建 / 最近尝试 / 下次重试）、证书
  ID、隧道 ID 与尝试次数。页面在打开期间每隔几秒自动刷新。隧道
  详情页通过共享的详情块展示同一份证书信息。
- **备份**（`/backups`）：上文所述的一键在线快照——创建、列表、
  下载、保留最近 5 份。
- **导出**（`/export`）：全部存储记录以 JSONL 导出——与上游 admin
  export 相同的形状，每行一个 `StoredTunnel`——以附件下载。
- **日志**（`/logs`）：内存环形缓冲（`LOG_RING_LEVEL` 起记录，
  默认 info，容量 1000 条），支持级别过滤与增量 tail。stderr 日志
  的 `LOG_LEVEL`/`LOG_FORMAT` 不受影响；环形缓冲是旁路订阅。
- **实时**（`/live`）：活动连接数与吞吐（bytes/s）的每秒曲线，以
  及承载字节、连接开/关、按原因分类的重置（客户端 I/O、visitor
  停滞、空闲超时、backlog）和任务结果的计数器。

请对该端口做好防火墙：账户是互联网与隧道管理之间唯一的屏障。控
制台本身以明文 HTTP 提供——正式部署请放在 TLS 终结的反向代理
之后。
