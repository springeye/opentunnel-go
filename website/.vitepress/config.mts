import { defineConfig } from 'vitepress'

export default defineConfig({
  srcDir: 'src',
  // Files live in src/en and src/zh; strip the en/ prefix so English
  // pages sit at the site root while Chinese stays under /zh/.
  rewrites: {
    'en/:rest*': ':rest*',
  },
  base: '/opentunnel-go/',
  lang: 'en-US',
  title: 'opentunnel-go',
  description:
    'Blind-TLS tunnel server in a single Go binary: devices behind NAT get a public HTTPS URL, the server never sees your traffic.',
  ignoreDeadLinks: false,

  locales: {
    root: {
      label: 'English',
      lang: 'en-US',
      themeConfig: {
        siteTitle: 'opentunnel-go',
        nav: [
          { text: 'Guides', link: '/docs/deploy' },
          { text: 'Reference', link: '/docs/deploy-reference' },
          { text: 'Community', link: '/CHANGELOG' },
        ],
        sidebar: {
          '/docs/': [
            {
              text: 'Guides',
              items: [
                { text: 'Choose your path', link: '/docs/deploy' },
                { text: 'Deploy on your LAN', link: '/docs/deploy-lan' },
                { text: 'Deploy on a VPS', link: '/docs/deploy-vps' },
                { text: 'Deploy on a home NAS', link: '/docs/deploy-nas' },
                { text: 'Configuration', link: '/docs/configuration' },
                { text: 'Certificates & ACME', link: '/docs/acme' },
                { text: 'Admin console', link: '/docs/admin-console' },
                { text: 'Client usage', link: '/docs/using' },
              ],
            },
            {
              text: 'Reference',
              items: [
                { text: 'Deploy reference', link: '/docs/deploy-reference' },
                { text: 'FAQ', link: '/docs/faq' },
                { text: 'Operations', link: '/docs/operations' },
              ],
            },
          ],
          '/': [
            {
              text: 'Community',
              items: [
                { text: 'Changelog', link: '/CHANGELOG' },
                { text: 'Contributing', link: '/CONTRIBUTING' },
                { text: 'Security', link: '/SECURITY' },
                { text: 'Code of conduct', link: '/CODE_OF_CONDUCT' },
              ],
            },
          ],
        },
        search: { provider: 'local' },
        outline: [2, 3],
        socialLinks: [{ icon: 'github', link: 'https://github.com/springeye/opentunnel-go' }],
        footer: {
          message: 'Released under the MIT License.',
          copyright:
            '<a href="https://github.com/springeye/opentunnel-go/blob/main/LICENSE">MIT Licensed</a> · <a href="https://github.com/springeye/opentunnel-go">GitHub</a>',
        },
      },
    },
    zh: {
      label: '简体中文',
      lang: 'zh-CN',
      themeConfig: {
        siteTitle: 'opentunnel-go',
        nav: [
          { text: '指南', link: '/zh/docs/deploy.zh-CN' },
          { text: '参考', link: '/zh/docs/deploy-reference.zh-CN' },
          { text: '社区', link: '/zh/CHANGELOG.zh-CN' },
        ],
        sidebar: {
          '/zh/docs/': [
            {
              text: '指南',
              items: [
                { text: '选择部署路径', link: '/zh/docs/deploy.zh-CN' },
                { text: '局域网部署', link: '/zh/docs/deploy-lan.zh-CN' },
                { text: 'VPS 部署', link: '/zh/docs/deploy-vps.zh-CN' },
                { text: '家庭 NAS 部署', link: '/zh/docs/deploy-nas.zh-CN' },
                { text: '配置参考', link: '/zh/docs/configuration.zh-CN' },
                { text: '证书与 ACME', link: '/zh/docs/acme.zh-CN' },
                { text: '管理控制台', link: '/zh/docs/admin-console.zh-CN' },
                { text: '客户端使用', link: '/zh/docs/using.zh-CN' },
              ],
            },
            {
              text: '参考',
              items: [
                { text: '部署参考', link: '/zh/docs/deploy-reference.zh-CN' },
                { text: '常见问题', link: '/zh/docs/faq.zh-CN' },
                { text: '运维手册', link: '/zh/docs/operations.zh-CN' },
              ],
            },
          ],
          '/zh/': [
            {
              text: '社区',
              items: [
                { text: '更新日志', link: '/zh/CHANGELOG.zh-CN' },
                { text: '参与贡献', link: '/zh/CONTRIBUTING.zh-CN' },
                { text: '安全策略', link: '/zh/SECURITY.zh-CN' },
                { text: '行为准则', link: '/zh/CODE_OF_CONDUCT.zh-CN' },
              ],
            },
          ],
        },
        search: { provider: 'local' },
        outline: [2, 3],
        socialLinks: [{ icon: 'github', link: 'https://github.com/springeye/opentunnel-go' }],
        footer: {
          message: '基于 MIT 许可证发布。',
          copyright:
            '<a href="https://github.com/springeye/opentunnel-go/blob/main/LICENSE">MIT 许可证</a> · <a href="https://github.com/springeye/opentunnel-go">GitHub</a>',
        },
      },
    },
  },
})
