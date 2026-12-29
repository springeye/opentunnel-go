[English](deploy-reference.md) | 简体中文

# 部署参考

任务页（[局域网](deploy-lan.zh-CN.md)、[VPS](deploy-vps.zh-CN.md)、
[NAS](deploy-nas.zh-CN.md)）覆盖上手部署。本页收编背景知识与较
少用到的形态：端口、反代、NAT、Cloudflare、DNS 凭据、镜像与环
境变量配置。

## 端口一览

| 端口 | 用途 | 对外发布？ | 说明 |
| --- | --- | --- | --- |
| 8443（`TLS_LISTEN`） | 访客 TLS relay，**同时也是**公网 HTTPS API + bridge WebSocket | **是** | SNI relay 自身用 API 域名证书终结 TLS，并转发隧道流量；客户端与访客的全部流量都从这里进 |
| 9090（`ADMIN_LISTEN`） | 管理控制台（登录、setup 向导） | **是**（做好防火墙，或在 override 里只绑 localhost） | 明文 HTTP——若可从网络访问，请在前面加 TLS 终结代理 |
| 8080（`HTTP_LISTEN`） | 明文 API | **否**（仅容器内部；healthcheck 用） | 生产 compose 不发布该端口，且 `HTTP_MODE=redirect`。客户端**不需要**它：设置 `OPENTUNNEL_API=https://tunnel.example.com`（或 `https://tunnel.example.com:8443`）——官方 CLI/SDK 经 `TLS_LISTEN` 用 API 域名证书访问 API 与 bridge |

因此整个公网暴露面就是两个端口：访客/客户端端口（8443）和控制台
（9090）。

## 有反代（SNI 透传）

适用于反向代理（nginx/Traefik/Caddy）已为其他服务占用 443 的
情况。

**工作原理——先读这段。** 反代只按 ClientHello 里的 SNI 主机名做
TCP 分流；**绝不能终结隧道流量的 TLS**。blind TLS 要求访客的 TLS
会话原样到达客户端机器——客户端持有证书私钥并在本地终结 TLS，
服务端只看裸 ClientHello 来路由。相比之下，API 域名的 TLS 由本服
务端自己终结（用它的 ACME 证书），因此反代也不需要管任何隧道相
关证书。

> **警告——不受支持的做法：**把隧道域名挂在 TLS 终结型反代之后
> （带证书的普通 nginx `server` 块、Traefik HTTP router、Caddy
> 自动 HTTPS）无法工作。TLS 在反代终结后，客户端机器永远看不到
> 属于它私钥的那个会话——握手失败，或 blind TLS 语义完全丢失。

### 最小配置

nginx（stream 块，需要 `stream_ssl_preread_module`）——API 域名
与隧道主机名都原样转发到 relay：

```nginx
stream {
  map $ssl_preread_server_name $backend {
    tunnel.example.com      127.0.0.1:8443;   # API 域名
    *.tunnel.example.com    127.0.0.1:8443;   # 隧道主机名
  }
  server {
    listen 443;
    ssl_preread on;
    proxy_pass $backend;
  }
}
```

Traefik（TCP entrypoint + SNI 路由）：

```yaml
## 静态配置（traefik.yml）
entryPoints:
  tunnel:
    address: ":443"
## 动态配置
tcp:
  routers:
    tunnel:
      rule: "HostSNI(`tunnel.example.com`) || HostSNIRegexp(`^.+\\.tunnel\\.example\\.com$`)"
      entryPoints: ["tunnel"]
      service: tunnel
  services:
    tunnel:
      loadBalancer:
        servers:
          - address: "127.0.0.1:8443"
```

其余服务维持现有的 TLS 终结；只有匹配隧道域名的名称原样透传。
访客 URL 变成干净的 `https://<route>.<id>.tunnel.example.com`（无
端口后缀），CLI 用 `OPENTUNNEL_API=https://tunnel.example.com`。

### 限流注意点

