<script setup lang="ts">
import { ref, onMounted, onBeforeUnmount, watch } from 'vue'
import { useData, withBase } from 'vitepress'

const { isDark } = useData()
const hero = ref<HTMLElement | null>(null)
const wall = ref<HTMLCanvasElement | null>(null)
const frame = ref<HTMLElement | null>(null)
const copy = ref<HTMLElement | null>(null)
const strike = ref<HTMLElement | null>(null)
const after = ref<HTMLElement | null>(null)
const counter = ref<HTMLElement | null>(null)
const lines = ref<HTMLElement | null>(null)
const cue = ref<HTMLElement | null>(null)

const YAML = [
  'http:', '  routers:', '    jellyfin:', '      rule: Host(`jellyfin.example.com`)', '      entryPoints:', '        - websecure', '      middlewares:', '        - crowdsec@file', '        - security-headers@file', '      service: jellyfin-service', '      tls:', '        certResolver: cloudflare',
  '    grafana:', '      rule: Host(`grafana.example.com`)', '      entryPoints:', '        - websecure', '      middlewares:', '        - authelia@file', '      service: grafana-service', '      tls:', '        certResolver: cloudflare',
  '  middlewares:', '    authelia:', '      forwardAuth:', '        address: http://authelia:9091/api/verify', '        trustForwardHeader: true', '        authResponseHeaders:', '          - Remote-User', '          - Remote-Groups',
  '    security-headers:', '      headers:', '        stsSeconds: 31536000', '        stsIncludeSubdomains: true', '        frameDeny: true', '        contentTypeNosniff: true', '        browserXssFilter: true',
  '    crowdsec:', '      plugin:', '        bouncer:', '          enabled: true', '          crowdsecMode: live', '          crowdsecLapiKey: ********',
  '  services:', '    jellyfin-service:', '      loadBalancer:', '        servers:', '          - url: http://10.0.10.11:8096', '        healthCheck:', '          path: /health', '          interval: 10s',
  '    grafana-service:', '      loadBalancer:', '        servers:', '          - url: http://10.0.20.11:3000', '        passHostHeader: true',
  'tls:', '  options:', '    modern:', '      minVersion: VersionTLS13', '      sniStrict: true', '      curvePreferences:', '        - X25519', '        - CurveP384',
  'tcp:', '  routers:', '    postgres:', '      rule: HostSNI(`db.example.com`)', '      entryPoints:', '        - postgres', '      service: postgres', '      tls:', '        passthrough: true',
  '  services:', '    postgres:', '      loadBalancer:', '        servers:', '          - address: 10.0.30.4:5432',
  'udp:', '  routers:', '    wireguard:', '      entryPoints:', '        - wireguard-udp', '      service: wireguard', '  services:', '    wireguard:', '      loadBalancer:', '        servers:', '          - address: 10.0.0.1:51820',
]

type Rgb = [number, number, number]
interface Particle {
  ch: string; x: number; y: number; kind: 'key' | 'val' | 'dim' | 'str'
  ox: number; oy: number; gx: number; gy: number; tx: number; ty: number
  sw: number; d: number; c0: Rgb; c1?: Rgb
}

let cleanup: (() => void) | null = null
let resample: () => void = () => {}

function palette(dark: boolean) {
  return dark
    ? { key: [108, 182, 255] as Rgb, val: [141, 219, 140] as Rgb, dim: [91, 101, 115] as Rgb, str: [165, 214, 255] as Rgb, bg: [8, 9, 11] as Rgb }
    : { key: [5, 80, 174] as Rgb, val: [17, 99, 41] as Rgb, dim: [140, 149, 159] as Rgb, str: [10, 48, 105] as Rgb, bg: [247, 246, 242] as Rgb }
}

