<script setup lang="ts">
import { ref, onMounted, onBeforeUnmount } from 'vue'
import { withBase } from 'vitepress'

const box = ref<HTMLElement | null>(null)
const a = ref('')
const b = ref('')
const shift = ref(0)

function tilt(e: PointerEvent) {
  const r = box.value!.getBoundingClientRect()
  const nx = (e.clientX - r.left) / r.width - 0.5, ny = (e.clientY - r.top) / r.height - 0.5
  a.value = `rotateY(${nx * 22}deg) rotateX(${-ny * 16}deg)`
  b.value = `rotateY(${nx * 31}deg) rotateX(${-ny * 22}deg) translateZ(40px)`
}
function reset() { a.value = ''; b.value = '' }
function onScroll() {
  if (!box.value) return
  const r = box.value.getBoundingClientRect()
  shift.value = ((r.top + r.height / 2 - window.innerHeight / 2) / window.innerHeight) * 60
}
onMounted(() => { window.addEventListener('scroll', onScroll, { passive: true }); onScroll() })
onBeforeUnmount(() => window.removeEventListener('scroll', onScroll))
</script>

<template>
  <div class="pp">
    <div class="tm-rv">
      <div class="tm-kicker">iPhone, iPad, Android</div>
      <h2 class="tm-h2">Your proxy.<br /><em>In your pocket.</em></h2>
      <p class="tm-lede">Native apps that talk to the same Traefik Manager. Check why something is down from the couch, fix it before you get up.</p>
      <div class="pp-stores">
        <a href="https://apps.apple.com/us/app/traefik-manager/id6826725061" target="_blank" rel="noopener noreferrer">App Store</a>
        <a href="https://play.google.com/store/apps/details?id=dev.chr0nzz.traefikmanager" target="_blank" rel="noopener noreferrer">Google Play</a>
        <a href="https://apps.obtainium.imranr.dev/redirect?r=obtainium://add/https://github.com/chr0nzz/traefik-manager-mobile" target="_blank" rel="noopener noreferrer">Obtainium</a>
        <a :href="withBase('/mobile')">Mobile docs</a>
      </div>
    </div>
    <div ref="box" class="pp-phones tm-rv" @pointermove="tilt" @pointerleave="reset">
      <div class="pp-phone pp-a" :style="{ transform: a, marginTop: shift + 'px' }">
        <img class="light-only" :src="withBase('/images/light-ios-dashboard.png')" alt="Traefik Manager on iPhone" loading="lazy" />
        <img class="dark-only" :src="withBase('/images/dark-ios-dashboard.png')" alt="Traefik Manager on iPhone" loading="lazy" />
      </div>
      <div class="pp-phone pp-b" :style="{ transform: b, marginTop: -shift + 'px' }">
        <img class="light-only" :src="withBase('/images/light-mobile-overview.png')" alt="Traefik Manager on Android" loading="lazy" />
        <img class="dark-only" :src="withBase('/images/dark-mobile-overview.png')" alt="Traefik Manager on Android" loading="lazy" />
      </div>
    </div>
  </div>
</template>

<style scoped>
.pp { display: grid; grid-template-columns: 1fr 1fr; gap: 40px; align-items: center; }
@media (max-width: 900px) { .pp { grid-template-columns: 1fr; } }
.pp-stores { display: flex; gap: 10px; flex-wrap: wrap; margin-top: 30px; }
.pp-stores a { text-decoration: none; padding: 11px 18px; border-radius: 12px; border: 1px solid var(--tm-line); font-weight: 600; font-size: 15px; background: var(--vp-c-bg-soft); color: var(--vp-c-text-1); transition: border-color .2s; }
.pp-stores a:hover { border-color: var(--vp-c-brand-2); }
.pp-phones { position: relative; height: 640px; perspective: 1400px; }
.pp-phone { position: absolute; width: 270px; border-radius: 42px; padding: 9px; background: #15181d; box-shadow: var(--tm-shadow); transform-style: preserve-3d; transition: transform .2s ease-out; }
.pp-phone img { display: block; width: 100%; border-radius: 34px; }
.pp-a { left: 8%; top: 10px; }
.pp-b { left: 46%; top: 80px; }
@media (max-width: 560px) { .pp-phones { height: 520px; } .pp-phone { width: 200px; } .pp-b { left: 38%; } }
</style>
