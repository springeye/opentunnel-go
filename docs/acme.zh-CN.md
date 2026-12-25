[English](acme.md) | 简体中文

# 标准 ACME 签发

服务端通过标准 RFC 8555 ACME + DNS-01 挑战签发证书——已对
[Pebble](https://github.com/letsencrypt/pebble)（含 external
account binding）做端到端测试，实现参照上游 Rust 服务端的 ACME
客户端编写，因此可与 Let's Encrypt、ZeroSSL、Google Trust
Services、SSL.com 及其他合规 CA 配合使用。

## 在 Web 控制台里配置

下文全部内容都在 Web 控制台里完成——不需要 shell。setup 向导在
首次运行时收集这些配置，之后的 **Settings → Reconfigure the
server** 负责修改；两者都写入 `data/config.json`（见
[admin-console.zh-CN.md](admin-console.zh-CN.md) 与
[configuration.zh-CN.md](configuration.zh-CN.md) 的"配置是如何生效
的"）。

向导的**邮箱与证书签发商**步骤包含：

- **ACME 联系邮箱**——证书到期提醒发送到该邮箱。
- **CA 预设下拉框**，共七项：Let's Encrypt（生产环境）、
  Let's Encrypt（staging——测试，证书不受信任）、Google Trust
  Services（生产环境）、Google Trust Services（测试——证书不受
  信任）、ZeroSSL、SSL.com 与自定义 ACME directory。每个预设都
  自动填好 ACME directory URL。
- 需要 external account binding 的预设——ZeroSSL、两个 Google
  Trust Services 项和 SSL.com——会在同一表单里多出两个字段：
  **EAB Key ID** 与 **EAB HMAC key**（每个预设的提示说明了在哪里
  生成，例如 ZeroSSL 控制台的 Dashboard → Developers → ACME）。
  自定义预设改为要求填写 directory URL。

同一向导的**证书签发**步骤从下拉框选择 **DNS 服务商**，并展示
该服务商所需的凭证字段——确切字段名见下方
[DNS 服务商](#dns-服务商)。

点击 **Apply and restart** 之后，`/setup/status` 页面会显示签发
进度，直到第一张证书就绪。

之后要更换 CA、DNS 服务商或域名，走 **Settings → Reconfigure
the server**：就是同一个向导，已预填，留空的凭证字段保持原值。
更换 CA（或在 staging 与生产之间切换）意味着重新签发：一个
directory 下注册的账户与签发的证书在另一个 directory 无效。

调试时先在 CA 下拉框里选 **"Let's Encrypt (staging — test,
untrusted certificates)"**：staging 限额宽松、没有真实风险，但
证书**不被浏览器信任**。生效期间，setup 状态页和控制台都以
staging 徽章标注。调试完成后切回生产预设。

## DNS 服务商

DNS-01 验证需要在域名所属 zone 里临时建 TXT 记录，所以服务端
需要你 DNS 服务商的 API 凭证。在向导的证书签发步骤选择服务商并
填写其凭证字段（下面的字段名即表单标签；每个字段都有一个同义的
环境变量——见
[configuration.zh-CN.md](configuration.zh-CN.md)）：

- **Cloudflare**——zone 的 REST API。字段：**Zone ID**、
  **API Token（Zone:DNS:Edit 权限）**。**尚未实测**：逐行对照
  上游 provider 编写，但没有真实凭证可以验证。
- **DNSPod**——DNSPod 传统 API。字段：**Token ID**、
  **Token Key**。**已用真实凭证验证**，Let's Encrypt 生产环境，
  2026-12。
- **阿里云**——阿里云 DNS。字段：**AccessKey ID**、
  **AccessKey Secret**。**尚未实测**。
- **Route 53**——AWS Route 53。字段：**AccessKey ID**、
  **Secret Access Key**、**会话令牌**（可选）、**托管区域 ID**。
  **尚未实测**。
- **华为云**——华为云 DNS。字段：**Access Key (AK)**、
  **Secret Key (SK)**、**Zone ID**。**尚未实测**。
- **Exec**——你自己的脚本。字段：**Hook 可执行文件**，服务端以
  `<hook> create|delete <名称> <值>` 方式调用；两个操作都必须
  幂等。

另有一个 `challtestsrv`（Pebble 的测试 DNS）供测试使用，但不在
向导下拉框中——通过其环境变量配置（见
[configuration.zh-CN.md](configuration.zh-CN.md)）。无论哪个服务
商，服务端最多等 10 秒让公共解析器看到每条挑战记录（可配置，
`0` 跳过等待）。

## 签发行为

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
- 不安全的本地测试 CA（仅供开发和端到端冒烟测试）完全绕过
  ACME。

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
| Let's Encrypt | 不需要 | 90 天 | 默认 directory（`https://acme-v02.api.letsencrypt.org/directory`） |
| ZeroSSL | 需要 | 90 天 | `https://acme.zerossl.com/v2/DigitalCertificateServer` |
| Google Trust Services | 需要 | 90 天 | `https://dv.acme-v02.api.pki.goog/directory` |
| Buypass Go SSL | 需要 | 180 天 | `https://api.buypass.com/acme/directory` |
| SSL.com | 需要 | 90 天 | |
| Actalis | 不需要 | 90 天 | 免费额度面向意大利客户 |
| Sectigo / DigiCert / GlobalSign / Entrust | 视产品 | 视产品 | 付费 SKU 上的商业 ACME |
| step-ca / HashiCorp Vault PKI / EJBCA | 不适用 | 自定策略 | 自托管标准 ACME：用自定义 directory 预设指过去；用 `ACME_CA_BUNDLE`（PEM 文件）把它的根证书交给服务端，使 ACME directory 连接受信任，并把同一根证书发给客户端——官方 CLI 经 `--ca-cert` / `OPENTUNNEL_CA_CERT`（CLI 的变量），访客则依赖操作系统信任库 |

## 环境变量覆盖

向导收集的每个字段都有同义的环境变量——签发方式（`ISSUER`）、
directory URL（`ACME_URL`）、联系邮箱（`ACME_EMAIL`）、EAB 凭证
（`ACME_EAB_KID`/`ACME_EAB_HMAC_KEY`）、DNS 服务商
（`DNS_PROVIDER`）及各服务商凭证、DNS 传播等待
（`ACME_DNS_PROPAGATION_TIMEOUT_MS`）。显式设置的变量**优先于**
`data/config.json`，因此它们是自动化/无人值守场景的覆盖路径。
完整清单与默认值见
[configuration.zh-CN.md](configuration.zh-CN.md)。
