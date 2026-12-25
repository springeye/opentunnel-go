[English](deploy.md) | 简体中文

# 部署指南（VPS 与 NAS）

本项目的主要部署目标是 **VPS** 或**家用 NAS**——一台有 Docker 的
机器，而且通常**没有空闲的 80/443 端口**。本指南围绕这一前提组织：
三条命令加一个浏览器向导，所有不可避免的前置条件都在开头显式
列出。

生产实例：域名 `tunnel.example.com`（占位符——换成你自己的），
使用 `docker-compose.prod.yml` 部署（与开发用 `docker-compose.yml`
的关系见该文件头部注释——单独使用，不要两个文件叠加）。

## 开始前必须准备

| # | 前置条件 | 是否必须 | 说明 |
| --- | --- | --- | --- |
| 1 | 一个你自己控制的域名，DNS A 记录指向服务器 | 签真实证书时**必须** | ACME 需要公网域名；没有域名只能走[局域网试跑](#局域网试跑零依赖路径) |
| 2 | DNS provider 的 API 凭据 | `ISSUER=acme` 时**必须** | ACME DNS-01 挑战使用（cloudflare / dnspod / aliyun / route53 / huawei 任一，或 `exec` 钩子）。只在继续用本地测试 CA 时可跳过 |
| 3 | 一个对访客开放的 TCP 端口 | **必须** | 默认 **8443**——**不需要 80/443**。用 `TLS_LISTEN` 可改成任意空闲端口 |
| 4 | 路由器端口转发一条（WAN → NAS） | 家用 NAS 时**必须** | 转发选定的访客端口（如 WAN 8443 → NAS 8443）；有公网 IP 的 VPS 跳过 |
| 5 | Docker + Docker Compose | **必须** | 唯一的软件前置条件 |

## 端口一览

| 端口 | 用途 | 对外发布？ | 说明 |
| --- | --- | --- | --- |
| 8443（`TLS_LISTEN`） | 访客 TLS relay，**同时也是**公网 HTTPS API + bridge WebSocket | **是** | SNI relay 自身用 API 域名证书终结 TLS，并转发隧道流量；客户端与访客的全部流量都从这里进 |
| 9090（`ADMIN_LISTEN`） | 管理控制台（登录、setup 向导） | **是**（做好防火墙，或在 override 里只绑 localhost） | 明文 HTTP——若可从网络访问，请在前面加 TLS 终结代理 |
| 8080（`HTTP_LISTEN`） | 明文 API | **否**（仅容器内部；healthcheck 用） | 生产 compose 不发布该端口，且 `HTTP_MODE=redirect`。客户端**不需要**它：设置 `OPENTUNNEL_API=https://tunnel.example.com`（或 `https://tunnel.example.com:8443`）——官方 CLI/SDK 经 `TLS_LISTEN` 用 API 域名证书访问 API 与 bridge |

因此整个公网暴露面就是两个端口：访客/客户端端口（8443）和控制台
（9090）。

## 三步部署

不需要 clone：compose 文件直接引用每次 release 都会发布的现成镜像
——主仓库为 `ghcr.io/springeye/opentunnel-go`，镜像仓库
Docker Hub 为 `docker.io/<你的DockerHub用户名>/opentunnel-go`（是否发布
取决于维护者是否配置了 Docker Hub namespace）。ghcr 为主发布源；
在国内网络环境下 Docker Hub 通常走镜像加速更方便，而 ghcr 在部分
网络不可达。

```sh
# 1. 把 compose 文件下载到一个空目录
curl -O https://raw.githubusercontent.com/springeye/opentunnel-go/main/docker-compose.prod.yml

# 2. 拉取镜像并启动
docker compose -f docker-compose.prod.yml pull
docker compose -f docker-compose.prod.yml up -d

# 3. 浏览器打开 http://<host>:9090/，按 setup 向导操作：
#    创建 admin 账户，填域名、DNS provider 及其凭据、ACME 邮箱，应用。
```

**版本固定**：compose 文件默认指向 `:latest`——试跑没问题。生产
建议把 `image:` 行（或 override 文件）固定到 release tag，如
`ghcr.io/springeye/opentunnel-go:<tag>`（从 `:1.0.0` 起），
升级时显式拉取对应 tag——见[升级与回滚](#升级与回滚)。若使用
Docker Hub 镜像仓库，同样的 tag 固定策略照用。

**切换到 Docker Hub**：想从 Docker Hub 拉取时，把 `image:` 行的
`ghcr.io/springeye/` 前缀换成 `docker.io/<你的DockerHub用户名>/` 即可，
例如 `docker pull <你的DockerHub用户名>/opentunnel-go:latest`。
两个仓库的 tag 完全一致。

Apply 写入 `data/config.json`（权限 0600）后服务端自行重启；
`/setup/status` 页面显示证书签发进度，就绪后显示有效期。之后用
官方 CLI 创建隧道并暴露本地应用。`ISSUER=acme` 下证书链到公共
根，不需要 `--ca-cert`：

```sh
export OPENTUNNEL_API=https://tunnel.example.com
opentunnel route add 4096
```

（改过 `TLS_LISTEN` 就带上端口：
`OPENTUNNEL_API=https://tunnel.example.com:8443`。`--ca-cert
data/local-ca.pem` 只用于下文 `ISSUER=local` 的局域网试跑。）

### 改为源码构建

如果想自己构建镜像（离线主机、本地补丁），clone 仓库后加
`--build`——compose 文件用同一个 Dockerfile 构建，并以 `image:`
的名字打本地标签：

```sh
git clone https://github.com/springeye/opentunnel-go.git && cd opentunnel-go
docker compose -f docker-compose.prod.yml up -d --build server
```

### 测试建议：Let's Encrypt staging

在邮箱与 CA 步骤选择 "Let's Encrypt (staging — test)"，对 Let's
Encrypt **staging** directory 签发——限额宽松，DNS 配置反复重试也
不心疼，但证书不被浏览器信任。之后切回生产意味着重新应用配置
（向导重写 `data/config.json`）并重新签发。staging 生效期间，状态
页面会以测试环境徽章标注。

### 之后再改配置

向导收集的一切都可以之后在控制台修改：以 **admin** 登录，打开
**Settings**（`/settings`），使用 **Reconfigure the server**。向导
预填当前值；凭证字段保持为空（"already configured — leave empty
to keep"），机密永不回显，空提交保留已存值。Apply 重写
`data/config.json`、记录审计并重启服务端；重新登录后直接落在进度
页面（saved → restarting → issuing → ready/failed）。

邮箱与 CA 步骤兼任**证书颁发机构切换**：预设下拉框覆盖 Let's
Encrypt 生产与 staging、**Google Trust Services**（生产与测试）、
**ZeroSSL**（粘贴 ZeroSSL 控制台 Dashboard → Developers → ACME
生成的 EAB Key ID 与 HMAC key）与 **SSL.com**——后三者都需要
external account binding（GTS 的 EAB 凭证可经 `gcloud publicca`
免费获取；SSL.com 是付费 CA）——以及任意自定义 ACME directory；
所有预设的 directory URL 均自动填好。切换 CA 会在重启时向新
directory 重新注册 ACME 账户；已有证书仍有效，续期改走新 CA。

**修改域名**会使所有既有隧道主机名失效——隧道位于
`<random>.<domain>` 之下，旧主机名及其 DNS 记录不再生效。既有
隧道保留记录，但客户端必须在新域名下重建隧道。确认页会在应用前
再次重复这一警告。

**重签服务端证书**：Settings 还有一个手动 **Reissue the
certificate now** 按钮（仅 `ISSUER=acme`）——切换 CA 或证书被吊销
后有用。它经任务队列签发且不中断服务：旧证书保持在线，直到新
证书安装到位。

### 用环境变量（传统路径）

这是**备选路径**——面向自动化、无人值守安装与临时覆盖。主路径是
上文的浏览器向导（三步部署，之后 Settings → Reconfigure）：向导
写入 `data/config.json`，下面显式设置的变量会覆盖它。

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
provider 创建——见下文"DNS provider 凭据"。向导的凭据字段与这些
变量一一对应。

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

## 我该走哪条路径？

| 你的情况 | 用哪条路径 |
| --- | --- |
| 全新 VPS，无反代 | **路径一——直连**（默认形态，开箱即用） |
| NAS 的 80/443 其实空闲 | **路径一——直连** |
| NAS/VPS 上 nginx/Traefik/Caddy 已占 443 | **路径二——有反代（SNI 透传）** |
| 想套 Cloudflare CDN | **Cloudflare 模式**（下文），与上述两种形态按需组合 |

## 路径一：无反代（直连）

默认形态：`docker-compose.prod.yml` 开箱即用。服务端只发布两个
端口：

- **8443**（`TLS_LISTEN`）：访客 TLS relay，**同时也是**官方客户
  端的公网 API + bridge。NAS 上按"开始前必须准备"加一条路由器
  端口转发（WAN 8443 → NAS 8443）；VPS 上在防火墙/安全组放行
  TCP 8443。
- **9090**（`ADMIN_LISTEN`）：管理控制台。保持防火墙收敛（只放行
  你自己的地址），或在 override 文件里发布为
  `127.0.0.1:9090:9090`，经 SSH 隧道访问。

访客 URL 带 `:8443` 后缀：
`https://<route>.<id>.tunnel.example.com:8443`。把官方 CLI 指向
同一端口：`OPENTUNNEL_API=https://tunnel.example.com:8443`。

日常操作：

1. **指向 CLI**：`OPENTUNNEL_API=https://tunnel.example.com:8443`，然后 `opentunnel route add 4096`——token 只显示一次。
2. **创建隧道**：用 `route add`；删除用 `route remove`（或在控制台隧道页操作）。
3. **访客**直接打开打印出的 URL——无需任何客户端、无需信任配置（ACME 证书链到公共根）。
4. **证书**签发与续期全自动（到期前 30 天）——无需操作；好奇可看控制台的 Jobs 页。
5. **改配置**（域名、CA、DNS 凭据）在控制台 Settings → Reconfigure 向导里完成——见上文"之后再改配置"。

## 路径二：有反代（SNI 透传）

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

### 路径二下的管理台

9090 按路径一处理（防火墙收敛或 SSH 隧道）。另一种做法——与隧
道流量不同——是让控制台挂在反代的 **HTTP** 层、由反代终结其前
的 TLS：控制台本身就是明文 HTTP，所以为 `admin.example.com` →
`127.0.0.1:9090` 建 TLS 终结路由是合法的。禁令只针对 8443 上的
隧道/API 流量。

### 日常操作

与路径一相同，只有两处差异：URL 与 `OPENTUNNEL_API` 去掉
`:8443` 后缀；证书签发需要反代在线（它在 ACME 可达的 API 域名前
面）。其余照旧：`route add` 建隧道、访客打开打印的 URL、续期自
动、配置改动走 Settings 向导。

## 路由器端口转发：要不要做？（NAS）

**要公网访问：必须做（Required）。** 家用 NAS 在 NAT 后面，没有
端口转发外网就不可达。按路径给出映射规则：

| 路径 | 路由器规则 | 保持内网 |
| --- | --- | --- |
| 路径一——直连 | **WAN 8443 → NAS 8443** | 9090（管理台）——**绝不**映射到公网；从局域网或 SSH 隧道访问 |
| 路径二——SNI 透传 | **WAN 443 → NAS 443**（指向透传容器） | 8443 在 NAS 上只留本机 |
| 仅内网玩 | 不映射 | 不用域名、不做转发——local CA 路径正是这种零配置试跑 |

一个常见家用网络事实：有些运营商不分配公网 IPv4（大内网），此时
端口转发无效。变通方案——IPv6 或内网穿透——超出本文档范围，
不展开。

## NAS 自带反代（群晖 DSM 等）

**先给结论：它不能服务隧道域名。** NAS 自带的反向代理（群晖 DSM
控制台的反向代理、威联通等）是 HTTP 层的 TLS 终结型。把隧道域名
指向它会让访客 TLS 在 NAS 上被终结，破坏 blind TLS 模型——与路
径二中的禁令相同。隧道域名不走它。

它可以合法做两件事：

1. **给管理台做 HTTPS 前置。** 控制台本身就是明文 HTTP，给它做
   TLS 终结反代是合法的。群晖 DSM 示例（控制面板 → 登录门户 →
   高级 → 反向代理）：来源 `HTTPS`、端口 `443`、主机名
   `admin.example.com`；目的地 `HTTP`、`localhost`、端口 `9090`；
   并在自定义条目里启用 **WebSocket** 支持。然后在 DSM 防火墙里
   封掉 9090 直连——带证书的代理成为唯一入口。
2. **继续服务 NAS 自己的其他 Web 服务**——照常不动。

NAS 想把隧道域名放上 443，推荐做法是用 Docker 跑 SNI 透传——
你本来就有 Docker（这正是本文档的前置条件），而且仓库已经内置了
现成的栈：
[`docker-compose.passthrough.yml`](https://github.com/springeye/opentunnel-go/blob/main/docker-compose.passthrough.yml)
与其配套的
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
TCP 路由是其中给出的另一种方式。该栈独立运行——**不要**通过多个
`-f` 参数与 `docker-compose.prod.yml` 叠加，把它作为独立项目运行
（见透传 compose 文件的头部注释）。host 网络最简单；Traefik 容器
配 `:443` TCP entrypoint 效果相同。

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

## 局域网试跑（零依赖路径）

**最快跑起来的方式**：保持默认 `ISSUER=local`（开发 compose 已经
如此）。不需要域名、DNS、API 凭据——内置本地测试 CA 即时签发一
切。

```sh
docker compose up -d server
export OPENTUNNEL_API=http://localhost:8080
opentunnel --ca-cert data/local-ca.pem route add 4096
```

访客需信任 `data/local-ca.pem`（用 `--cacert` 传入）。代价：证书
自签、浏览器不信任，且**无法从公网使用**（无 ACME、无真实域名）
——只用于开发和试跑。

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

全部内置云 provider（`cloudflare`、`dnspod`、`aliyun`、
`route53`、`huawei`）发布时**均未实测**：已实现并有 API mock 单测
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

## 生产环境的管理控制台

生产 compose 把控制台放在 `:9090`（已发布），使用**账户登录**——
无 token。首次访问 `/setup` 创建 admin 账户并进入配置向导（见
[admin-console.zh-CN.md](admin-console.zh-CN.md) 的"账户与 setup
向导"）。

- 保持 9090 防火墙受限，或在 override 文件里发布为
  `127.0.0.1:9090:9090` 使其只被本机进程访问；否则经 SSH 隧道
  访问。
- 控制台自身监听为明文 HTTP。若经网络访问，请在前面终结 TLS
  （nginx/Caddy 等反代加证书）。
- 账户：`admin`（全部权限，含用户管理）、`operator`（隧道操作 +
  所有视图）、`viewer`（只读）。admin 在 `/users` 页面管理。
- **忘了 admin password？** 先停服务端（最干净），再在容器内：
  `opentunnel-server reset user [-all] [-yes]`。账户清零后 setup
  向导重新打开，下一个注册者即新 admin。reset 命令与 SQLite 存储
  安全共存（WAL + busy timeout），与服务端短暂并行可容忍，但推荐
  停 → 重置 → 启动。
- override 文件里设 `ADMIN_LISTEN=off` 可彻底移除控制台。
- 向导写入的 `data/config.json`（权限 0600）保存 DNS 凭据——把它
  当机密对待：它在 `data/` 内，备份一节已覆盖该目录。

## 备份与恢复

所有持久化数据都在 `./data/`：SQLite 数据库
（`data/opentunnel.db`，WAL 模式）、setup 向导的
`data/config.json`（权限 0600，保存 DNS provider 凭据），以及仅
`ISSUER=local` 下的本地 CA。`ISSUER=acme` 下数据库还额外保存
ACME 账户密钥（未设置 `ACME_ACCOUNT_KEY_JWK` 时首次使用自动生成
的 P-256 JWK）：

- **数据库泄露等于 ACME 账户密钥泄露。** 拿到它的人可以在 ACME
  provider 处以你的账户行事（请求/吊销你账户的证书）。备份保持
  0600 权限，绝不提交或上传到无保护的地方；宿主机上的 `data/`
  同样对待。
- **丢失数据库即丢失全部签发状态**：隧道、已存 CSR、ACME 账户
  密钥、任务。已签发的证书在客户端仍有效至到期，但服务端无法再
  续期（新数据库从新 ACME 账户开始）。请定期备份。

### 备份（管理台一键操作——主路径）

以 **admin** 登录管理控制台，打开 **备份** 页面（`/backups`）：
点击 **创建备份**，服务端即对数据库做一致性在线快照
（`VACUUM INTO`，不停机），写入
`data/backups/<时间戳>-opentunnel.db`，随后列出快照并
提供 **下载** 链接——用浏览器即可把文件带离服务器。最多保留最近
**5** 份快照（创建新快照时删除最旧的）。这是推荐路径：无需
shell、无需额外容器，任何有浏览器的 NAS 都能用。

输出目录（以及每一份下载到本地的快照）不要放在任何公开或同步的
位置——数据库泄露等于 ACME 账户密钥泄露（见上方警告）。

### 备份（服务端脚本——定时任务备选）

需要定时或完全无人值守的备份时，服务端脚本仍然可用：

```sh
scripts/backup.sh          # 写出 data-backups/<timestamp>-opentunnel.db
```

脚本在临时容器里用 sqlite3 的 `.backup` 命令，因此即使服务端正在
写入（WAL），快照也是一致的。日常使用优先选择管理台的备份页；
需要 cron 任务在无人点击的情况下执行快照时才用本脚本。

### 恢复

```sh
docker compose -f docker-compose.prod.yml stop server
# 替换数据库并清掉遗留 WAL 边车文件
mv data/backups-copy.db data/opentunnel.db      # 要恢复的快照
rm -f data/opentunnel.db-wal data/opentunnel.db-shm
docker compose -f docker-compose.prod.yml up -d server
```

恢复早于当前数据库的快照会把隧道身份与签发状态回滚到那一时刻；
客户端保留本地身份并重新 attach，快照中记录为已签发的证书照常
续期。

### 数据目录权限

镜像以**非 root 用户**（`app`，Alpine 系统账户，uid/gid 100——如
果对你的部署有影响，可用 `docker compose -f
docker-compose.prod.yml exec server id` 核实）运行服务端。容器在
bind mount 里创建的文件属主就是这个 uid，因此在宿主机上：

- 若 `data/` 对 uid 100 不可写，启动前执行一次
  `chown -R 100:100 data`（恢复备份后同样如此）；
- 否则无需任何手工 `chown`。

与属主无关地，把 `data/` 与 `data-backups/` 限制为运行 Docker
Compose 的用户：`chmod 700 data data-backups`，备份保持 `0600`
（备份脚本对自己的输出已这样做）。

## 升级与回滚

管理控制台的 Settings 页可以**检查新版本**（尽力而为地查询
GitHub releases API）；升级动作本身仍在服务器上按下面的步骤
执行。

版本化：每个 release tag 都会发布镜像
`ghcr.io/springeye/opentunnel-go:<tag>`（外加移动的
`:latest`）；维护者配置了 Docker Hub namespace 后，同样的 tag 也会
发布到 Docker Hub：`docker.io/<你的DockerHub用户名>/opentunnel-go:<tag>`。
`docker-compose.prod.yml` 默认引用 `:latest`；生产请
固定要运行的 tag——把 `image:` 行（或 override 文件）指向
`ghcr.io/springeye/opentunnel-go:<tag>`。源码构建时用同名
标签：`docker build -t
ghcr.io/springeye/opentunnel-go:<git-tag> .`

### 升级

```sh
# 1. 先备份——强制。升级可能应用 SQLite schema 迁移，备份是
#    数据唯一的回滚路径。可在管理台备份页点"创建备份"，或运行：
scripts/backup.sh

# 2. 切到新版本：把 compose 文件（或 override）里固定的 tag 改为
#    新版本，然后拉取新镜像
docker compose -f docker-compose.prod.yml pull

# 3. 重建容器
docker compose -f docker-compose.prod.yml up -d server

# 4. 观察启动与签发
docker compose -f docker-compose.prod.yml logs -f server
```

### Schema 迁移

存储层使用带版本的迁移（`internal/store/store.go`）：
`schema_migrations` 表记录已应用版本，每次启动按序应用未完成的
迁移（现有版本 1–6；第 6 版为证书任务表新增了 directory 列；
全部是增量式——新表/新列，无重写）。重开已
迁移的数据库是空操作。迁移**只向前**：没有 down migration。至今
二进制回滚没有出过问题，只因迁移都是增量式——旧二进制读新
schema 对未来迁移不保证可用。这就是第 1 步备份是强制项的原因：
若 schema 迁移后必须撤销升级，恢复迁移前的数据库快照。

### 回滚

```sh
# 1. 停止并回退镜像：把 compose 文件（或 override）里固定的 tag
#    改回上一个 release，然后
docker compose -f docker-compose.prod.yml stop server
docker compose -f docker-compose.prod.yml pull

# 2. 若失败版本迁移过 schema（看日志里的 "migration"），恢复升级
#    前的数据库快照（见上文"备份与恢复"）；否则跳过。
rm -f data/opentunnel.db-wal data/opentunnel.db-shm   # 仅恢复时需要
cp data-backups/<timestamp>-opentunnel.db data/opentunnel.db

# 3. 再次启动
docker compose -f docker-compose.prod.yml up -d server
```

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

## FAQ（常见问答）

按"部署前 → 部署中 → 部署后运维"排序。

### 部署前

**一定要有域名吗？**
走 ACME 签真实证书就必须有——CA 要能访问你控制的公网域名。用
`ISSUER=local` 做局域网试跑则不需要：无域名、无 DNS、无凭据。见
[局域网试跑](#局域网试跑零依赖路径)。

**一定要 80/443 端口吗？**
不需要。隧道默认跑在 **8443**（`TLS_LISTEN` 可改为任意空闲端
口），访客 URL 会带 `:8443` 后缀。443 只在想要无后缀的干净 URL
时才相关——见[路径二](#路径二有反代sni-透传)，或把 relay 挪到
443。

**我家宽带没有公网 IPv4 怎么办？**
大内网（运营商级 NAT）下端口转发无效。用 IPv6 或内网穿透；两者
都超出本文档范围（见
[端口转发一节的说明](#路由器端口转发要不要做nas)）。

**NAS 自带的反向代理能直接给隧道用吗？**
不能——它是 HTTP 层的 TLS 终结型，会破坏 blind TLS 模型。它能做
什么（给管理台做 HTTPS 前置）以及 Docker 透传替代方案，见
[NAS 反代一节](#nas-自带反代群晖-dsm-等)。

### 部署中

**setup 向导填完一直卡在签发证书？**
按顺序排查：DNS provider 凭据确实有 DNS 编辑权限；域名 A 记录指
向服务器；换 Let's Encrypt staging 预设重试（限额宽松）；打开控
制台 **Jobs** 页看每个任务的状态、错误详情与下次重试——若日志出
现 propagation timeout WARN，调高 `ACME_DNS_PROPAGATION_TIMEOUT_MS`
（如 `30000`）。

**浏览器提示证书不受信任？**
这是 `ISSUER=local` 局域网试跑的固有现象（自签本地 CA）。两条出
路：把 `data/local-ca.pem` 交给访客（`--cacert`），或换
`ISSUER=acme` 加真实域名——见
[docs/acme.zh-CN.md](acme.zh-CN.md)。

**CLI 连不上服务器？**
`OPENTUNNEL_API` 要与路径匹配：直连是
`https://tunnel.example.com:8443`（带端口）；SNI 透传是
`https://tunnel.example.com`（不带端口）。local CA 下还必须信任
它：`opentunnel --ca-cert data/local-ca.pem route add 4096`；
ACME 下不需要 `--ca-cert`。

### 部署后运维

**怎么升级到新版本？**
拉新镜像（或 `docker compose -f docker-compose.prod.yml up -d
--build server` 重新构建）并重建容器——完整流程含升级前强制备份
见[升级与回滚](#升级与回滚)。SQLite schema 迁移在启动时自动应
用，且只向前推进。

**怎么备份？**
首选：管理控制台的 **备份** 页一键创建在线快照并通过浏览器下载
（保留最近 5 份，不停机）。备选：`scripts/backup.sh` 做一致性在线
快照到 `data-backups/`——细节与恢复步骤见
[备份与恢复](#备份与恢复)。所有持久化数据都
在 `./data/`。

**忘记管理台密码？**
先停服务端，然后：

```sh
docker compose -f docker-compose.prod.yml run --rm server \
  opentunnel-server reset user [-all] [-yes]
```

（运行中也可 `docker compose -f docker-compose.prod.yml exec server opentunnel-server reset user`
——reset CLI 与 SQLite 存储安全共存。）账户清零后 setup 向导重新
打开，下一个注册者成为新 admin。见
[生产环境的管理控制台](#生产环境的管理控制台)。

**访客 URL 带的 `:8443` 能去掉吗？**
能，两条路：把 relay 本身挪到 443（前提是端口确实空闲），或在
前面加 SNI 透传反代——都是
[路径二](#路径二有反代sni-透传)的变体。

**想套 Cloudflare CDN？**
可以——见 [Cloudflare 在前](#cloudflare-在前)，覆盖代理（模式
A）与仅 DNS（模式 B）两种拓扑及各自需要的 `TRUSTED_PROXY_RANGES`
配置。

---

返回 [README](../README.md)。
