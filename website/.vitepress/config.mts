import { defineConfig } from 'vitepress'
import commands from './commands.json'

export default defineConfig({
  title: 'EVE CLI',
  description: 'Commands, authentication, and scripting for EVE Online’s ESI API.',
  lang: 'en-US',
  base: '/eve-cli/',
  markdown: { html: false },
  head: [['link', { rel: 'icon', href: '/eve-cli/favicon.svg' }]],
  themeConfig: {
    siteTitle: 'eve / CLI reference',
    nav: [
      { text: 'Get started', link: '/guide/getting-started' },
      { text: 'Commands', link: '/commands/' },
      { text: 'Behavior', link: '/reference' },
    ],
    sidebar: {
      '/commands/': [
        { text: 'CLI reference', items: [
          { text: 'Overview', link: '/commands/' },
          { text: 'eve · global options', link: '/commands/eve' },
        ] },
        ...commands,
      ],
      '/': [
        { text: 'Start here', items: [
          { text: 'Installation and first login', link: '/guide/getting-started' },
          { text: 'CLI reference', link: '/commands/' },
        ] },
        { text: 'Guides', items: [
          { text: 'API discovery and parameters', link: '/reference#discover-and-call-the-api' },
          { text: 'Output and pagination', link: '/reference#output-and-automation' },
          { text: 'Authentication and profiles', link: '/reference#eve-sso-and-character-profiles' },
          { text: 'NPC agent discovery', link: '/reference#npc-agent-discovery' },
          { text: 'Configuration and caching', link: '/reference#configuration' },
          { text: 'Release guide', link: '/releasing' },
        ] },
      ],
    },
    search: { provider: 'local' },
    outline: [2, 3],
    socialLinks: [{ icon: 'github', link: 'https://github.com/neoscrib/eve-cli' }],
    footer: { message: 'Independent community project. EVE Online is a trademark of CCP Games.' },
  },
})
