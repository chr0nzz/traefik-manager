<script setup lang="ts">
import { ref, onMounted, onBeforeUnmount } from 'vue'
import { withBase } from 'vitepress'

const STEPS = [
  { t: 'Problems come first', d: 'Something down? A banner tells you before you go looking.', x: 56, y: 14.8, w: 48, h: 6, link: '/tab-dashboard' },
  { t: 'Live health on every service', d: 'Router, service and middleware counts, with what is broken in red.', x: 68, y: 27, w: 14, h: 15, link: '/tab-services' },
  { t: 'Entry points at a glance', d: 'Ports, protocols, timeouts and how many routers use each.', x: 56, y: 53, w: 47, h: 22, link: '/tab-dashboard' },
  { t: 'Your apps, as a launcher', d: 'Routes grouped into categories with icons. Click one to open the app.', x: 47, y: 86, w: 42, h: 16, link: '/tab-dashboard' },
  { t: 'One click to add a route', d: 'Domain, backend, middlewares and HTTPS in one form. No file to open.', x: 95.3, y: 2.6, w: 6, h: 6, link: '/tab-routes' },
]

const cur = ref(0)
const playing = ref(false)
const spot = ref<HTMLElement | null>(null)
let timer = 0
let auto = true
let io: IntersectionObserver | null = null
let reduce = false

function go(i: number) {
  cur.value = i
  const s = STEPS[i], el = spot.value
  if (el) {
    el.style.setProperty('--sx', s.x + '%')
    el.style.setProperty('--sy', s.y + '%')
    el.style.setProperty('--sw', s.w + '%')
    el.style.setProperty('--sh', s.h + '%')
  }
  clearTimeout(timer)
  playing.value = false
  if (auto && !reduce) {
    requestAnimationFrame(() => { playing.value = true })
    timer = window.setTimeout(() => go((cur.value + 1) % STEPS.length), 5000)
  }
}

function pick(i: number) { auto = false; go(i) }

onMounted(() => {
  reduce = window.matchMedia('(prefers-reduced-motion: reduce)').matches
  auto = false
  go(0)
  auto = true
  io = new IntersectionObserver((es) => { if (es[0].isIntersecting) { go(cur.value); io?.disconnect() } }, { threshold: 0.4 })
  if (spot.value) io.observe(spot.value)
})
onBeforeUnmount(() => { clearTimeout(timer); io?.disconnect() })
</script>

<template>
  <div class="st">
    <div class="st-steps">
      <button v-for="(s, i) in STEPS" :key="s.t" class="st-step" :class="{ on: i === cur, play: i === cur && playing }" @click="pick(i)">
        <span class="st-n">0{{ i + 1 }}</span>
        <b>{{ s.t }}</b>
        <span class="st-d">{{ s.d }} <a :href="withBase(s.link)" @click.stop>Read more</a></span>
        <span class="st-bar"><i /></span>
      </button>
    </div>
    <div ref="spot" class="st-spot">
      <img class="light-only" :src="withBase('/images/light-dashboard.png')" alt="Traefik Manager dashboard" loading="lazy" />
      <img class="dark-only" :src="withBase('/images/dark-dashboard.png')" alt="Traefik Manager dashboard" loading="lazy" />
      <div class="st-dim" />
    </div>
  </div>
</template>

<style scoped>
.st { display: grid; grid-template-columns: 330px 1fr; gap: 40px; margin-top: 56px; align-items: center; }
@media (max-width: 980px) { .st { grid-template-columns: 1fr; } .st-steps { order: 2; } }
.st-steps { display: grid; gap: 6px; }
.st-step { text-align: left; border: 0; background: none; color: var(--vp-c-text-3); padding: 14px 16px 16px 52px; border-radius: 14px; cursor: pointer; font: inherit; position: relative; transition: background .25s, color .25s; }
.st-n { position: absolute; left: 16px; top: 16px; font: 12px var(--vp-font-family-mono); }
.st-step b { display: block; font-size: 17px; letter-spacing: -0.01em; }
.st-d { display: block; font-size: 14.5px; max-height: 0; overflow: hidden; transition: max-height .35s ease, margin .35s; line-height: 1.55; }
.st-d a { color: var(--vp-c-brand-1); text-decoration: none; white-space: nowrap; }
.st-step.on { background: var(--vp-c-bg-soft); color: var(--vp-c-text-1); }
.st-step.on .st-n { color: var(--vp-c-brand-2); }
.st-step.on .st-d { max-height: 110px; margin-top: 4px; color: var(--vp-c-text-2); }
.st-bar { position: absolute; left: 16px; right: 16px; bottom: 6px; height: 2px; background: var(--tm-line); border-radius: 2px; overflow: hidden; opacity: 0; }
.st-step.on .st-bar { opacity: 1; }
.st-bar i { display: block; height: 100%; width: 0; background: var(--vp-c-brand-2); }
.st-step.play .st-bar i { animation: st-fill 5s linear forwards; }
@keyframes st-fill { to { width: 100%; } }
.st-spot { position: relative; border-radius: 16px; overflow: hidden; box-shadow: var(--tm-shadow), 0 0 0 1px var(--tm-line); --sx: 50%; --sy: 50%; --sw: 30%; --sh: 30%; transition: --sx .8s cubic-bezier(.7, 0, .2, 1), --sy .8s cubic-bezier(.7, 0, .2, 1), --sw .8s cubic-bezier(.7, 0, .2, 1), --sh .8s cubic-bezier(.7, 0, .2, 1); }
.st-spot img { display: block; width: 100%; }
.st-dim { position: absolute; inset: 0; background: color-mix(in srgb, var(--vp-c-bg) 78%, transparent); backdrop-filter: blur(2.5px) grayscale(.6); -webkit-mask-image: radial-gradient(ellipse var(--sw) var(--sh) at var(--sx) var(--sy), transparent 88%, #000 100%); mask-image: radial-gradient(ellipse var(--sw) var(--sh) at var(--sx) var(--sy), transparent 88%, #000 100%); }
</style>
