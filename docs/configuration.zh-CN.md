[English](configuration.md) | 简体中文

# 配置

所有配置通过环境变量提供；存在对应的 CLI flag，且两者同时设置时
flag 优先。setup 向导还会写入 `data/config.json`（见
[admin-console.zh-CN.md](admin-console.zh-CN.md)）。

**优先级**（从高到低）：显式设置的 CLI flag > 显式设置的环境变量 >
config 文件中的非空值 > 内置默认值。config 文件只保存向导收集的
条目（域名、issuer、ACME 邮箱、DNS provider 及其凭证、ACME
directory/EAB 字段、admin 监听地址）；因为保存 DNS 凭证，文件权限
为 0600。

## 通用

| 变量 | 默认值 | 含义 |
| --- | --- | --- |
| `OPENTUNNEL_DOMAIN` | `localhost` | 隧道域名；主机名形如 `<route>.<id>.<domain>` |
| `TLS_LISTEN` | `:8443` | SNI relay 监听地址 |
| `HTTP_LISTEN` | `:8080` | HTTP API 监听地址（`off` 表示关闭） |
| `HTTP_MODE` | `serve` | `serve`（该端口提供完整应用）或 `redirect`（`/health` 保持 200，其余 301 到 HTTPS） |
| `LOG_LEVEL` | `info` | 日志级别（stderr 日志） |
| `LOG_FORMAT` | `json` | `json`（每行一个对象）或 `text` |
| `DATABASE_FILE` | `./data/opentunnel.db` | SQLite 数据库路径 |
| `TRUSTED_PROXY_RANGES` | `off` | 这些 CIDR 内的代理可用 `CF-Connecting-IP` 指明客户端地址；未设置/`off` 时不信任任何代理，使用 TCP 对端地址 |
| `BUFFERED_BYTES_LIMIT` | `268435456` | 同一时刻驻留内存的连接数据字节数 |
| `CONFIG_FILE` | 数据库文件旁的 `config.json` | setup 向导写入的配置文件 |

## 证书

| 变量 | 默认值 | 含义 |
| --- | --- | --- |
| `ISSUER` | `local` | 证书签发方式：`local`（不安全的测试 CA，开发用）或 `acme`（标准 RFC 8555，见 [acme.zh-CN.md](acme.zh-CN.md)） |
| `TLS_CERT_FILE` / `TLS_KEY_FILE` | 未设置 | 显式指定 API 域名证书；两者要么都给要么都不给，优先于 issuer |
| `LOCAL_CA_FILE` | `./data/local-ca.pem` | local CA 证书的写出位置（仅 `local`） |
| `LOCAL_CA_VALIDITY_DAYS` | `90` | 本地签发证书的有效期，下限钳制为 45 天 |

## 超时、限流与背压

| 变量 | 默认值 | 含义 |
| --- | --- | --- |
| `CONNECTION_IDLE_TIMEOUT_MS` | `900000` | 被承载的连接双向静默达到该时长后重置 |
| `HALF_CLOSE_TIMEOUT_MS` | `60000` | 任一方向结束后，另一方向须在该时长内有数据流动 |
| `CREATE_RATE_PER_HOUR` / `CREATE_RATE_BURST` | `30` / `10` | 每个客户端地址（IPv6 按 /64）可创建的隧道数；`0` 关闭 |
| `ISSUANCE_RATE_PER_DAY` / `ISSUANCE_RATE_BURST` | `5` / `5` | 每条隧道每天可请求的新证书数（带新 CSR 的 bind）；`0` 关闭 |
| `ISSUANCE_BACKLOG_LIMIT` | `200` | 待处理证书任务超过该数量时，create 与 bind 返回 503；`0` 关闭 |

## 管理控制台

| 变量 | 默认值 | 含义 |
| --- | --- | --- |
| `ADMIN_LISTEN` | `off` | 管理控制台监听地址；`off` 时控制台完全不存在（见 [admin-console.zh-CN.md](admin-console.zh-CN.md)）。生产 compose 默认 `:9090` |
| `LOG_RING_LEVEL` | `info` | 控制台内存日志环形缓冲记录的最低级别（stderr 日志仍按 `LOG_LEVEL` 输出，不受影响） |

## ACME（`ISSUER=acme`）

| 变量 | 默认值 | 含义 |
| --- | --- | --- |
| `ACME_URL` | Let's Encrypt 生产环境（`https://acme-v02.api.letsencrypt.org/directory`） | ACME directory URL |
| `ACME_EMAIL` | 未设置 | ACME 账户联系邮箱（`acme` 下必填） |
| `ACME_EAB_KID` / `ACME_EAB_HMAC_KEY` | 未设置 | External account binding（ZeroSSL 用）；两者同时提供 |
| `ACME_ACCOUNT_KEY_JWK` | 未设置 | ACME 账户的 P-256 私钥 JWK；未设置时自动生成并存入数据库 |
| `ACME_CA_BUNDLE` | 未设置 | 访问 ACME 服务端端点的额外 PEM 根证书（Pebble 用） |
| `ACME_DNS_PROPAGATION_TIMEOUT_MS` | `10000` | 等待公共解析器看到 TXT 记录的时长；`0` 跳过 |
| `ACME_POLL_INTERVAL_MS` | `5000` | authorization/order 轮询之间的间隔 |
| `ISSUANCE_CONCURRENCY` | `4` | 同时进行的 ACME order 数；保留一个槽位给续期 |
| `ISSUANCE_RETRY_DELAY_MS` | `15000` | 第二次签发尝试前的延迟；之后按带抖动的指数退避增长，上限一小时 |

## DNS provider

| 变量 | 默认值 | 含义 |
| --- | --- | --- |
| `DNS_PROVIDER` | `cloudflare` | `cloudflare`、`dnspod`（已用真实凭证验证）、`aliyun`、`route53`、`huawei`（后四者尚未实测）、`exec`（钩子可执行文件）或 `challtestsrv`（Pebble 测试 DNS） |
| `DNS_HOOK` | 未设置 | `exec` 模式：以 `<hook> create|delete <name> <value>` 方式运行的可执行文件 |
| `CHALLTESTSRV_URL` | 未设置 | `challtestsrv` 模式：pebble-challtestsrv 管理 URL |
| `CLOUDFLARE_ZONE_ID` / `CLOUDFLARE_API_TOKEN` | 未设置 | Cloudflare provider 必填 |
| `DNSPOD_ID` / `DNSPOD_KEY` | 未设置 | DNSPod provider 必填（DNSPod token 的 ID 与 key） |
| `ALIYUN_ACCESS_KEY_ID` / `ALIYUN_ACCESS_KEY_SECRET` | 未设置 | 阿里云 provider 必填（AccessKey 对） |
| `AWS_ACCESS_KEY_ID` / `AWS_SECRET_ACCESS_KEY`（+ `AWS_SESSION_TOKEN`、`AWS_ROUTE53_HOSTED_ZONE_ID`） | 未设置 | Route 53 provider 必填（AccessKey 对、可选会话 token 与托管区 ID） |
| `HUAWEI_ACCESS_KEY` / `HUAWEI_SECRET_KEY`（+ `HUAWEI_ZONE_ID`） | 未设置 | 华为云 provider 必填（AK/SK 对与 zone ID） |
