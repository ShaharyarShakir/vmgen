import { defineConfig } from 'astro/config';
import starlight from '@astrojs/starlight';
import starlightLinksValidator from 'starlight-links-validator';

const repo = 'https://github.com/ShaharyarShakir/vmgen';

export default defineConfig({
  site: 'https://shaharyarshakir.github.io',
  base: '/vmgen',
  trailingSlash: 'always',
  // the demo and the logo stay in ../docs, where the README uses them
  vite: { server: { fs: { allow: ['..'] } } },
  integrations: [
    starlight({
      title: 'vmgen',
      description: 'A small Debian machine for each project, ready in seconds.',
      logo: { src: '../docs/icon.svg', alt: '' },
      favicon: '/icon.svg',
      social: [{ icon: 'github', label: 'GitHub', href: repo }],
      editLink: { baseUrl: `${repo}/edit/main/site/` },
      customCss: [
        '@fontsource-variable/schibsted-grotesk',
        '@fontsource-variable/jetbrains-mono',
        './src/styles/theme.css',
      ],
      components: {
        Hero: './src/components/Hero.astro',
        Footer: './src/components/Footer.astro',
      },
      // plain boxes for commands instead of drawn terminal windows; long commands wrap, output keeps its columns
      expressiveCode: {
        defaultProps: { wrap: true, overridesByLang: { sh: { frame: 'none' }, text: { wrap: false } } },
        styleOverrides: { borderRadius: '0.6rem' },
      },
      // a link to a page or heading that does not exist fails the build
      plugins: [starlightLinksValidator()],
      sidebar: [
        { label: 'Start', items: ['install', 'first-project'] },
        {
          label: 'Guides',
          items: [
            'guides/databases',
            'guides/tools',
            'guides/editors',
            'guides/git',
            'guides/snapshots',
            'guides/untrusted-code',
            'guides/windows-and-gpu',
            'guides/dashboard',
            'guides/your-own-server',
          ],
        },
        {
          label: 'Reference',
          items: [
            'reference/vmgen-yaml',
            'reference/commands',
            'reference/presets',
            'reference/isolation',
            'reference/scripts',
            'reference/troubleshooting',
          ],
        },
      ],
    }),
  ],
});
