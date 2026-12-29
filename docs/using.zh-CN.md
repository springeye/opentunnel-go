[English](using.md) | [简体中文](using.zh-CN.md)

# 客户端如何使用你的服务器

部署完成得到的是中继服务。要真正把一个应用暴露出去，还需要在应用所在
的机器上运行一个客户端：官方 CLI，或者在你自己的进程里使用
`@opentunnel/client` TypeScript SDK。

三个概念，快速回顾：

- **Tunnel（隧道）**——一个设备身份。客户端生成密钥对，服务器为其
  签发证书，隧道获得一个主机名（`<id>.<domain>`）。
- **Route（路由）**——主机名下的一个名字（`<route>.<id>.<domain>`），
  映射到你机器上的一个本地 `host:port` 目标。
- **本地 TLS 终结**——访客的 TLS 会话终结在**你的**机器上，私钥也在
  你手里。服务器只转发加密记录，永远看不到明文。

**警告：route URL 是能力 URL（capability URL），不是经过认证的
端点。**任何知道 URL 的人都能访问它背后的应用——隧道本身没有登录
环节。把每一个你打印出来或发到聊天里的 URL 都当作公开的：路由名用
不可猜测的随机名，给应用自己加一层认证，用完就删路由。

## 安装官方 CLI

```bash
curl -fsSL https://opentunnel.xyz/install | sh   # Linux 与 macOS
brew install anomalyco/tap/opentunnel               # macOS（Homebrew）
yay -S opentunnel-bin                                # Arch Linux（AUR）
npm install -g opentunnel                                   # npm 启动器包
cargo install opentunnel-cli                        # 源码编译，全平台
```

官方预编译二进制只发布 **Linux 与 macOS**（x64 / arm64）。没有官方
Windows 版本：Windows 用户请在 WSL 里安装，或用 Rust 工具链
`cargo install opentunnel-cli` 自行编译。

## 把 CLI 指向你的服务器

CLI 默认连官方托管服务 `opentunnel.xyz`。自建部署时，把
`OPENTUNNEL_API` 设为服务器的 API 地址——你部署的
`https://<域名>`；或局域网试用时 compose `serve` HTTP 模式下的
`http://<局域网IP>:8080`：

```bash
export OPENTUNNEL_API=https://tunnel.example.com
# 或局域网试用：
export OPENTUNNEL_API=http://192.168.1.10:8080
```

API 用的证书决定你是否还需要一步设置：

- **`ISSUER=local`**（默认的本地测试 CA）：API 和路由证书都由服务器
  的本地 CA 签发，任何系统默认都不信任它。让客户端指向这个 CA——
  它写在服务器数据库旁的 `data/local-ca.pem`；把这个文件拷到你
  的机器上：

  ```bash
  opentunnel --ca-cert /path/to/local-ca.pem route add 4096
  # 或一次性 export OPENTUNNEL_CA_CERT=/path/to/local-ca.pem
  ```

  `up` 和 `route add` 会把该文件一并注册进后台服务，重启后仍然
  信任这个 CA。

- **`ISSUER=acme`**：证书来自公共 CA（Let's Encrypt、ZeroSSL 等），
  所有客户端开箱即信，不需要 `--ca-cert`。

### 企业代理环境

如果你的机器经一台系统级已装好其 CA 的 TLS 检查代理上网，CLI 通过
操作系统信任库直接信任它——无需配置。设置 `SSL_CERT_FILE` /
`SSL_CERT_DIR` 则会替换系统信任库。

对不在系统信任库里的 CA，按上文传 `--ca-cert`（或
`OPENTUNNEL_CA_CERT`）指定 PEM 文件。HTTP 代理方面，CLI 依次遵循
`HTTPS_PROXY`（`https://` API）、`HTTP_PROXY`（`http://` API）、
`ALL_PROXY`，`NO_PROXY` 中的主机除外：

```bash
HTTPS_PROXY=http://user:pass@proxy.corp:3128 opentunnel up
```

仅支持 `http://` 与 `https://` 代理；SOCKS 代理会让隧道直接报错
停止。systemd / launchd 服务不继承你 shell 的环境变量——systemd
写进 `~/.config/environment.d/proxy.conf`，macOS 用
`launchctl setenv`，然后用 `opentunnel down && opentunnel up`
重启服务。

## 管理路由

```bash
opentunnel route add 3000                       # <随机名>.<主机名> → 127.0.0.1:3000
opentunnel route add 3000 --name api            # 改用 api.<主机名>
opentunnel route add 127.0.0.1:8080 --name @    # 主机名本身
opentunnel route remove api
opentunnel route list
opentunnel status                        # 隧道、路由与连接状态
opentunnel up                            # 只连接，不加路由
opentunnel down                          # 停止后台服务
opentunnel serve                         # 前台运行，用于容器与调试
opentunnel delete --yes                  # 永久删除隧道
```

