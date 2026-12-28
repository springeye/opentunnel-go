[English](deploy-vps.md) | 简体中文

# VPS 直连部署

默认形态：`docker-compose.prod.yml` 在带公网 IP 的 VPS 上开箱即
用。生产实例：域名 `tunnel.example.com`（占位符——换成你自己的）。

## 开始前必须准备

| # | 前置条件 | 是否必须 | 说明 |
| --- | --- | --- | --- |
| 1 | 一个你自己控制的域名，DNS A 记录指向服务器 | 签真实证书时**必须** | ACME 需要公网域名 |
| 2 | DNS provider 的 API 凭据 | `ISSUER=acme` 时**必须** | ACME DNS-01 挑战使用；在第 3 步的 setup 向导里填写即可——**不需要** `.env`（`.env` 是跳过向导的高级路径，见[参考手册](deploy-reference.zh-CN.md)） |
| 3 | 防火墙/安全组放行入站 TCP **8443** | **必须** | **不需要 80/443。** 用 `TLS_LISTEN` 可改成任意空闲端口 |
| 4 | Docker + Docker Compose | **必须** | 唯一的软件前置条件 |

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
