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

## 用 Docker Compose 与 .env 自托管

使用仓库内的 `docker-compose.yml`（而非免克隆的
`docker-compose.prod.yml`）部署时，整个服务通过变量插值配置：compose
文件中的每个变量都是 `${VAR:-default}` 形式，`docker compose` 会自动
从项目根目录的 `.env` 文件读取 `${VAR}`。把带注释的模板
[`.env.example`](../.env.example) 复制为 `.env`，按需取消注释：

```sh
cp .env.example .env
$EDITOR .env            # 例如 ISSUER=acme 与 ACME/DNS 变量
docker compose config   # 预览解析后的环境变量与端口
docker compose up -d server
```

`docker compose config` 会打印最终解析结果，是核对服务实际所见配置
的最快方式。

`ISSUER=acme` 时，启动要求 `ACME_EMAIL`、合法的 `DNS_PROVIDER`
及其凭据（如 cloudflare 需要 `CLOUDFLARE_ZONE_ID` +
`CLOUDFLARE_API_TOKEN`，exec 需要 `DNS_HOOK`）；有缺失时服务拒绝
启动，并在一条错误里**一次性列出**全部缺失变量，而不是每次重启只报
一个：

```text
ERROR fatal err="ISSUER=acme is missing required configuration: ACME_EMAIL (ACME account contact); CLOUDFLARE_ZONE_ID (required with DNS_PROVIDER=cloudflare); see docs/acme.md for a worked example"
```

---

返回 [README](../README.zh-CN.md)。