onMounted(() => {
  const cv = wall.value!
  const ctx = cv.getContext('2d')!
  const reduce = window.matchMedia('(prefers-reduced-motion: reduce)').matches
  const imgs = { light: new Image(), dark: new Image() }
  imgs.light.src = withBase('/images/light-dashboard.png')
  imgs.dark.src = withBase('/images/dark-dashboard.png')
  let W = 0, H = 0, P: Particle[] = [], cell = 8, cellH = 8
  const FR = { x: 0, y: 0, w: 0, h: 0, gc: 0, gr: 0 }
  const mouse = { x: -9999, y: -9999 }
  let ready = false, dirty = true, lastP = -1, shone = false, raf = 0

  const clamp = (v: number, a: number, b: number) => (v < a ? a : v > b ? b : v)
  const ease = (t: number) => (t < 0.5 ? 4 * t * t * t : 1 - Math.pow(-2 * t + 2, 3) / 2)

  function layout() {
    const dpr = Math.min(window.devicePixelRatio || 1, 2)
    W = cv.clientWidth; H = cv.clientHeight
    cv.width = W * dpr; cv.height = H * dpr
    ctx.setTransform(dpr, 0, 0, dpr, 0, 0)
    const fs = W < 700 ? 10 : 12, lh = Math.round(fs * 1.62)
    ctx.font = `${fs}px ${getComputedStyle(document.documentElement).getPropertyValue('--vp-font-family-mono') || 'monospace'}`
    const cw = ctx.measureText('M').width
    const colChars = 48, gutter = 3, colW = (colChars + gutter) * cw
    const cols = Math.max(1, Math.floor((W - 40) / colW)), rows = Math.floor((H - 30) / lh)
    const ox = (W - cols * colW + gutter * cw) / 2, oy = (H - rows * lh) / 2 + lh * 0.8
    const c = palette(isDark.value)
    let li = 0
    let list: Particle[] = []
    for (let col = 0; col < cols; col++) {
      for (let r = 0; r < rows; r++) {
        const line = YAML[li++ % YAML.length], colon = line.indexOf(':'), isList = /^\s*- /.test(line)
        for (let k = 0; k < line.length && k < colChars; k++) {
          const ch = line[k]
          if (ch === ' ') continue
          const kind = isList && k <= line.indexOf('-') ? 'dim' : colon > -1 && k < colon ? 'key' : k === colon ? 'dim' : line.includes('`') ? 'str' : 'val'
          list.push({ ch, x: ox + col * colW + k * cw, y: oy + r * lh, kind, ox: 0, oy: 0, gx: 0, gy: 0, tx: 0, ty: 0, sw: 0, d: 0, c0: c[kind] })
        }
      }
    }
    const max = W < 700 ? 2600 : 8000
    if (list.length > max) {
      const step = list.length / max
      list = Array.from({ length: max }, (_, i) => list[Math.floor(i * step)])
    }
    list.sort((a, b) => a.y - b.y || a.x - b.x)
    let fw = Math.min(W * 0.86, 1280), fh = (fw * 9) / 16
    if (fh > H * 0.7) { fh = H * 0.7; fw = (fh * 16) / 9 }
    FR.x = (W - fw) / 2; FR.y = (H - fh) / 2 + 10; FR.w = fw; FR.h = fh
    const f = frame.value!
    f.style.left = FR.x + 'px'; f.style.top = FR.y + 'px'; f.style.width = FR.w + 'px'; f.style.height = FR.h + 'px'
    after.value!.style.top = FR.y + FR.h + 22 + 'px'
    const n = list.length, c0 = Math.sqrt((fw * fh) / n)
    const gc = Math.max(1, Math.round(fw / c0)), gr = Math.max(1, Math.floor(n / gc))
    cell = fw / gc; cellH = fh / gr
    const total = gc * gr
    list.forEach((p, i) => {
      const idx = i % total, cx = idx % gc, cy = Math.floor(idx / gc)
      p.gx = cx; p.gy = cy; p.tx = FR.x + cx * cell; p.ty = FR.y + cy * cellH
      p.sw = (Math.random() - 0.5) * 220
      p.d = 0.42 * (0.55 * Math.random() + 0.45 * (p.x / W))
    })
    P = list; FR.gc = gc; FR.gr = gr
    sample()
  }

  function sample() {
    const img = isDark.value ? imgs.dark : imgs.light
    if (!img.complete || !img.naturalWidth || !FR.gc) return
    const oc = document.createElement('canvas')
    oc.width = FR.gc; oc.height = FR.gr
    const o = oc.getContext('2d')!
    o.drawImage(img, 0, 0, FR.gc, FR.gr)
    const data = o.getImageData(0, 0, FR.gc, FR.gr).data
    const c = palette(isDark.value), bg = c.bg, k = isDark.value ? 1.9 : 1.35
    P.forEach((p) => {
      const i = (p.gy * FR.gc + p.gx) * 4
      p.c1 = [0, 1, 2].map((j) => clamp(bg[j] + (data[i + j] - bg[j]) * k, 0, 255)) as Rgb
      p.c0 = c[p.kind]
    })
    ready = true; dirty = true
  }
  resample = () => { sample(); dirty = true }
  imgs.light.onload = imgs.dark.onload = sample

  function progress() {
    const r = hero.value!.getBoundingClientRect()
    return clamp(-r.top / (r.height - window.innerHeight), 0, 1)
  }

  function draw() {
    const p = reduce ? 1 : progress()
    const m = clamp((p - 0.1) / 0.62, 0, 1)
    const fade = clamp((p - 0.74) / 0.12, 0, 1)
    copy.value!.style.opacity = String(1 - clamp((p - 0.02) / 0.16, 0, 1))
    copy.value!.style.transform = `translateY(${-p * 160}px) scale(${1 - p * 0.15})`
    strike.value!.style.setProperty('--strike', String(clamp(p / 0.08, 0, 1)))
    cue.value!.style.opacity = p > 0.02 ? '0' : '1'
    frame.value!.style.opacity = String(fade)
    frame.value!.style.transform = `scale(${0.985 + fade * 0.015})`
    if (fade >= 1 && !shone) { frame.value!.classList.add('shine'); shone = true }
    if (fade < 0.5 && shone) { frame.value!.classList.remove('shine'); shone = false }
    const a = clamp((p - 0.84) / 0.08, 0, 1)
    after.value!.style.opacity = String(a)
    after.value!.style.transform = `translateY(${(1 - a) * 20}px)`
    counter.value!.style.opacity = String(clamp((p - 0.3) / 0.1, 0, 1) * (1 - clamp((p - 0.9) / 0.08, 0, 1)))
    lines.value!.textContent = String(Math.round(YAML.length * (1 - m)))
    cv.style.opacity = String(1 - fade)
    if (!ready || (!dirty && p === lastP && m > 0)) return
    lastP = p; dirty = false
    ctx.clearRect(0, 0, W, H)
    if (fade >= 1) return
    let moving = false
    for (const q of P) {
      if (m === 0) {
        const dx = q.x - mouse.x, dy = q.y - mouse.y, dd = dx * dx + dy * dy, R = 120
        let tx = 0, ty = 0
        if (dd < R * R) {
          const dist = Math.sqrt(dd) || 1, f = (1 - dist / R) * 34
          tx = (dx / dist) * f; ty = (dy / dist) * f
        }
        q.ox += (tx - q.ox) * 0.14; q.oy += (ty - q.oy) * 0.14
        if (Math.abs(q.ox - tx) > 0.3 || Math.abs(q.oy - ty) > 0.3) moving = true
      }
      const t = clamp((m - q.d) / 0.58, 0, 1), e = ease(t)
      const sx = q.x + q.ox * (1 - e), sy = q.y + q.oy * (1 - e)
      const swirl = Math.sin(e * Math.PI)
      const x = sx + (q.tx - sx) * e + swirl * q.sw * 0.35, y = sy + (q.ty - sy) * e - swirl * q.sw * 0.5
      const c0 = q.c0, c1 = q.c1 || c0, ce = clamp((e - 0.25) / 0.6, 0, 1)
      const r = c0[0] + (c1[0] - c0[0]) * ce, g = c0[1] + (c1[1] - c0[1]) * ce, b = c0[2] + (c1[2] - c0[2]) * ce
      ctx.fillStyle = `rgba(${r | 0},${g | 0},${b | 0},${0.5 + 0.5 * e})`
      if (e < 0.42) {
        ctx.fillText(q.ch, x, y)
      } else {
        const gk = 0.35 + 0.62 * clamp((e - 0.42) / 0.58, 0, 1)
        const s = cell * gk, sh = cellH * gk
        ctx.fillRect(x + (cell - s) / 2, y + (cellH - sh) / 2, s, sh)
      }
    }
    if (m > 0) {
      const c = palette(isDark.value).key
      ctx.strokeStyle = `rgba(${c.join(',')},${Math.min(m * 3, 1) * 0.35})`
      ctx.lineWidth = 1
      ctx.setLineDash([4, 6])
      ctx.strokeRect(FR.x - 8.5, FR.y - 8.5, FR.w + 17, FR.h + 17)
      ctx.setLineDash([])
    }
    if (moving || (m > 0 && m < 1)) dirty = true
  }

  function loop() { draw(); raf = requestAnimationFrame(loop) }
  const onMove = (e: PointerEvent) => { const r = cv.getBoundingClientRect(); mouse.x = e.clientX - r.left; mouse.y = e.clientY - r.top; dirty = true }
  const onLeave = () => { mouse.x = mouse.y = -9999; dirty = true }
  const onScroll = () => { dirty = true }
  let rz = 0
  const onResize = () => { clearTimeout(rz); rz = window.setTimeout(() => { layout(); dirty = true }, 150) }
  cv.addEventListener('pointermove', onMove)
  cv.addEventListener('pointerleave', onLeave)
  window.addEventListener('scroll', onScroll, { passive: true })
  window.addEventListener('resize', onResize)
  document.fonts?.ready.then(layout)
  layout(); loop()
  cleanup = () => {
    cancelAnimationFrame(raf)
    cv.removeEventListener('pointermove', onMove)
    cv.removeEventListener('pointerleave', onLeave)
    window.removeEventListener('scroll', onScroll)
    window.removeEventListener('resize', onResize)
  }
})

