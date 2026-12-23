<script setup lang="ts">
import { ref, onMounted, onBeforeUnmount } from 'vue'
import { withBase } from 'vitepress'

const SHOTS = [
  { img: 'dashboard', t: 'Dashboard', d: 'Every route as an app, with live health.', link: '/tab-dashboard' },
  { img: 'routes-cards', t: 'Routes', d: 'HTTP, TCP and UDP from every provider.', link: '/tab-routes' },
  { img: 'middlewares-cards', t: 'Middlewares', d: 'Build them from templates, see who uses them.', link: '/tab-middlewares' },
  { img: 'services-cards', t: 'Services', d: 'Load balancers, weighted and mirrored services.', link: '/tab-services' },
  { img: 'crowdsec', t: 'CrowdSec', d: 'Decisions and alerts. Ban and unban in a click.', link: '/tab-crowdsec' },
  { img: 'logs', t: 'Logs', d: 'The access log, live, with country and status.', link: '/tab-logs' },
  { img: 'certs', t: 'Certificates', d: 'Every certificate and when it expires.', link: '/tab-certs' },
  { img: 'route-map', t: 'Route Map', d: 'Live traffic on every path, CrowdSec blocks included.', link: '/tab-routemap' },
  { img: 'dashboard-icons', t: 'App launcher', d: 'Switch the dashboard to an icon grid.', link: '/tab-dashboard' },
]
const N = SHOTS.length, STEP = 360 / N

const gal = ref<HTMLElement | null>(null)
const ring = ref<HTMLElement | null>(null)
const front = ref(0)
const cardW = ref(560)
const radius = ref(800)
let angle = 0, vel = 0, drag = false, lastX = 0, moved = 0, raf = 0, visible = false
let io: IntersectionObserver | null = null

function size() {
  cardW.value = Math.min(560, window.innerWidth * 0.62)
  radius.value = cardW.value / 2 / Math.tan(Math.PI / N) + 40
}

function spin() {
  if (visible) {
    if (!drag) { vel *= 0.95; angle += vel; if (Math.abs(vel) < 0.02) angle -= 0.06 }
    if (ring.value) ring.value.style.transform = `translateZ(${-radius.value}px) rotateY(${angle}deg)`
    front.value = ((Math.round(-angle / STEP) % N) + N) % N
  }
  raf = requestAnimationFrame(spin)
}

function down(e: PointerEvent) { drag = true; moved = 0; lastX = e.clientX; vel = 0; gal.value?.setPointerCapture(e.pointerId) }
function move(e: PointerEvent) { if (!drag) return; const dx = e.clientX - lastX; lastX = e.clientX; moved += Math.abs(dx); angle += dx * 0.18; vel = dx * 0.18 }
function up(e: PointerEvent) {
  if (!drag) return
  drag = false
  gal.value?.releasePointerCapture?.(e.pointerId)
  if (moved > 6 || e.type !== 'pointerup') return
  const fig = (document.elementFromPoint(e.clientX, e.clientY) as HTMLElement | null)?.closest('figure[data-link]') as HTMLElement | null
  if (fig) window.location.href = withBase(fig.dataset.link || '/')
}

onMounted(() => {
  size()
  window.addEventListener('resize', size)
  const reduce = window.matchMedia('(prefers-reduced-motion: reduce)').matches
  io = new IntersectionObserver((es) => { visible = es[0].isIntersecting }, { threshold: 0.05 })
  if (gal.value) io.observe(gal.value)
  if (!reduce) raf = requestAnimationFrame(spin)
  else { visible = true; spin(); cancelAnimationFrame(raf) }
})
onBeforeUnmount(() => { cancelAnimationFrame(raf); io?.disconnect(); window.removeEventListener('resize', size) })
</script>

<template>
  <div ref="gal" class="sr" :style="{ height: Math.min(640, cardW * 0.9 + 140) + 'px' }" @pointerdown="down" @pointermove="move" @pointerup="up" @pointercancel="up">
    <div ref="ring" class="sr-ring">
      <figure v-for="(s, i) in SHOTS" :key="s.img" :class="{ front: i === front }" :data-link="s.link" :style="{ width: cardW + 'px', transform: `translate(-50%, -50%) rotateY(${i * STEP}deg) translateZ(${radius}px)` }">
        <img class="light-only" :src="withBase(`/images/light-${s.img}.png`)" :alt="s.t" loading="lazy" draggable="false" />
        <img class="dark-only" :src="withBase(`/images/dark-${s.img}.png`)" :alt="s.t" loading="lazy" draggable="false" />
      </figure>
    </div>
  </div>
  <a class="sr-cap" :href="withBase(SHOTS[front].link)"><b>{{ SHOTS[front].t }}</b><span>{{ SHOTS[front].d }}</span></a>
  <div class="sr-hint">drag to spin, click to read more</div>
</template>

<style scoped>
.sr { position: relative; margin-top: 40px; perspective: 2200px; cursor: grab; user-select: none; touch-action: pan-y; }
.sr:active { cursor: grabbing; }
.sr::after { content: ""; position: absolute; inset: 0; pointer-events: none; background: linear-gradient(90deg, var(--vp-c-bg) 0%, transparent 18%, transparent 82%, var(--vp-c-bg) 100%); }
.sr-ring { position: absolute; left: 50%; top: 46%; transform-style: preserve-3d; }
.sr-ring figure { position: absolute; margin: 0; left: 0; top: 0; border-radius: 12px; overflow: hidden; backface-visibility: hidden; box-shadow: 0 20px 60px rgba(0, 0, 0, .25), 0 0 0 1px var(--tm-line); background: var(--vp-c-bg-soft); filter: saturate(.6) brightness(.85); transition: filter .3s; cursor: pointer; }
.sr-ring figure.front { filter: none; }
.sr-ring figure img { display: block; width: 100%; pointer-events: none; }
.sr-cap { display: block; text-align: center; margin-top: -40px; position: relative; z-index: 2; text-decoration: none; }
.sr-cap:hover b { color: var(--vp-c-brand-1); }
.sr-cap b { font-size: 22px; letter-spacing: -0.02em; display: block; color: var(--vp-c-text-1); }
.sr-cap span { color: var(--vp-c-text-2); font-size: 15px; }
.sr-hint { text-align: center; font: 12px var(--vp-font-family-mono); color: var(--vp-c-text-3); margin-top: 10px; letter-spacing: .1em; text-transform: uppercase; }
</style>
