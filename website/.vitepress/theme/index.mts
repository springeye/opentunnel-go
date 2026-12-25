// Extends the default theme with a home-hero-after slot that renders the
// landing page's hero screenshot (frontmatter hero.heroImage) between the
// hero and the feature grid. VitePress's home layout has no markdown
// slot there, so the image is provided through frontmatter + this slot.
import { h } from 'vue'
import DefaultTheme from 'vitepress/theme'
import HomeHeroAfter from './HomeHeroAfter.vue'

export default {
  extends: DefaultTheme,
  Layout() {
    return h(DefaultTheme.Layout, null, {
      'home-hero-after': () => h(HomeHeroAfter),
    })
  },
}