透传后服务端看到的 TCP 对端是**反代的地址**，因此按客户端地址的
创建限流（`CREATE_RATE_PER_HOUR`）实际上把所有访客算成一个来源。
`TRUSTED_PROXY_RANGES` 在这里帮不上忙：`CF-Connecting-IP` 机制依
赖可信代理改写 HTTP 头，而透传代理按设计从不碰流量（也不可能
碰——请求住在反代不终结的 TLS 里）。要么调高/关闭
`CREATE_RATE_PER_HOUR`，要么接受创建限流退化为全局而非按客户端。

### 透传反代下的管理台

9090 照常保持防火墙收敛或走 SSH 隧道。另一种做法——与隧道流量
不同——是让控制台挂在反代的 **HTTP** 层、由反代终结其前的
TLS：控制台本身就是明文 HTTP，所以为 `admin.example.com` →
`127.0.0.1:9090` 建 TLS 终结路由是合法的。禁令只针对 8443 上的
隧道/API 流量。

### 透传下的日常操作

与直连路径相同，只有两处差异：URL 与 `OPENTUNNEL_API` 去掉
`:8443` 后缀；证书签发需要反代在线（它在 ACME 可达的 API 域名前
面）。其余照旧：`route add` 建隧道、访客打开打印的 URL、续期自
动、配置改动走 Settings 向导（[operations.zh-CN.md](operations.zh-CN.md)）。

## Docker 透传

