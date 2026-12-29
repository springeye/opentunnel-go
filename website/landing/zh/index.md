---
layout: home

hero:
  name: OpenTunnel-go
  text: 单二进制的盲 TLS 隧道服务端
  tagline: NAT 后面的设备获得公开的 HTTPS URL，服务端只转发流量、始终无法读取内容。
  actions:
    - theme: brand
      text: 开始部署
      link: /zh/docs/deploy.zh-CN
    - theme: alt
      text: GitHub
      link: https://github.com/springeye/OpenTunnel-go

  # 由主题的 home-hero-after 插槽渲染在 hero 与功能卡片之间
  # （见 website/.vitepress/theme/）。
  heroImage: /screenshots/dashboard.png
  heroImageAlt: OpenTunnel 管理控制台仪表盘
  heroImageCaption: 管理控制台仪表盘，运行于合成数据的演示环境。

features:
  - title: 局域网先试跑
    details: 用内置本地 CA 在局域网任意机器上跑起来，不需要域名、DNS 和证书购买。
    link: /zh/docs/deploy-lan.zh-CN
  - title: 部署到 VPS
    details: 一台带域名的廉价 VPS 加一个二进制和 Docker Compose，通过 ACME 全自动签发真实证书。
    link: /zh/docs/deploy-vps.zh-CN
  - title: 客户端接入使用
    details: 安装官方 CLI 或 SDK、指向你的服务器，把本地应用暴露出去——也可以直接在 OpenCode 会话里完成。
    link: /zh/docs/using.zh-CN
  - title: 家庭自托管
    details: 用自己的隧道服务器把家庭 NAS 或 homelab 服务暴露出去，流量端到端保持私密。
    link: /zh/docs/deploy-nas.zh-CN
---
