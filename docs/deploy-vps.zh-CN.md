[English](deploy-vps.md) | 简体中文

# VPS 直连部署

默认形态：`docker-compose.prod.yml` 在带公网 IP 的 VPS 上开箱即
用。生产实例：域名 `tunnel.example.com`（占位符——换成你自己的）。

## 开始前必须准备

| # | 前置条件 | 是否必须 | 说明 |
| --- | --- | --- | --- |
| 1 | 一个你自己控制的域名，A 记录指向服务器 | 签真实证书时**必须** | ACME 需要公网域名；见下方[DNS 记录](#dns-记录) |
| 2 | **通配符** A 记录（`*`）指向同一服务器 | **必须** | 覆盖全部隧道主机名——缺了它访客解析不了 `<id>.tunnel.example.com`；见下方[DNS 记录](#dns-记录) |
| 3 | DNS provider 的 API 凭据 | `ISSUER=acme` 时**必须** | ACME DNS-01 挑战使用；在第 3 步的 setup 向导里填写即可——**不需要** `.env`（`.env` 是跳过向导的高级路径，见[参考手册](deploy-reference.zh-CN.md)） |
| 4 | 防火墙/安全组放行入站 TCP **8443** | **必须** | **不需要 80/443。** 用 `TLS_LISTEN` 可改成任意空闲端口 |
| 5 | Docker + Docker Compose | **必须** | 唯一的软件前置条件 |

## DNS 记录

以 `OPENTUNNEL_DOMAIN=tunnel.example.com` 为例，在 DNS 服务商处添加
以下记录：

| 主机记录 | 类型 | 记录值 | 用途 |
| --- | --- | --- | --- |
| `tunnel`（域名本身） | A（有 IPv6 加 AAAA） | 服务器公网 IP | API over TLS（SNI 域名的证书）、bridge WebSocket、向导里填的域名 |
| `*`（即 `*.tunnel.example.com`） | A（同上，可选 AAAA） | 同一服务器 IP | 覆盖全部隧道主机名：`<id>.tunnel.example.com` 与 `<route>.<id>.tunnel.example.com`——多级覆盖见下方说明 |

要点：

- **通配符记录是灵魂。** 缺了它隧道主机名无法解析，访客访问不了
  客户端建出的任何隧道——只有域名本身的 A 记录是不够的。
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
- 部署后验证：解析一个**两级**名字，例如
  `nslookup test.<id>.tunnel.example.com`（或
  `dig +short test.<id>.tunnel.example.com`）。必须返回服务器 IP
  ——这才证明通配符生效。再用浏览器实际访问一次隧道 URL，确认出
  现的是该隧道自己的（Let's Encrypt）证书。
- 子域名方案也支持：用 `tunnels.mydomain.com` 作域名，添加主机记
  录 `tunnels` 与 `*.tunnels`，向导里填 `tunnels.mydomain.com`。
- 调试期 TTL 调短（如 300 秒）；稳定后再调回去。
- `_acme-challenge.*` 的 TXT 记录**不需要手动添加**——服务端通过
  DNS provider API 自动创建/删除（这正是向导要凭据的原因，见
  [DNS provider 凭据](deploy-reference.zh-CN.md#dns-provider-凭据)）。
- **在 Cloudflare 上，隧道域名的记录保持 DNS only（灰云）。**
  开橙云代理后，免费的 Universal 边缘证书只覆盖一级通配
  （`*.tunnel.example.com`），两级路由名
  （`route.<id>.tunnel.example.com`）在边缘 TLS 握手就会失败，除非
  付费购买 Advanced Certificate Manager——而且橙云的 HTTP 代理层
  会在服务端之前终结 TLS，直接破坏盲 TLS 语义（客户端本地终结
  TLS 是本协议的核心）。橙云只适合你想单独代理管理台/API 的场景
  且自行解决证书深度。两种模式与 `TRUSTED_PROXY_RANGES` 见
  [Cloudflare 在前](deploy-reference.zh-CN.md#cloudflare-在前)。
- 可选：为 :9090 的管理台加 `admin` 记录并前置 TLS 终结反代——隧
  道本身不依赖它。

## 三步部署

```sh
# 1. 把 compose 文件下载到一个空目录
curl -O https://raw.githubusercontent.com/springeye/opentunnel-go/main/docker-compose.prod.yml

# 2. 拉取镜像并启动
docker compose -f docker-compose.prod.yml pull
docker compose -f docker-compose.prod.yml up -d

# 3. 浏览器打开 http://<host>:9090/，按 setup 向导操作
```

compose 文件引用每次 release 都会发布的现成镜像
（`ghcr.io/springeye/opentunnel-go`，另有 Docker Hub 镜像仓库——切换仓
库与国内网络说明见[参考手册](deploy-reference.zh-CN.md#镜像与版本固定)）。

## setup 向导，逐步说明

1. **访问 `/setup`**——空服务器会看到账户创建页面。创建 admin
   账户。
2. **域名**——填你的域名（A 记录已指向这里）。
3. **DNS provider + 凭据**——选择 provider 并粘贴其 API 凭据；
   输入框与[参考手册](deploy-reference.zh-CN.md#dns-provider-凭据)
   里的变量一一对应。
4. **邮箱与 CA**——ACME 联系邮箱；选择 CA 预设（首次尝试可选
   "Let's Encrypt (staging — test)"，限额宽松，见
   [参考手册](deploy-reference.zh-CN.md#测试建议lets-encrypt-staging)）。
5. **Apply**——向导写入 `data/config.json`（权限 0600），服务端
   自行重启。盯住 `/setup/status`：它显示证书签发进度，就绪
   （**ready**）后显示有效期。

## 跳过向导（高级路径）

仅当你需要在首次启动前就把配置固定死时使用：在
`docker-compose.prod.yml` 旁写一个 `.env`。其中显式设置的值会压过
向导写的 `data/config.json`。域名托管在 DNSPod / 腾讯云的示例：

```sh
cat > .env <<'EOF'
OPENTUNNEL_DOMAIN=tunnel.example.com
ISSUER=acme
ACME_EMAIL=you@example.com
DNS_PROVIDER=dnspod
DNSPOD_ID=your-token-id
DNSPOD_KEY=your-token-key
EOF
docker compose -f docker-compose.prod.yml up -d
```

一律用占位值——真实域名、令牌 ID 与 Key 绝不入库。

## 已上线

访客 URL 带 `:8443` 后缀：
`https://<route>.<id>.tunnel.example.com:8443`。`ISSUER=acme` 下
证书链到公共根，访客无需任何信任配置、无需 `--ca-cert`。把官方
CLI 指向服务器并创建隧道：

```sh
export OPENTUNNEL_API=https://tunnel.example.com:8443
opentunnel route add 4096
```

**版本固定**：compose 文件默认指向 `:latest`——试跑没问题；生产
请固定 release tag，见
[operations.zh-CN.md](operations.zh-CN.md#升级与回滚)与
[参考手册](deploy-reference.zh-CN.md#镜像与版本固定)。

日常操作（建删隧道、自动续期、改配置）见
[operations.zh-CN.md](operations.zh-CN.md)。

## 出事了？

见 [FAQ](faq.zh-CN.md)——"向导卡在签发证书"和"CLI 连不上服务
器"最常见；证书问题继续看 [docs/acme.zh-CN.md](acme.zh-CN.md)。

---

返回 [deploy.zh-CN.md](deploy.zh-CN.md)。