想把隧道域名放上 443 的机器，推荐用 Docker 跑 SNI 透传——仓库
已经内置现成的栈：
[`docker-compose.passthrough.yml`](https://github.com/springeye/opentunnel-go/blob/main/docker-compose.passthrough.yml)
与配套的
[`nginx-passthrough.conf`](https://github.com/springeye/opentunnel-go/blob/main/nginx-passthrough.conf)。
把两个文件下载到同一个空目录（把 conf 里的 `tunnel.example.com`
占位符改成你的域名）并启动：

```sh
curl -O https://raw.githubusercontent.com/springeye/opentunnel-go/main/docker-compose.passthrough.yml
curl -O https://raw.githubusercontent.com/springeye/opentunnel-go/main/nginx-passthrough.conf
# 把 nginx-passthrough.conf 里的 tunnel.example.com 改成你的域名
docker compose -f docker-compose.passthrough.yml up -d
```

conf 就是上文路径二的 `stream` 块（`tunnel.example.com` 与
`*.tunnel.example.com` 的 SNI 路由 → `127.0.0.1:8443`）；Traefik
TCP 路由是上文给出的另一种方式。该栈独立运行——**不要**通过多个
`-f` 参数与 `docker-compose.prod.yml` 叠加，把它作为独立项目运行
（见透传 compose 文件的头部注释）。host 网络最简单；Traefik 容器
配 `:443` TCP entrypoint 效果相同。

## 路由器端口转发：要不要做？（NAS）

**要公网访问：必须做（Required）。** 家用 NAS 在 NAT 后面，没有
端口转发外网就不可达。按形态给出映射规则：

| 形态 | 路由器规则 | 保持内网 |
| --- | --- | --- |
| 直连（默认） | **WAN 8443 → NAS 8443** | 9090（管理台）——**绝不**映射到公网；从局域网或 SSH 隧道访问 |
| SNI 透传 | **WAN 443 → NAS 443**（指向透传容器） | 8443 在 NAS 上只留本机 |
| 仅[局域网试跑](deploy-lan.zh-CN.md) | 不映射 | 不用域名、不做转发——local CA 路径正是这种零配置试跑 |

一个常见家用网络事实：有些运营商不分配公网 IPv4（大内网），此时
端口转发无效。变通方案——IPv6 或内网穿透——超出本文档范围，
不展开。

## NAS 自带反代（群晖 DSM 等）

**先给结论：它不能服务隧道域名。** NAS 自带的反向代理（群晖 DSM
控制台的反向代理、威联通等）是 HTTP 层的 TLS 终结型。把隧道域名
指向它会让访客 TLS 在 NAS 上被终结，破坏 blind TLS 模型——与上
文透传一节中的禁令相同。隧道域名不走它。

它可以合法做两件事：

1. **给管理台做 HTTPS 前置。** 控制台本身就是明文 HTTP，给它做
   TLS 终结反代是合法的。群晖 DSM 示例（控制面板 → 登录门户 →
   高级 → 反向代理）：来源 `HTTPS`、端口 `443`、主机名
   `admin.example.com`；目的地 `HTTP`、`localhost`、端口 `9090`；
   并在自定义条目里启用 **WebSocket** 支持。然后在 DSM 防火墙里
   封掉 9090 直连——带证书的代理成为唯一入口。
2. **继续服务 NAS 自己的其他 Web 服务**——照常不动。

## Cloudflare 在前

限流（`CREATE_RATE_PER_HOUR`、`ISSUANCE_RATE_*`）以客户端地址为
键。该地址从哪来取决于 `TRUSTED_PROXY_RANGES`：

- `off`（默认）：使用 TCP 对端地址。
- 设为逗号分隔的 CIDR：当 TCP 对端在这些范围内时，改用请求的
  `CF-Connecting-IP` 头指明客户端。

按流量到达服务端的方式选择模式。配错要么破坏限流（所有访客共享
Cloudflare 的 IP），要么让客户端伪造地址（一个任何人可达的可信
范围等于允许随意设置 `CF-Connecting-IP`）。

### 模式 A——全部流量经 Cloudflare 代理

`tunnel.example.com` 的 DNS 记录开启代理（橙云）。所有访客 TCP
连接都来自 Cloudflare 边缘，服务端必须信任 Cloudflare 才能得知
真实客户端 IP：

1. 把 `TRUSTED_PROXY_RANGES` 设为 Cloudflare 官方地址段，取自
   <https://www.cloudflare.com/ips/>（IPv4 与 IPv6 两个列表都要；
   保持更新——Cloudflare 在该页发布变更）。
2. 做防火墙：8443 **只**允许这些 Cloudflare 地址段访问，不对全网
   开放。否则任何人直连即可绕过 Cloudflare 并伪造
   `CF-Connecting-IP`——因为可信范围开启后，任何恰好落在已发布
   Cloudflare 地址段内的直连地址也会被信任；防火墙堵住这扇门。

### 模式 B——8443 直连

DNS 记录仅 DNS（灰云），访客直连服务端 ：8443。TCP 对端地址就是
真实客户端地址：

- 保持 `TRUSTED_PROXY_RANGES` 默认 `off`。不信任任何头；无法
  伪造。

决策规则：如果 8443 无法防火墙收敛到 Cloudflare-only，或不想依赖
Cloudflare 发布的地址段，用模式 B。模式 A 换来 Cloudflare 的 TLS
终结边缘与 DDoS 吸收，代价是信任其 IP 列表并维护防火墙规则；模式
B 更简单且限流精确。

## ingress 上的 PROXY protocol

结论（对照上游
[`docs/protocol.md`](https://github.com/anomalyco/opentunnel/blob/dev/docs/protocol.md)
与本实现核实）：**服务端收到的任何连接都不期望 PROXY protocol
头**。

- 上游的 PROXY protocol 支持是*出站*的逐路由客户端选项
  （`proxy_protocol` / `proxyProtocol`）：客户端把头写到其身后
  的路由**目标**，内容取自 `open` 帧的 `peer` 字段。它从不朝服
  务端发送。
- 在 ingress 侧，访客先发送裸 TLS ClientHello（`open` 携带
  `peer`，由服务端自己填写），且本服务端的 SNI relay 也不解析
  PROXY protocol 头（`internal/relay/relay.go`——`Accepted.Peer`
  即 TCP 对端地址）。

实际影响：:8443 上的前置反向代理（nginx stream、Cloudflare
Tunnel、HAProxy）**不得**配置为向本服务端发送 PROXY protocol 头
——这些头字节会被当作 TLS ClientHello 的开头，破坏每一条连接。
要在 HTTP API 侧获知真实访客 IP，请改用 `TRUSTED_PROXY_RANGES` +
`CF-Connecting-IP` 机制（见上文"Cloudflare 在前"）。隧道侧的
PROXY protocol 等价物开箱即用：客户端的逐路由 `proxy_protocol`
选项向你的应用发出该头。

## 域名的 DNS 记录

无论哪种部署形态，域名都需要**两条** DNS 记录。以
`OPENTUNNEL_DOMAIN=tunnel.example.com` 为例：

| 主机记录 | 类型 | 记录值 | 用途 |
| --- | --- | --- | --- |
| `tunnel`（域名本身） | A（有 IPv6 加 AAAA） | 服务器公网 IP | API over TLS（SNI 域名的证书）、bridge WebSocket、向导里填的域名 |
| `*`（即 `*.tunnel.example.com`） | A（同上，可选 AAAA） | 同一服务器 IP | 覆盖全部隧道主机名：`<id>.tunnel.example.com` 与 `<route>.<id>.tunnel.example.com`——多级覆盖见下方说明 |

- **通配符记录是灵魂**——缺了它客户端能建隧道，但访客解析不了任
  何隧道主机名。
- **通配符天然多级覆盖。** `*.tunnel.example.com` 同时覆盖
  `<id>.tunnel.example.com` 与 `<route>.<id>.tunnel.example.com`——
  标签下任意深度。依据是 RFC 4592 的最近封闭节点合成语义，
  Cloudflare 官方文档同样写明（"Wildcards are multi-level by
  default"，见其[通配符 DNS 记录
  参考](https://developers.cloudflare.com/dns/manage-dns-records/reference/wildcard-dns-records/)）。
- 三个边界值得知道：
  - **精确记录优先。** 给某个具体子域手工加过记录后，该名字及其
    下层就不再走通配符覆盖。不要在隧道域名下加杂散记录。
  - **`*` 必须是最左标签。** 主机记录填 `*`（子域名方案填
    `*.tunnels`）；形如 `sub.*.domain` 的写法会被当成字面字符而
    不是通配符。
  - **TLS 证书无需额外操心。** 每条隧道的证书 SAN 本身就含
    `<id>.domain` 与 `*.<id>.domain`，路由层恰好需要一级通配——
    两级访客域名由内层通配符覆盖，与 DNS 无关。
- 子域名方案：`tunnels.mydomain.com` 同样可用——主机记录 `tunnels`
  与 `*.tunnels`，向导里填 `tunnels.mydomain.com`。
- 部署后通过解析一个**两级**名字验证：
  `nslookup test.<id>.tunnel.example.com`（或
  `dig +short test.<id>.tunnel.example.com`）必须返回服务器 IP。
  再用浏览器实际访问一次隧道 URL，确认出现的是该隧道自己的
  （Let's Encrypt）证书。
- DNS-01 的 `_acme-challenge.*` TXT 记录**自动管理**——服务端通过
  DNS provider API 创建/删除，这正是需要凭据的原因。
- 调试期 TTL 调短（如 300 秒）。
- **在 Cloudflare 上，隧道域名的记录保持 DNS only（灰云）。**
  开橙云代理后，免费的 Universal 边缘证书只覆盖一级通配
  （`*.tunnel.example.com`），两级路由名
  （`route.<id>.tunnel.example.com`）在边缘 TLS 握手就会失败，除非
  付费购买 Advanced Certificate Manager——而且橙云的 HTTP 代理层
  会在服务端之前终结 TLS，直接破坏盲 TLS 语义（客户端本地终结
  TLS 是本协议的核心）。橙云只适合你想单独代理管理台/API 的场景
  且自行解决证书深度。两种模式与 `TRUSTED_PROXY_RANGES` 见
  [Cloudflare 在前](#cloudflare-在前)。
- 可选：为 :9090 的管理台加 `admin` 记录并前置 TLS 终结反代——隧
  道本身不依赖它。

## DNS provider 凭据

`DNS_PROVIDER` 选择 provider；凭据来自环境变量（各自有对应 CLI
flag，见 [configuration.zh-CN.md](configuration.zh-CN.md)）。setup
向导在浏览器里收集同样的凭据——每个变量对应一个输入框，见其
DNS-provider 步骤。凭据
从哪来，每个一句话：

- `cloudflare`：`CLOUDFLARE_ZONE_ID` + `CLOUDFLARE_API_TOKEN`——
  zone ID 在 Cloudflare 控制台域名概览页；token 在 "My Profile →
  API Tokens" 创建（该 zone 的 Zone:DNS:Edit 权限）。
- `dnspod`：`DNSPOD_ID` + `DNSPOD_KEY`——DNSPod token 的 ID 与
  key，在 DNSPod 控制台 "API Token" 创建。
- `aliyun`：`ALIYUN_ACCESS_KEY_ID` + `ALIYUN_ACCESS_KEY_SECRET`——
  在阿里云控制台 "RAM AccessKeys" 创建的 AccessKey 对（授予
  AliyunDNSFullAccess 或范围限定的 DNS 权限）。
- `route53`：`AWS_ACCESS_KEY_ID` + `AWS_SECRET_ACCESS_KEY`（+ 可选
  `AWS_SESSION_TOKEN`）和 `AWS_ROUTE53_HOSTED_ZONE_ID`——具有
  Route 53 变更权限的 IAM 用户或角色密钥；托管区 ID 显示在
  Route 53 控制台 zone 详情页。
- `huawei`：`HUAWEI_ACCESS_KEY` + `HUAWEI_SECRET_KEY`（+
  `HUAWEI_ZONE_ID`）——华为云控制台 "My Credentials → Access Keys"
  下具有 DNS 权限的访问密钥（AK/SK）；zone ID 在 DNS 控制台公网
  zone 详情页。
- `exec`：`DNS_HOOK`——你自己的可执行文件，以
  `<hook> create|delete <name> <value>` 方式运行；无需云凭据。
- `challtestsrv`：`CHALLTESTSRV_URL`——Pebble 的测试 DNS；无需
  真实凭据。

全部内置云 provider 发布时**均未实测**：已实现并有 API mock 单测
覆盖，但从未用真实凭据跑过。`dnspod` 此后**已用真实凭据验证**
（Let's Encrypt 生产环境，2026-12，API 域名与隧道证书两条路径都
验证过）。其余（`cloudflare`、`aliyun`、`route53`、`huawei`）仍
未用真实凭据验证——在生产依赖之前，请先用一个一次性 zone 验证。

### DNS-01 排障

- 若日志出现 `DNS challenge records were not visible before the
  propagation timeout`，说明 `ACME_DNS_PROPAGATION_TIMEOUT_MS`
  窗口（默认 10 秒）对你的 provider 太短——某些 DNS provider（尤
  其中国大陆）的新 TXT 记录对公共解析器可见明显更慢。调到
  30000–60000。注意该 WARN 不必然致命：只要 CA 自己的验证能看到
  记录，挑战仍可通过；服务端记录它是因为自己的预检超时了。

## 镜像与版本固定

不需要 clone：compose 文件直接引用每次 release 都会发布的现成镜
像——主仓库为 `ghcr.io/springeye/opentunnel-go`，镜像仓库
Docker Hub 为 `docker.io/<你的DockerHub用户名>/opentunnel-go`（是否发布
取决于维护者是否配置了 Docker Hub namespace）。ghcr 为主发布源；
在国内网络环境下 Docker Hub 通常走镜像加速更方便，而 ghcr 在部分
网络不可达。

每个 release tag 都会发布镜像
`ghcr.io/springeye/opentunnel-go:<tag>`（外加移动的
`:latest`）；维护者配置了 Docker Hub namespace 后，同样的 tag 也会
发布到 Docker Hub：`docker.io/<你的DockerHub用户名>/opentunnel-go:<tag>`。
`docker-compose.prod.yml` 默认引用 `:latest`；生产请
固定要运行的 tag——把 `image:` 行（或 override 文件）指向
`ghcr.io/springeye/opentunnel-go:<tag>`。源码构建时用同名
标签：`docker build -t
ghcr.io/springeye/opentunnel-go:<git-tag> .`
升级与回滚见
[operations.zh-CN.md](operations.zh-CN.md#升级与回滚)。

**切换到 Docker Hub**：想从 Docker Hub 拉取时，把 `image:` 行的
`ghcr.io/springeye/` 前缀换成 `docker.io/<你的DockerHub用户名>/` 即可，
例如 `docker pull <你的DockerHub用户名>/opentunnel-go:latest`。
两个仓库的 tag 完全一致。

### 改为源码构建

如果想自己构建镜像（离线主机、本地补丁），clone 仓库后加
`--build`——compose 文件用同一个 Dockerfile 构建，并以 `image:`
的名字打本地标签：

```sh
git clone https://github.com/springeye/opentunnel-go.git && cd opentunnel-go
docker compose -f docker-compose.prod.yml up -d --build server
```

## 测试建议：Let's Encrypt staging

在 setup 向导的邮箱与 CA 步骤选择 "Let's Encrypt (staging —
test)"，对 Let's Encrypt **staging** directory 签发——限额宽松，
DNS 配置反复重试也不心疼，但证书不被浏览器信任。之后切回生产意味
着重新应用配置（向导重写 `data/config.json`）并重新签发。staging
生效期间，状态页面会以测试环境徽章标注。

## 用环境变量配置（高级路径）

这是**备选路径**——面向自动化、无人值守安装与临时覆盖；只在需要
**跳过向导**时才用。主路径是 `http://<host>:9090/setup` 的浏览器
向导：向导写入 `data/config.json`，下面显式设置的变量会覆盖它。

两个细节让两条路径互不干扰：

- `docker-compose.prod.yml` 对向导拥有的每个变量只做 `${VAR:-}`
  空串透传——未设置时传空串，而服务端把「存在但为空串」视为
  「未显式设置」，所以 compose 文件永远不会压过向导写的值。
- 只有被设置为**非空值**的变量（环境变量或 `.env`）才算显式设置，
  才会压过 `data/config.json`。

```sh
# 1. 构建并启动（源码构建时加 --build）
$env:ISSUER="acme"; $env:ACME_EMAIL="you@example.com"
$env:CLOUDFLARE_ZONE_ID="<zone-id>"; $env:CLOUDFLARE_API_TOKEN="<token>"
docker compose -f docker-compose.prod.yml up -d server

# 2. 跟踪日志直到 API 域名证书签发完成
docker compose -f docker-compose.prod.yml logs -f server
```

显式设置的环境变量**优先于** `data/config.json`（config 文件又优
先于内置默认值），因此环境变量与向导文件可以共存——文件只补齐
未设置的变量。

ACME DNS-01 挑战通过 `DNS_PROVIDER` 及其凭据变量所配置的 DNS
provider 创建——见上文"DNS provider 凭据"。向导的凭据字段与这些
变量一一对应。域名托管在 DNSPod / 腾讯云的示例：

```sh
$env:ISSUER="acme"; $env:ACME_EMAIL="you@example.com"
$env:DNS_PROVIDER="dnspod"; $env:DNSPOD_ID="<token-id>"; $env:DNSPOD_KEY="<token-key>"
docker compose -f docker-compose.prod.yml up -d server
```

### `.env` 文件

Docker Compose 会自动读取放在 `docker-compose.prod.yml` 旁边的
`.env` 文件，用它填充 compose 文件里的 `${VAR}` 占位符。可以从仓库
中的
[.env.example](https://github.com/springeye/opentunnel-go/blob/main/.env.example)
入手（`curl -O
https://raw.githubusercontent.com/springeye/opentunnel-go/main/.env.example`
下载），重命名为 `.env` 并按需填写——各家 DNS provider 的凭据变量
对已按注释分组写好。

上面的优先级规则同样适用：`.env` 里设置的值会成为显式环境变量，
**优先于 `data/config.json`**。因此如果打算用 setup 向导配置服务
端，`.env` 里与向导重叠的项（域名、issuer、ACME 邮箱、DNS
provider 及凭据）请保持注释或留空。

---

返回 [deploy.zh-CN.md](deploy.zh-CN.md)。
