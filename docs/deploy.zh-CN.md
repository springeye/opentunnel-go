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

---

返回 [README](../README.zh-CN.md)。