watch(isDark, () => resample())
onBeforeUnmount(() => cleanup?.())
</script>

<template>
  <div ref="hero" class="yh">
    <div class="yh-stage">
      <canvas ref="wall" class="yh-wall" aria-hidden="true" />
      <div ref="frame" class="yh-frame">
        <img class="light-only" :src="withBase('/images/light-dashboard.png')" alt="Traefik Manager dashboard" />
        <img class="dark-only" :src="withBase('/images/dark-dashboard.png')" alt="Traefik Manager dashboard" />
      </div>
      <div class="yh-copy">
        <div ref="copy" class="yh-in">
          <div class="yh-brand"><img :src="withBase('/images/icon.png')" alt="" width="52" height="52" /><span>Traefik Manager</span></div>
          <h1 class="yh-title">Traefik,<br />without the <span ref="strike" class="yh-strike">YAML</span>.</h1>
          <p class="yh-sub">You have been writing this by hand. Scroll, and watch it become something better.</p>
        </div>
      </div>
      <div ref="after" class="yh-after"><b>Every line of it, one clean interface.</b><span>Routes, middlewares, certificates, CrowdSec and every server you run.</span></div>
      <div ref="counter" class="yh-counter">lines of YAML you write<b ref="lines">0</b></div>
      <div ref="cue" class="yh-cue"><i />scroll</div>
    </div>
  </div>