`route add` 在需要时创建隧道、启动后台服务，并打印路由 URL。路由名
要么是 `@`（主机名本身），要么是单个全小写 DNS 标签——`api` 得到
`https://api.<id>.<domain>`。

对同一目标（或同一 `--name`）用不同选项再次 `route add` 会更新该
路由：在一条 PROXY protocol 路由之后再执行
`opentunnel route add 3000`，等于把头关掉。

每条命令都接受 `--profile <name>`（或 `OPENTUNNEL_PROFILE`），默认
`default` profile。一个 profile 就是一条隧道，所以一台设备一个 URL
是常态；使用 `@opentunnel/client` 的应用会往同一条隧道加
自己的路由。在有 systemd（Linux）或 launchd（macOS）的平台上，服务
会注册为登录自启的 `opentunnel-<profile>.service` /
`xyz.opentunnel.<profile>`；其他环境（如容器）里则以普通
后台进程运行，直到重启。服务带退避自动重连，几秒内应用路由变更，
并在证书续期时不掉线更换证书。服务日志可用 `opentunnel status`
查看。

文件与日志（XDG 布局；默认值为 `~/.config`、`~/.local/share`、
`~/.local/state`）：

```text
~/.config/opentunnel/<profile>.toml                 声明式路由配置，可提交
~/.local/share/opentunnel/<profile>/                身份与凭证——绝不提交
~/.local/state/opentunnel/<profile>/daemon.log      服务日志
~/.local/state/opentunnel/<profile>/last-error.json 最近一次失败，用于诊断
```

## PROXY protocol

```bash
opentunnel route add 3000 --proxy-protocol v2   # v1 或 v2
```

`--proxy-protocol` 在每条连接的数据之前写入一段 PROXY protocol 头，
携带访客的地址与端口，数据本身不变。适用于目标应用需要看到访客真实
IP（日志、限流、访问控制）且已配置为解析该头的场景。目标必须监听在
loopback 上；不解析该头的应用会把头当作数据前缀的乱码。

## TypeScript SDK

`@opentunnel/client` 在 Node、Bun 或 Deno 进程内做同样的事——
TLS 在你的进程里终结，无需独立二进制：

```ts
import { create } from "@opentunnel/client"

const client = create({ api: "https://tunnel.example.com" })
const connection = await client.tunnel.connect({
  routes: { api: "127.0.0.1:3000" },
})
console.log(connection.urls.api) // https://api.<id>.tunnel.example.com
```

`connect` 在桥接首次接入时 resolve，之后带退避自动重连，直到
`connection.close()`。`connection.setRoutes({ … })` 可在运行时修改
路由。`ISSUER=local` 时需要让运行时信任服务器的本地 CA（Node 用
`NODE_EXTRA_CA_CERTS=/path/to/local-ca.pem`）；企业代理相关内容见
SDK README。SDK 与 CLI 共享磁盘布局，一方创建的隧道另一方可以直接
使用。

## 在 OpenCode 会话里暴露开发服务器

你正在用 OpenCode 让 agent 开发一个带 dev server 的项目（比如跑在
5173 端口的 Vite），想把结果给别人看——同事，或你自己的手机。让
agent 执行：

1. **暴露端口**——agent 运行：

   ```bash
   OPENTUNNEL_API=https://tunnel.example.com \
   OPENTUNNEL_CA_CERT=/path/to/local-ca.pem \
   opentunnel route add 5173 --name preview
   ```

   （要不可猜测的随机路由就省略 `--name preview`；服务器用
   `ISSUER=acme` 时省略 `CA` 变量。）

2. **分享打印出的 URL**——命令会打印
   `https://preview.<id>.tunnel.example.com`。发给对方，或在手机上
   打开：它现在就是你的本地 dev server。

3. **结束后清理**——只要路由还在，URL 就一直有效，所以结束时让
   agent 执行：

   ```bash
   opentunnel route remove preview
   ```

**警告：dev server 此刻已经暴露在公网上。**任何持有 URL 的人都能
使用它——包括各类框架的 HMR websocket 和 dev server 暴露的调试
端点。优先用随机路由名，控制会话时长，结束后务必 `route remove`。

## 配对 OpenCode Web UI 与 app（`opencode pair`）

上一节暴露的是**一个端口**，给别人看结果；配对暴露的是 **OpenCode
agent 本身**：`opencode pair` 打印一条一次性链接（单次有效，5 分钟
过期），把浏览器或 OpenCode app 连接到你机器上运行的 OpenCode
server。浏览器打开链接即以会话 Cookie 登录并加载 Web UI；app 通过
扫二维码、或把链接粘贴到 server 地址栏完成配对。配对会话保持登录，
直到你修改服务端密码（Cookie 本身 400 天过期）。

