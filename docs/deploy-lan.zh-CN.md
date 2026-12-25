[English](deploy-lan.md) | 简体中文

# 局域网试跑（零依赖路径）

**最快跑起来的方式**：保持默认 `ISSUER=local`（开发 compose 已经
如此）。不需要域名、DNS、API 凭据——内置本地测试 CA 即时签发一
切。

## 开始前必须准备

| # | 前置条件 | 是否必须 | 说明 |
| --- | --- | --- | --- |
| 1 | 一台有 Docker + Docker Compose 的机器 | **必须** | 唯一的软件前置条件 |
| 2 | 同内网的另一台设备当访客 | 可选 | 从第二台机器看隧道效果 |

需从本仓库的 clone 运行（开发 compose 文件 `docker-compose.yml`
不单独发布）。

## 步骤

```sh
docker compose up -d server
export OPENTUNNEL_API=http://localhost:8080
opentunnel --ca-cert data/local-ca.pem route add 4096
```

访客打开打印出的 URL，并需信任 `data/local-ca.pem`（用
`--cacert` 传入）。

## 限制

证书自签、浏览器不信任，且**无法从公网使用**（无 ACME、无真实域
名）——只用于开发和试跑。需要真实证书时，转向
[VPS 直连部署](deploy-vps.zh-CN.md)或[NAS 部署](deploy-nas.zh-CN.md)。

## 出事了？

见 [FAQ](faq.zh-CN.md)——特别是"证书不受信任"和"CLI 连不上服
务器"两条。配置变量见
[configuration.zh-CN.md](configuration.zh-CN.md)。

---

返回 [deploy.zh-CN.md](deploy.zh-CN.md)。