</template>

<style scoped>
.yh { position: relative; height: 340vh; }
.yh-stage { position: sticky; top: var(--vp-nav-height); height: calc(100vh - var(--vp-nav-height)); overflow: hidden; }
.yh-wall { position: absolute; inset: 0; width: 100%; height: 100%; }
.yh-frame { position: absolute; border-radius: 14px; overflow: hidden; opacity: 0; box-shadow: var(--tm-shadow), 0 0 0 1px var(--tm-line); pointer-events: none; will-change: opacity, transform; }
.yh-frame img { display: block; width: 100%; height: 100%; object-fit: cover; }
.yh-frame::after { content: ""; position: absolute; inset: 0; background: linear-gradient(115deg, transparent 40%, rgba(255, 255, 255, .12) 50%, transparent 60%); transform: translateX(-100%); }
.yh-frame.shine::after { animation: yh-shine 1.6s ease .1s 1 forwards; }
@keyframes yh-shine { to { transform: translateX(100%); } }
.yh-copy { position: absolute; inset: 0; display: grid; place-items: center; text-align: center; pointer-events: none; padding: 0 24px; }
.yh-in { position: relative; will-change: opacity, transform; }
.yh-in::before { content: ""; position: absolute; inset: -140px -260px; z-index: -1; background: radial-gradient(closest-side, var(--vp-c-bg) 55%, color-mix(in srgb, var(--vp-c-bg) 70%, transparent) 75%, transparent); }
.yh-brand { display: inline-flex; align-items: center; gap: 14px; margin-bottom: 26px; }
.yh-brand img { width: 52px; height: 52px; filter: drop-shadow(0 0 18px var(--tm-glow)); }
.yh-brand span { font-size: clamp(22px, 2.6vw, 30px); line-height: 1.3; padding-bottom: .08em; font-weight: 700; letter-spacing: -0.02em; background: linear-gradient(120deg, var(--vp-c-brand-1), var(--vp-c-brand-2)); -webkit-background-clip: text; background-clip: text; color: transparent; }
@media (max-width: 700px) { .yh-brand img { width: 40px; height: 40px; } .yh-brand { gap: 10px; margin-bottom: 18px; } }
.yh-title { margin: 0; font-size: clamp(48px, 10.5vw, 160px); line-height: .9; letter-spacing: -0.055em; font-weight: 800; color: var(--vp-c-text-1); }
.yh-strike { position: relative; display: inline-block; color: var(--vp-c-text-3); }
.yh-strike::after { content: ""; position: absolute; left: -2%; right: -2%; top: 54%; height: .09em; background: var(--vp-c-brand-2); transform-origin: left; transform: scaleX(var(--strike, 0)); border-radius: 99px; box-shadow: 0 0 30px var(--tm-glow); }
.yh-sub { margin: 26px auto 0; max-width: 560px; color: var(--vp-c-text-2); font-size: 19px; line-height: 1.6; }
.yh-cue { position: absolute; left: 50%; bottom: 30px; transform: translateX(-50%); font: 12px var(--vp-font-family-mono); color: var(--vp-c-text-3); letter-spacing: .12em; text-transform: uppercase; display: flex; flex-direction: column; align-items: center; gap: 10px; transition: opacity .3s; }
.yh-cue i { width: 1px; height: 46px; background: linear-gradient(var(--vp-c-text-3), transparent); animation: yh-drip 1.8s ease-in-out infinite; transform-origin: top; }
@keyframes yh-drip { 0% { transform: scaleY(0); } 50% { transform: scaleY(1); } 100% { transform: scaleY(1); opacity: 0; } }
.yh-after { position: absolute; left: 0; right: 0; text-align: center; opacity: 0; pointer-events: none; padding: 0 24px; }
.yh-after b { display: block; font-size: clamp(22px, 3vw, 34px); letter-spacing: -0.02em; color: var(--vp-c-text-1); }
.yh-after span { color: var(--vp-c-text-2); font-size: 16px; }
.yh-counter { position: absolute; right: 28px; bottom: 26px; font: 12px var(--vp-font-family-mono); color: var(--vp-c-text-3); text-align: right; opacity: 0; }
.yh-counter b { display: block; font-size: 28px; color: var(--vp-c-text-1); font-weight: 600; letter-spacing: -0.02em; }
@media (max-width: 700px) { .yh-counter { display: none; } }
</style>
