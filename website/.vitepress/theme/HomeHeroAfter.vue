<script setup>
import { withBase, useData } from 'vitepress'

const { frontmatter } = useData()
</script>

<template>
  <div v-if="frontmatter.hero?.heroImage" class="home-hero-image-block">
    <img
      :src="withBase(frontmatter.hero.heroImage)"
      :alt="frontmatter.hero.heroImageAlt || ''"
      loading="lazy"
    />
    <p v-if="frontmatter.hero.heroImageCaption" class="home-hero-image-caption">
      {{ frontmatter.hero.heroImageCaption }}
    </p>
  </div>
</template>

<style scoped>
.home-hero-image-block {
  max-width: 1152px;
  margin: 0 auto 48px;
  padding: 0 24px;
  text-align: center;
}
.home-hero-image-block img {
  width: 100%;
  border-radius: 12px;
  border: 1px solid var(--vp-c-divider);
  box-shadow: 0 8px 24px rgba(0, 0, 0, 0.08);
}
.home-hero-image-caption {
  color: var(--vp-c-text-2);
  font-size: 14px;
  margin-top: 12px;
}
</style>
