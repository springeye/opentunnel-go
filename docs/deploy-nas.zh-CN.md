[English](deploy-nas.md) | 简体中文

# NAS 部署

三条命令与 VPS 相同——区别在于路由器端口转发，以及 NAS 自身服
务已占用的端口。生产实例：域名 `tunnel.example.com`（占位符——
换成你自己的）。

## 开始前必须准备

| # | 前置条件 | 是否必须 | 说明 |
| --- | --- | --- | --- |
| 1 | 一个你自己控制的域名，DNS A 记录指向你的 NAS | 签真实证书时**必须** | ACME 需要公网域名 |
| 2 | DNS provider 的 API 凭据 | `ISSUER=acme` 时**必须** | ACME DNS-01 挑战使用——见[参考手册](deploy-reference.zh-CN.md#dns-provider-凭据) |
| 3 | **路由器端口转发一条（WAN → NAS）** | **必须** | 转发访客端口：**WAN 8443 → NAS 8443**。详解见[参考手册](deploy-reference.zh-CN.md#路由器端口转发要不要做nas) |
| 4 | Docker + Docker Compose | **必须** | 唯一的软件前置条件 |

**管理台 9090 绝不映射到公网**——只从局域网（或 SSH 隧道）访问。

## 三步部署

```sh
# 1. 把 compose 文件下载到一个空目录
curl -O https://raw.githubusercontent.com/springeye/opentunnel-go/main/docker-compose.prod.yml

# 2. 拉取镜像并启动
docker compose -f docker-compose.prod.yml pull
docker compose -f docker-compose.prod.yml up -d

# 3. （局域网内）浏览器打开 http://<NAS内网地址>:9090/，
#    按 setup 向导操作
```

向导各步骤与"每步你应该看到什么"见
[deploy-vps.zh-CN.md](deploy-vps.zh-CN.md#setup-向导逐步说明)——NAS
上完全相同。

## 已上线

访客 URL 带 `:8443` 后缀：
`https://<route>.<id>.tunnel.example.com:8443`。把 CLI 指向同一
端口并创建隧道：

```sh
export OPENTUNNEL_API=https://tunnel.example.com:8443
opentunnel route add 4096
```

客户端侧的细节——包括打印出的路由 URL 缺掉的 `:8443`——见
[客户端使用 → 非标端口（NAS 部署）](using.zh-CN.md#非标端口nas-部署)。

## NAS 上 443 已被占用时

两条出路，各一句话——细节见[参考手册](deploy-reference.zh-CN.md)：

- 改 relay 端口（`TLS_LISTEN`），保留 `:8443` URL 后缀；或
- 用 Docker 在 443 上跑 SNI 透传——仓库内置
  [`docker-compose.passthrough.yml`](https://github.com/springeye/opentunnel-go/blob/main/docker-compose.passthrough.yml)
  （见 [Docker 透传](deploy-reference.zh-CN.md#docker-透传)）。

**警告：** NAS 自带的反向代理（群晖 DSM 等）不能服务隧道域名——
它会终结 TLS、破坏 blind TLS 模型。它能合法做什么、以及 Docker
透传替代方案，见
[参考手册](deploy-reference.zh-CN.md#nas-自带反代群晖-dsm-等)。

## 出事了？

见 [FAQ](faq.zh-CN.md)——包括"家宽没有公网 IPv4（大内网）"那条。

---

返回 [deploy.zh-CN.md](deploy.zh-CN.md)。
