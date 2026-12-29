[English](faq.md) | 简体中文

# 部署 FAQ

按"部署前 → 部署中 → 部署后运维"排序。

## 部署前

**一定要有域名吗？**
走 ACME 签真实证书就必须有——CA 要能访问你控制的公网域名。用
`ISSUER=local` 做局域网试跑则不需要：无域名、无 DNS、无凭据。见
[deploy-lan.zh-CN.md](deploy-lan.zh-CN.md)。

**一定要 80/443 端口吗？**
不需要。隧道默认跑在 **8443**（`TLS_LISTEN` 可改为任意空闲端
口），访客 URL 会带 `:8443` 后缀。443 只在想要无后缀的干净 URL
时才相关——见
[SNI 透传](deploy-reference.zh-CN.md#有反代sni-透传)，或把 relay
挪到 443。

**我家宽带没有公网 IPv4 怎么办？**
大内网（运营商级 NAT）下端口转发无效。用 IPv6 或内网穿透；两者
都超出本文档范围（见
[端口转发一节的说明](deploy-reference.zh-CN.md#路由器端口转发要不要做nas)）。

**NAS 自带的反向代理能直接给隧道用吗？**
不能——它是 HTTP 层的 TLS 终结型，会破坏 blind TLS 模型。它能做
什么（给管理台做 HTTPS 前置）以及 Docker 透传替代方案，见
[NAS 反代一节](deploy-reference.zh-CN.md#nas-自带反代群晖-dsm-等)。

## 部署中

**服务启动直接报 `ACME_EMAIL is required` 拒绝启动？**
说明环境变量或 `.env` 里**显式**设置了 `ISSUER=acme`，但配套凭据
没给全。两条出路：要么补齐 ACME 配置（`ACME_EMAIL`、
`DNS_PROVIDER` 及其凭据——见
[docs/acme.zh-CN.md](acme.zh-CN.md)）；要么删掉 `ISSUER` 这一行
（以及其它 `ACME_*`/`DNS_*` 行），让它们不再压过向导，启动后到
`http://<host>:9090/setup` 用向导完成全部配置。prod compose 对这
些变量默认只做空串透传，正是为了让向导说了算；空串永远不会触发
这条校验。启动错误信息本身也会提示向导路径。

**域名托管在 DNSPod / 腾讯云怎么配？**
在 setup 向导里选 `dnspod`，粘贴 DNSPod 令牌的 ID
（`DNSPOD_ID`）和 Key（`DNSPOD_KEY`）——在 console.dnspod.cn 的
「账户 → 管理 API 令牌」创建。对应的 `.env` 写法（跳过向导的高级
路径）：

```sh
ISSUER=acme
ACME_EMAIL=you@example.com
DNS_PROVIDER=dnspod
DNSPOD_ID=your-token-id
DNSPOD_KEY=your-token-key
```

一律用占位值——真实令牌 ID 与 Key 绝不入库。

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

**客户端提示无法解析隧道主机名？**
隧道访客主机名（`<route>.<id>.tunnel.example.com`）只被**通配符**
DNS 记录（`*` → 服务器 IP）覆盖——仅域名本身的 A 记录不够。通配符
天然多级：`*.tunnel.example.com` 同时覆盖 `<id>.tunnel.example.com`
与两级访客域名（RFC 4592 最近封闭节点合成语义；
[Cloudflare 通配符文档](https://developers.cloudflare.com/dns/manage-dns-records/reference/wildcard-dns-records/)
同样写明——"Wildcards are multi-level by default"）。先确认 DNS 服
务商处添加了通配符记录，然后解析一个两级名字验证：
`nslookup test.<id>.tunnel.example.com`（或
`dig +short test.<id>.tunnel.example.com`）必须返回服务器 IP。返回
不了，要么通配符记录缺失，要么尚未生效（等 TTL 过期，或回 DNS 面
板复查）。另外两件事也会破坏解析：给某个具体子域手工加过记录会把
该名字移出通配符覆盖（精确记录优先——不要在隧道域名下加杂散记录）；
在 Cloudflare 上隧道记录必须保持 **DNS only（灰云）**——橙云代理
的免费边缘证书只覆盖一级通配，两级名字在边缘 TLS 握手就失败，且
代理终结 TLS 会破坏盲 TLS 模型。最后用浏览器实际访问一次隧道
URL，确认出现的是该隧道自己的（Let's Encrypt）证书。完整记录表
见 [DNS 记录](deploy-vps.zh-CN.md#dns-记录)与
[域名的 DNS 记录](deploy-reference.zh-CN.md#域名的-dns-记录)。

**CLI 连不上服务器？**
`OPENTUNNEL_API` 要与路径匹配：直连是
`https://tunnel.example.com:8443`（带端口）；SNI 透传是
`https://tunnel.example.com`（不带端口）。local CA 下还必须信任
它：`opentunnel --ca-cert data/local-ca.pem route add 4096`；
ACME 下不需要 `--ca-cert`。

**NAS 部署后隧道 URL 打不开？**
最常见原因是 URL 缺 `:8443` 后缀：CLI 打印的路由 URL 不带端口，
用浏览器打开或分享前要手动补上 `:8443`——见
[非标端口（NAS 部署）](using.zh-CN.md#非标端口nas-部署)。配对链接
另有更省事的办法：隧道在线后跑
`opencode pair --url https://<route>.<id>.<domain>:8443`，即可打出
自带端口的新配对链接和可扫的二维码——见
[提示：获取带端口的新配对链接](using.zh-CN.md#提示获取带端口的新配对链接)。主机名
解析失败则检查通配符 DNS 记录；带端口仍无响应则检查路由器转发
（WAN 8443 → NAS 8443）——见
[端口转发](deploy-reference.zh-CN.md#路由器端口转发要不要做nas)。

**配对二维码扫不了 / 链接不带端口打不开？**
家宽下这是常态，不是故障：运营商普遍封锁入站 80/443/8080，你的
NAS 只能从**8443**进，而打印的链接与配对二维码都不带端口。放弃扫
码，改这么做：给打印的链接补上 `:8443`，把完整地址手动输进 app。
背景——为什么 8443 在 NAS 上是永久形态、如何验证外网可达——见
[为什么链接需要 :8443](deploy-nas.zh-CN.md#为什么链接需要-8443)。

**`pair --remote` 配对链接打不开？**
`opencode pair --remote` 是 OpenCode 远程配对路径——见
[配对 OpenCode Web UI 与 app](using.zh-CN.md#配对-opencode-web-ui-与-appopencode-pair)。
按顺序排查：（1）用自建中继时 `OPENTUNNEL_API` 必须在**两处**都设——
`opencode service set env OPENTUNNEL_API …`（后台 server）*和*命令前缀
（`OPENTUNNEL_API=… opencode pair --remote`，配对用的 shell）；漏设
一处是最常见原因。（2）NAS 部署下打印的链接不带端口——与路由 URL
一样手动补 `:8443`。（3）首次 `--remote` 会弹确认；非交互终端必须写
`opencode pair --remote --yes`，缺了它命令会在打印链接之前直接退出。

**`pair --remote` 报 "Timed out waiting for the remote tunnel"？**
按序排查：（1）两处 `OPENTUNNEL_API`——配对用的 shell 与后台服务
——必须指向**同一个**中继；用 `opencode service set env
OPENTUNNEL_API …` 设置后必须 `opencode service start`（`set` 会停服
务），并在同一终端 `echo $env:OPENTUNNEL_API` 确认后再重新 pair。
（2）服务器首次签发证书可能还没完成——**再跑一次** `pair
--remote`，证书 ready 后秒连。（3）机器 IPv6 不通时给服务配代理
（`opencode service set env HTTPS_PROXY …` 加 `NO_PROXY
localhost,127.0.0.1`，再 `service start`）。（4）加 `--print-logs
--log-level debug` 运行并查 `opencode.log`（`role=server`）：
`TunnelNotFoundError` 每约 30 秒一次，说明持久化的身份属于另一个
中继——见[切换中继](using.zh-CN.md#切换中继)与完整
[排障清单](using.zh-CN.md#排障timed-out-waiting-for-the-remote-tunnel)。

## 部署后运维

**怎么升级到新版本？**
拉新镜像（或 `docker compose -f docker-compose.prod.yml up -d
--build server` 重新构建）并重建容器——完整流程含升级前强制备份
见 [operations.zh-CN.md](operations.zh-CN.md#升级与回滚)。SQLite
schema 迁移在启动时自动应用，且只向前推进。

**怎么备份？**
首选：管理控制台的 **备份** 页一键创建在线快照并通过浏览器下载
（保留最近 5 份，不停机）。备选：`scripts/backup.sh` 做一致性在线
快照到 `data-backups/`——细节与恢复步骤见
[operations.zh-CN.md](operations.zh-CN.md#备份与恢复)。所有持久化
数据都在 `./data/`。

**忘记管理台密码？**
先停服务端，然后：

```sh
docker compose -f docker-compose.prod.yml run --rm server \
  opentunnel-server reset user [-all] [-yes]
```

（运行中也可 `docker compose -f docker-compose.prod.yml exec server opentunnel-server reset user`
——reset CLI 与 SQLite 存储安全共存。）账户清零后 setup 向导重新
打开，下一个注册者成为新 admin。见
[operations.zh-CN.md](operations.zh-CN.md#生产环境的管理控制台)。

**访客 URL 带的 `:8443` 能去掉吗？**
能，两条路：把 relay 本身挪到 443（前提是端口确实空闲），或在
前面加 SNI 透传反代——都是
[SNI 透传](deploy-reference.zh-CN.md#有反代sni-透传)的变体。

**想套 Cloudflare CDN？**
可以——见
[Cloudflare 在前](deploy-reference.zh-CN.md#cloudflare-在前)，覆盖
代理（模式 A）与仅 DNS（模式 B）两种拓扑及各自需要的
`TRUSTED_PROXY_RANGES` 配置。

---

返回 [deploy.zh-CN.md](deploy.zh-CN.md)。