**本地配对。** server 默认只监听 localhost——Windows 默认端口
**28894**（macOS、Linux 与 WSL 为 49374）；`opencode service status`
打印当前地址。走 SSH 时先用 `ssh -L` 转发端口，再在本地打开打印的
链接：

```bash
opencode pair
```

本地使用时通过 `opencode service set hostname/port/password/cors` 调整
server；不想用会话托管的服务时，`opencode serve` 可以独立前台运行。

**经自建服务器远程配对。** `opencode pair --remote` 走远程地址配对，
可以从任意地点连接你的 agent。默认走公共中继 `opentunnel.xyz`；要
用自己的 OpenTunnel 服务器，必须在**两处**设置 `OPENTUNNEL_API`——
配对时从你的 shell 建隧道，后台 server 也要连接它：

```bash
opencode service set env OPENTUNNEL_API https://tunnel.example.com
OPENTUNNEL_API=https://tunnel.example.com opencode pair --remote
```

- 首次 `--remote` 会弹确认（"将把你的 OpenCode server 暴露到公网；
  流量端到端加密；连接需要服务端密码"）。非交互终端必须加 `--yes`。
- **NAS 等非标端口部署：打印的配对链接要手动补 `:8443`**——与路由
  URL 同一规则，见[非标端口（NAS 部署）](#非标端口nas-部署)。也可以
  不手动补：隧道在线后用 `pair --url` 可打出带端口的新链接和能扫的
  二维码——见[提示：获取带端口的新配对链接](#提示获取带端口的新配对链接)。
- 一台设备只保留一条隧道，且绑定在创建它的中继上。换中继前先清理
  旧身份——见[切换中继](#切换中继)。
- 关闭远程访问：`opencode service set remote false`。

最后，如果你的 OpenCode server 挂在反向代理后面、或可以通过其他
公网 HTTP(S) 地址访问，`opencode pair --url <url>` 会让打印的配对
链接改用该地址。

### 切换中继

`opencode pair --remote` 创建并持久化的客户端身份（位于
`~/.local/share/opentunnel/default/`——Windows 路径同构）**不
记录它属于哪个中继**。带着这份旧身份对另一个中继跑 `pair --remote`
，它会在新中继上查询一条不存在的隧道：后台服务每 30 秒重试一次
`TunnelNotFoundError`（`opencode.log` 里 `role=server` 的特征日志：
"remote access tunnel unavailable; retrying …"），直到 shell 侧报
`Error: Timed out waiting for the remote tunnel`。所以换中继前，先
清掉绑定旧中继的身份：

1. 官方方式：`OPENTUNNEL_API` 指向**旧**中继（不设即公共中继），跑
   `opentunnel delete --yes`——删除隧道并清理本地身份。
2. 本机没有 CLI 时（Windows 未装）：把
   `~/.local/share/opentunnel/default` 目录改名备份——例如
   `default.old-<中继名>`——可随时改回来回滚。确认不再需要后再删。
3. **两处**都指向新中继：`opencode service set env OPENTUNNEL_API
   https://new-relay.example.com:8443`，然后 `opencode service
   start`（`set` 会停服务；不 `start` 改动不生效），并在**同一个
   终端**里带同样的 `OPENTUNNEL_API` 前缀跑 pair 命令。
4. 重新 `opencode pair --remote`。

留在旧中继上的隧道无害：没有东西连接它，设备在旧中继侧只是显示
offline，证书到期自动消失。

### 切回官方中继

同样的三步反着做——「删旧隧道（可选）→ 对齐两处 `OPENTUNNEL_API`
→ 重新 pair」——双向通用，无论切到自建还是切回官方 `opentunnel.xyz`：

1. 删掉自建中继上的隧道：`OPENTUNNEL_API` 指向你的服务器（例如
   `https://tunnel.example.com:8443`）跑 `opentunnel delete --yes`。
   没装 CLI？跳过——留在自建服务器上的隧道无害（无客户端连接即
   offline，证书 90 天过期自动消失）。
2. 清掉服务 env 覆盖：`opencode service set env OPENTUNNEL_API ""`
   （空值 = 回落官方中继），然后 `opencode service start`。
3. **全新终端**（确保 shell 无 `OPENTUNNEL_API` 残留：PowerShell 用
   `Remove-Item Env:OPENTUNNEL_API`），跑 `opencode pair --remote
   --yes`——隧道恢复建在 `opentunnel.xyz`。

若报 "Tunnel not found"，说明本地身份仍粘在旧中继上：
`opencode service set remote false`，把
`~/.local/share/opentunnel/default` 目录改名备份，再跑一次
pair 全新建隧道。上文 `--url` 覆盖与 NAS `:8443` 注意事项在这里同
样适用。

### 排障：Timed out waiting for the remote tunnel

按重要性排序：

1. **两处 `OPENTUNNEL_API` 指的是同一个中继吗？** 配对从你的 shell
   建隧道，后台服务连接它。两处指向不同中继时，隧道建在一边、服
   务在另一边找——目标服务器日志零反应。修法：`opencode service
   set env OPENTUNNEL_API …`、`opencode service start`（`set` 会停
   服务——`start` 不是可选的），并在**同一个终端**用 `echo
   $env:OPENTUNNEL_API`（PowerShell）确认非空后再跑 `pair --remote`。
2. **首次证书签发可能超过 pair 的耐心。** 签发在服务端后台继续完
   成——**再跑一次** `opencode pair --remote` 即可：身份已持久化、
   证书已 ready，第二次秒连。
3. **机器 IPv6 不通：** 给后台服务配代理——`opencode service set
   env HTTPS_PROXY http://127.0.0.1:7897`，再加 `opencode service
   set env NO_PROXY localhost,127.0.0.1`，然后 `opencode service
   start`（错误信息自带的官方建议）。
4. **看证据：** 加 `--print-logs --log-level debug` 运行，并查
   `opencode.log`（`role=server` 条目）。类似"remote access tunnel
   unavailable; retrying … TunnelNotFoundError"的日志每约 30 秒一
   次，说明身份与中继不匹配——回到[切换中继](#切换中继)。

## 非标端口（NAS 部署）

在 NAS 上，80 和 443 通常被厂商自己的面板占用，所以服务器按默认
的非标端口运行：**8443**（TLS 中继与 API 同端口）和 **9090**（管理
台）。注意这不只是顺手的选择：运营商普遍封锁家宽入站 80/443/8080，
所以在家宽 NAS 上 8443 是**永久**形态，不是临时变通。同理，配对
二维码（编码的是不带端口的链接）在那种环境下必然扫不了——把带
`:8443` 的完整地址手动输进 app。服务器端的 NAS 部署见 [NAS 部署](deploy-nas.zh-CN.md)；本节
只讲客户端侧的变化。

- **`OPENTUNNEL_API` 必须带端口。** prod compose（单端口模式）用
  `export OPENTUNNEL_API=https://tunnel.example.com:8443`；局域网
  `serve` 试用用 `export OPENTUNNEL_API=http://192.168.1.10:8080`。
- **CLI 打印的 URL 不含端口。** `route add` 打印的是
  `https://<route>.<id>.tunnel.example.com`——用浏览器打开或分享
  之前，手动补上 `:8443`（例如
  `https://e2e.<id>.tunnel.example.com:8443/`）。OpenCode
  `pair --remote` 打印的配对链接同理需要手动补端口。
- **CA 信任路径不变。** `ISSUER=local` 时照旧把
  `--ca-cert` / `OPENTUNNEL_CA_CERT` 指向服务器的
  `data/local-ca.pem`；`ISSUER=acme` 时浏览器与 CLI 自动信任证书。
- **远程访问只需一条路由器转发**：WAN `8443` → NAS `8443`。绝不
  把 `9090` 转发到公网——管理台只从局域网或 SSH 隧道访问。纯局域
  网使用完全不需要转发。
- `--proxy-protocol` 路由的一个注意点：客户端写给你应用的头里，目
  的端口按上游协议的 443 语义记录，在非标 relay 端口下它与访客实
  际拨号的 `:8443` 不一致（背景见
  [部署参考](deploy-reference.zh-CN.md#ingress-上的-proxy-protocol)）。

### 提示：获取带端口的新配对链接

给每条打印出来的链接手动补 `:8443` 固然可行，但配对链接有一个更
优雅的做法——已在真实 NAS 部署上用 `opencode` CLI 实测验证：

1. 先跑 `opencode pair --remote --yes` 完成配置与首次配对，隧道随
   之上线。（若首次证书签发超过 pair 的耐心，签发会在服务端后台继
   续完成——再跑一次即可。）
2. 隧道在线后，跑
   `opencode pair --url https://<route>.<id>.<domain>:8443`（**带**
   端口的完整隧道基址）。它会复用在线隧道，打印**带端口的新一次性
   配对链接**，并附上编码同一带端口地址的可扫二维码——扫码配对从
   此可用。

## 另见

- **[FAQ](./faq.md)**——含客户端侧问题
- **[部署参考](./deploy-reference.md)**——服务器全部环境变量，包括
  `OPENTUNNEL_DOMAIN`、`HTTP_LISTEN`、`HTTP_MODE`
- **[运维手册](./operations.md)**——备份、升级、重新配置、账号
- 上游客户端文档：[上游仓库](https://github.com/anomalyco/opentunnel)
  中 CLI 与 SDK 的 README 仍是客户端行为的权威来源。
