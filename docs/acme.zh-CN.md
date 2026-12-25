[English](acme.md) | 简体中文

# 标准 ACME 签发（ISSUER=acme）

设置 `ISSUER=acme` 后，服务端通过标准 RFC 8555 ACME + DNS-01 挑战
签发证书——已对 [Pebble](https://github.com/letsencrypt/pebble)
（含 external account binding）做端到端测试，实现参照上游 Rust
服务端的 ACME 客户端编写，因此可与 Let's Encrypt、ZeroSSL、Google Trust Services、SSL.com
及其他合规 CA 配合使用：

**先走浏览器路径：** setup 向导——以及之后的 Settings →
Reconfigure——在 Web 控制台里完成这里的全部配置：CA 预设、所需
的 EAB 凭证、DNS provider 及其凭证字段、ACME 联系邮箱，并写入
`data/config.json`。下面的环境变量是覆盖路径（显式设置的变量
优先于 config 文件）。CA 预设下拉框覆盖 Let's Encrypt 生产与
staging、Google Trust Services（生产与测试）、ZeroSSL 与
SSL.com，directory URL 均自动填好——见
[admin-console.zh-CN.md](admin-console.zh-CN.md) 与
[configuration.zh-CN.md](configuration.zh-CN.md)（"配置是如何
生效的"）。

覆盖路径示例（环境变量）：

```sh
# Let's Encrypt（默认 ACME_URL 即生产 directory）
ISSUER=acme \
ACME_EMAIL=you@example.com \
DNS_PROVIDER=cloudflare \
CLOUDFLARE_ZONE_ID=your-zone-id \
CLOUDFLARE_API_TOKEN=your-token \
./opentunnel-server
```

覆盖路径示例（环境变量）：

```sh
# ZeroSSL（必须 external account binding）
ISSUER=acme \
ACME_URL=https://acme.zerossl.com/v2/DigitalCertificateServer \
ACME_EMAIL=you@example.com \
ACME_EAB_KID=your-key-id \
ACME_EAB_HMAC_KEY=your-hmac-key \
DNS_PROVIDER=exec \
DNS_HOOK=/usr/local/bin/dns-hook \
./opentunnel-server
```

- ACME 账户密钥是 P-256 私钥 JWK：预先设置 `ACME_ACCOUNT_KEY_JWK`
  可在多次部署间复用同一 CA 账户；不设置则首次使用时自动生成并
  存入数据库。
- DNS provider（`DNS_PROVIDER`）：`cloudflare`（zone 的 REST API
  ——**尚未实测**：逐行对照上游 provider 编写，但没有真实凭证可以
  验证）、`dnspod`（DNSPod 传统 API，token ID + key——**已用真实
  凭证验证**，Let's Encrypt 生产环境，2026-12）、`aliyun`（阿里云
  DNS，AccessKey 对——**尚未实测**）、`route53`（AWS Route 53，
  AccessKey 对 + 托管区 ID——**尚未实测**）、`huawei`（华为云 DNS，
  AK/SK 对 + zone ID——**尚未实测**）、`exec`（`DNS_HOOK` 以
  `<hook> create|delete <name> <value>` 方式运行；两个操作都必须
  幂等）或 `challtestsrv`（`CHALLTESTSRV_URL`，Pebble 的测试
  DNS）。服务端最多等 `ACME_DNS_PROPAGATION_TIMEOUT_MS`（10 秒，
  `0` 跳过）让公共解析器看到每条挑战记录。
- 签发在持久化任务中运行（每个任务两分钟租约，order 运行期间由
  runner 续租），重启后从断点继续。瞬时失败（超时、5xx、带
  Retry-After 的 429、坏 nonce、待完成的 authorization）按带抖动
  的指数退避重试，直到任务入队满一天（`ISSUANCE_RETRY_DELAY_MS`，
  基数 15 秒，间隔上限一小时）；永久失败（标识符被拒、CSR 不合
  法、缺配置）立即失败；无法归类的尝试三次（`ISSUANCE_CONCURRENCY`，
  4——保留一个槽位给续期）。
- 过去 90 天活跃的隧道在到期前 30 天触发续期，续期在一天内错开，
  避免同时签发的证书同时续期。
- API 域名自身的证书走同样的任务队列，按隧道证书一样续期；
  `TLS_CERT_FILE`/`TLS_KEY_FILE` 仍然优先。
- `ISSUER=local` 继续用不安全的本地测试 CA 签发一切——仅供开发和
  端到端冒烟测试使用。

## Let's Encrypt staging

调试时先对 Let's Encrypt 的 staging directory 签发——限额宽松，
没有真实风险，但证书**不被浏览器信任**。在向导的邮箱与 CA 步骤
选择 "Let's Encrypt (staging — test)" 预设：它会把 `acme_url` 写
进 `data/config.json`，生效期间 setup 状态页和控制台都以 staging
徽章标注。环境变量对照：

```sh
ISSUER=acme \
ACME_URL=https://acme-staging-v02.api.letsencrypt.org/directory \
ACME_EMAIL=you@example.com \
DNS_PROVIDER=cloudflare \
CLOUDFLARE_ZONE_ID=your-zone-id \
CLOUDFLARE_API_TOKEN=your-token \
./opentunnel-server
```

staging 与生产之间切换——或经同一下拉框/重新配置向导换成别的
CA（ZeroSSL、Google Trust Services、SSL.com、自定义）——意味着
重写配置并重新签发：一个 directory 下注册的账户与签发的证书在
另一个 directory 无效。

## CSR 要求

证书 bind 的 CSR 必须满足协议的 provisioning-key 规则（见上游
[`docs/protocol.md`](https://github.com/anomalyco/opentunnel/blob/dev/docs/protocol.md)）：

- 密钥必须是 **ECDSA P-256**，以 **ECDSA-SHA256** 签名。Ed25519
  与 RSA 密钥会被拒绝。
- 名称必须是 `<tunnel-id>.<domain>` 或其通配符
  `*.<tunnel-id>.<domain>`。不支持自定义隧道名——服务端在创建隧
  道时分配随机主机名，CSR 的名称必须与之匹配。

生成匹配的密钥与 CSR：

```sh
openssl req -new -newkey ec -pkeyopt ec_paramgen_curve:P-256 \
  -nodes -keyout tunnel-key.pem -out tunnel.csr \
  -subj "/CN=<tunnel-id>.<domain>"
```

## 已知兼容的 ACME CA

ACME 客户端是标准的 RFC 8555 + DNS-01 + 可选 external account
binding，任何合规 CA 都应可用。已对 Pebble 做端到端验证；下表为
各公共 CA 免费额度的情况，截至 **2026-12-23**。免费条款会随时间
变化——请以各 CA 官网为准。自动化测试只覆盖 Pebble；验证真实 CA
需要域名和 DNS 凭证。向导的 CA 预设下拉框覆盖 Let's Encrypt
生产与 staging、Google Trust Services（生产与测试）、ZeroSSL 与
SSL.com，directory URL 自动填好。

| CA | EAB | 最长有效期 | 备注 |
| --- | --- | --- | --- |
| Let's Encrypt | 不需要 | 90 天 | 默认 `ACME_URL`（`https://acme-v02.api.letsencrypt.org/directory`） |
| ZeroSSL | 需要 | 90 天 | `ACME_URL=https://acme.zerossl.com/v2/DigitalCertificateServer` |
| Google Trust Services | 需要 | 90 天 | `https://dv.acme-v02.api.pki.goog/directory` |
| Buypass Go SSL | 需要 | 180 天 | `https://api.buypass.com/acme/directory` |
| SSL.com | 需要 | 90 天 | |
| Actalis | 不需要 | 90 天 | 免费额度面向意大利客户 |
| Sectigo / DigiCert / GlobalSign / Entrust | 视产品 | 视产品 | 付费 SKU 上的商业 ACME |
| step-ca / HashiCorp Vault PKI / EJBCA | 不适用 | 自定策略 | 自托管标准 ACME：把 `ACME_URL` 指过去；用 `ACME_CA_BUNDLE`（PEM 文件）把它的根证书交给服务端，使 ACME directory 连接受信任，并把同一根证书发给客户端——官方 CLI 经 `--ca-cert` / `OPENTUNNEL_CA_CERT`（CLI 的变量），访客则依赖操作系统信任库 |
