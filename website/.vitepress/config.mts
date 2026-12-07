import { defineConfig } from 'vitepress'

const repositoryName =
  process.env.GITHUB_REPOSITORY?.split('/').at(-1) ?? 'rf4_server_simulator'
const base = process.env.DOCS_BASE || (process.env.GITHUB_ACTIONS ? `/${repositoryName}/` : '/')

const githubUrl = 'https://github.com/OpenFisherCommunity/rf4_server_simulator'
const discordUrl = 'https://discord.gg/qaEQEG3TS'

export default defineConfig({
  lang: 'zh-CN',
  title: 'OpenFisherCommunity 文档',
  description: '俄罗斯钓鱼 4 单机模拟器与社区 Mod 生态文档',
  base,
  srcExclude: ['README.md'],
  lastUpdated: true,
  head: [
    ['link', { rel: 'icon', href: `${base}logo.png` }],
    ['meta', { name: 'theme-color', content: '#167f78' }],
    ['meta', { property: 'og:type', content: 'website' }],
    ['meta', { property: 'og:title', content: 'OpenFisherCommunity 文档' }],
    ['meta', {
      property: 'og:description',
      content: '俄罗斯钓鱼 4 单机模拟器与社区 Mod 生态文档'
    }]
  ],
  locales: {
    root: {
      label: '简体中文',
      lang: 'zh-CN'
    },
    en: {
      label: 'English',
      lang: 'en-US',
      link: '/en/',
      title: 'OpenFisherCommunity Docs',
      description: 'Documentation for the RF4 standalone simulator and community modding ecosystem',
      themeConfig: {
        nav: [
          { text: 'Guide', link: '/en/guide/' },
          { text: 'Gameplay', link: '/en/gameplay/' },
          { text: 'Development', link: '/en/development/' },
          { text: 'Community', link: '/en/community/' },
          { text: 'Download', link: `${githubUrl}/releases/latest` }
        ],
        sidebar: {
          '/en/guide/': [
            {
              text: 'Getting started',
              items: [
                { text: 'Overview', link: '/en/guide/' },
                { text: 'Quick start', link: '/en/guide/quick-start.html' },
                { text: 'Deployment', link: '/en/guide/deployment.html' }
              ]
            }
          ],
          '/en/gameplay/': [
            {
              text: 'Gameplay',
              items: [
                { text: 'Overview', link: '/en/gameplay/' },
                { text: 'Fishing mechanics', link: '/en/gameplay/fishing.html' },
                { text: 'Admin console', link: '/en/gameplay/admin.html' }
              ]
            }
          ],
          '/en/development/': [
            {
              text: 'Development',
              items: [
                { text: 'Overview', link: '/en/development/' },
                { text: 'Architecture', link: '/en/development/architecture.html' },
                { text: 'Debugging', link: '/en/development/debugging.html' }
              ]
            }
          ],
          '/en/community/': [
            {
              text: 'Community',
              items: [
                { text: 'Community and contribution', link: '/en/community/' }
              ]
            }
          ]
        },
        outline: { level: [2, 3], label: 'On this page' },
        docFooter: { prev: 'Previous', next: 'Next' },
        editLink: {
          pattern: `${githubUrl}/edit/main/website/:path`,
          text: 'Edit this page on GitHub'
        },
        footer: {
          message: 'This project is intended for local play, learning and research, and trusted LAN environments.',
          copyright: 'OpenFisherCommunity · MIT License'
        },
        lastUpdated: {
          text: 'Last updated',
          formatOptions: {
            dateStyle: 'medium',
            timeStyle: 'short'
          }
        },
        sidebarMenuLabel: 'Menu',
        returnToTopLabel: 'Return to top',
        darkModeSwitchLabel: 'Appearance',
        lightModeSwitchTitle: 'Switch to light mode',
        darkModeSwitchTitle: 'Switch to dark mode'
      }
    }
  },
  themeConfig: {
    logo: '/logo.png',
    siteTitle: 'OpenFisherCommunity',
    nav: [
      { text: '指南', link: '/guide/' },
      { text: '玩法', link: '/gameplay/' },
      { text: '开发', link: '/development/' },
      { text: '社区', link: '/community/' },
      { text: '下载', link: `${githubUrl}/releases/latest` }
    ],
    sidebar: {
      '/guide/': [
        {
          text: '开始使用',
          items: [
            { text: '指南概览', link: '/guide/' },
            { text: '快速开始', link: '/guide/quick-start.html' },
            { text: '部署方式', link: '/guide/deployment.html' }
          ]
        }
      ],
      '/gameplay/': [
        {
          text: '玩法',
          items: [
            { text: '玩法概览', link: '/gameplay/' },
            { text: '钓鱼机制', link: '/gameplay/fishing.html' },
            { text: '管理后台', link: '/gameplay/admin.html' }
          ]
        }
      ],
      '/development/': [
        {
          text: '开发',
          items: [
            { text: '开发概览', link: '/development/' },
            { text: '架构', link: '/development/architecture.html' },
            { text: '调试与排查', link: '/development/debugging.html' }
          ]
        }
      ],
      '/community/': [
        {
          text: '社区',
          items: [
            { text: '交流与贡献', link: '/community/' }
          ]
        }
      ]
    },
    search: {
      provider: 'local'
    },
    socialLinks: [
      { icon: 'github', link: githubUrl },
      { icon: 'discord', link: discordUrl }
    ],
    footer: {
      message: '本项目仅用于本地游玩、学习研究与可信局域网交流。',
      copyright: 'OpenFisherCommunity · MIT License'
    },
    outline: { level: [2, 3], label: '本页目录' },
    docFooter: { prev: '上一篇', next: '下一篇' },
    lastUpdated: {
      text: '最后更新于',
      formatOptions: {
        dateStyle: 'medium',
        timeStyle: 'short'
      }
    },
    editLink: {
      pattern: `${githubUrl}/edit/main/website/:path`,
      text: '在 GitHub 上编辑此页'
    },
    sidebarMenuLabel: '目录',
    returnToTopLabel: '返回顶部',
    darkModeSwitchLabel: '主题',
    lightModeSwitchTitle: '切换到浅色模式',
    darkModeSwitchTitle: '切换到深色模式'
  }
})
