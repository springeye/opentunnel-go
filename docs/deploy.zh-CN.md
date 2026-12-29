[English](deploy.md) | 简体中文

# 部署

三条命令加一个浏览器向导即可跑起来：

```sh
curl -O https://raw.githubusercontent.com/springeye/opentunnel-go/main/docker-compose.prod.yml
docker compose -f docker-compose.prod.yml pull
docker compose -f docker-compose.prod.yml up -d
```

然后浏览器打开 `http://<host>:9090/`，按 setup 向导操作。

## 你属于哪种情况？

| 你的情况 | 路径 |
| --- | --- |
| 手头有一台内网机器，想先看看效果 | [局域网试跑（零依赖路径）](deploy-lan.zh-CN.md) |
| 有一台带公网 IP 的 VPS（80/443 随便用） | [VPS 直连部署](deploy-vps.zh-CN.md) |
| 家用 NAS（80/443 通常已被占用） | [NAS 部署](deploy-nas.zh-CN.md) |

## 跑起来之后

- **参考手册**——端口、反代 / SNI 透传、Cloudflare、路由器端口转
  发、DNS provider 凭据、镜像与版本固定、环境变量：
  [deploy-reference.zh-CN.md](deploy-reference.zh-CN.md)
- **运维**——备份、恢复、数据目录权限、升级、回滚、改配置、账户
  与密码重置：[operations.zh-CN.md](operations.zh-CN.md)
- **FAQ**——[faq.zh-CN.md](faq.zh-CN.md)
- 配置变量：[configuration.zh-CN.md](configuration.zh-CN.md)
- **客户端使用**——服务器装好了，想把第一个本地应用暴露出去？安装
  官方 CLI、指向你的服务器、管理路由，以及 SDK 与 OpenCode 用法：
  [using.zh-CN.md](using.zh-CN.md)

## 用 Docker Compose 与 .env 自托管

配置分两层，优先级从高到低（显式环境变量 > `data/config.json` > 默认
值）：

1. **零配置部署 + 向导（推荐的首选路径）。** 两份 compose 文件对向导
   拥有的每个变量（域名、签发方式、ACME 邮箱、DNS provider 及其凭据）
   都只做 `${VAR:-}` 空串透传，而服务端把「存在但为空串」的环境变量
   视为「未显式设置」——因此全新机器完全不需要 `.env`。启动后打开
   `http://<host>:9090/setup`，向导把配置写入 `data/config.json`，重启
   或重建容器后依然生效。
2. **`.env`（高级路径：仅在需要跳过向导时使用）。** compose 文件里的
   每个变量都是 `${VAR:-default}` 形式，`docker compose` 会自动从项目
   根目录的 `.env` 文件读取 `${VAR}`。把带注释的模板
   [`.env.example`](https://github.com/springeye/opentunnel-go/blob/main/.env.example)
   复制为 `.env`，填入想在部署时就
   固定的值——`.env` 里显式设置的值会**压过**向导写的配置文件，这也
   正是模板保持全空/全注释、把决定权留给向导的原因：

```sh
cp .env.example .env
$EDITOR .env            # 例如 ISSUER=acme 与 ACME/DNS 变量
docker compose config   # 预览解析后的环境变量与端口
docker compose up -d server
```

`docker compose config` 会打印最终解析结果，是核对服务实际所见配置的
最快方式。prod compose 透传的完整变量清单见
`docker-compose.prod.yml` 的 "Wizard-owned passthrough" 注释块；静态
部署姿态（`HTTP_MODE=redirect`、日志格式、`ADMIN_LISTEN`、
`TRUSTED_PROXY_RANGES`）保持显式写死。

### DNS provider 凭据

`ISSUER=acme` 时，启动要求 `ACME_EMAIL`、合法的 `DNS_PROVIDER`
及其凭据；有缺失时服务拒绝启动，并在一条错误里**一次性列出**全部缺失
变量，而不是每次重启只报一个：

```text
ERROR fatal err="ISSUER=acme is missing required configuration: ACME_EMAIL (ACME account contact); CLOUDFLARE_ZONE_ID (required with DNS_PROVIDER=cloudflare); see docs/acme.md for a worked example
or unset ISSUER (and the other ACME_*/DNS_* variables) and configure through the setup wizard at http://<host>:9090/setup after boot"
```

向导（`http://<host>:9090/setup`）会收集同样的信息，所以最简单的路径
是在向导里填写。下面的 `.env` 方式只用于跳过向导。

示例（一律用占位值——真实凭据绝不入库）：

```sh
# Cloudflare
DNS_PROVIDER=cloudflare
CLOUDFLARE_ZONE_ID=your-zone-id
CLOUDFLARE_API_TOKEN=your-token

# DNSPod / 腾讯云（DNSPod 令牌：console.dnspod.cn -> 账户 -> 管理
# API 令牌；一个 "DNSPod Token" 包含 ID 和 Key 两部分）
DNS_PROVIDER=dnspod
DNSPOD_ID=your-token-id
DNSPOD_KEY=your-token-key
```

---

返回 [README](../README.zh-CN.md)。