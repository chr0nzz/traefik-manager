<script setup lang="ts">
import { onMounted, onBeforeUnmount } from 'vue'
import { withBase } from 'vitepress'
import YamlHero from './YamlHero.vue'
import SpotlightTour from './SpotlightTour.vue'
import ScreenRing from './ScreenRing.vue'
import PocketPhones from './PocketPhones.vue'
import TryDemo from './TryDemo.vue'

const ROW_A = ['Docker', 'Kubernetes', 'Swarm', 'Nomad', 'Consul', 'ECS', 'Redis', 'etcd', 'ZooKeeper', 'File']
const ROW_B = ["Let's Encrypt", 'CrowdSec', 'OIDC', 'Webhooks', 'Git backup', 'Agents', 'Unraid', 'umbrelOS', 'iOS', 'Android']

let io: IntersectionObserver | null = null
onMounted(() => {
  io = new IntersectionObserver((es) => es.forEach((e) => { if (e.isIntersecting) { e.target.classList.add('in'); io?.unobserve(e.target) } }), { threshold: 0.15 })
  document.querySelectorAll('.tm-landing .tm-rv').forEach((n) => io!.observe(n))
})
onBeforeUnmount(() => io?.disconnect())
</script>

<template>
  <div class="tm-landing">
    <YamlHero />

    <div class="tm-band" aria-hidden="true">
      <div class="tm-row"><span v-for="(w, i) in [...ROW_A, ...ROW_A]" :key="'a' + i">{{ w }}</span></div>
      <div class="tm-row rev"><span v-for="(w, i) in [...ROW_B, ...ROW_B]" :key="'b' + i">{{ w }}</span></div>
    </div>

    <section class="tm-sec">
      <div class="tm-rv">
        <div class="tm-kicker">A guided look</div>
        <h2 class="tm-h2">Everything you need.<br /><em>Right where you look.</em></h2>
        <p class="tm-lede">This is the real dashboard. Follow the light.</p>
      </div>
      <div class="tm-rv"><SpotlightTour /></div>
    </section>

    <section class="tm-sec">
      <div class="tm-rv">
        <div class="tm-kicker">Every screen</div>
        <h2 class="tm-h2">Nothing hidden<br /><em>in a config file.</em></h2>
        <p class="tm-lede">Spin it. Every tab is a real screenshot.</p>
      </div>
      <ScreenRing />
    </section>

    <section class="tm-sec">
      <PocketPhones />
    </section>

    <section class="tm-sec">
      <div class="tm-rv">
        <div class="tm-kicker">No screenshots needed</div>
        <h2 class="tm-h2">Don't take our word.<br /><em>Take it for a spin.</em></h2>
        <p class="tm-lede">A real Traefik and a real Traefik Manager, seeded with sample routes. Yours to break.</p>
      </div>
      <TryDemo />
    </section>

    <div class="tm-end">
      <h2 class="tm-h2 tm-rv">Stop writing YAML.<br /><em>Start managing Traefik.</em></h2>
      <div class="tm-btns tm-rv">
        <a class="tm-btn primary" :href="withBase('/overview')">Get started</a>
        <a class="tm-btn" href="https://github.com/chr0nzz/traefik-manager" target="_blank" rel="noopener noreferrer">GitHub</a>
        <a class="tm-btn" href="https://ko-fi.com/chr0nzz" target="_blank" rel="noopener noreferrer">Support on Ko-fi</a>
      </div>
    </div>

    <footer class="tm-foot">
      <span>Traefik Manager - GPL-3.0 - <a href="https://xyzlab.dev" target="_blank" rel="noopener noreferrer">xyzlab.dev</a></span>
      <span class="sp" />
      <a :href="withBase('/overview')">Docs</a>
      <a :href="withBase('/security')">Security</a>
      <a href="https://github.com/chr0nzz/traefik-manager/releases" target="_blank" rel="noopener noreferrer">Releases</a>
      <a href="https://github.com/chr0nzz/tm-demo" target="_blank" rel="noopener noreferrer">Demo</a>
    </footer>
  </div>
</template>
