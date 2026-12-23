<script setup lang="ts">
import { ref } from 'vue'
import { withBase } from 'vitepress'

const cmd = 'curl -fsSL https://get-traefik.xyzlab.dev | bash'
const copied = ref(false)

function glow(e: PointerEvent) {
  const c = e.currentTarget as HTMLElement, r = c.getBoundingClientRect()
  c.style.setProperty('--mx', e.clientX - r.left + 'px')
  c.style.setProperty('--my', e.clientY - r.top + 'px')
}
function copy(e: MouseEvent) {
  e.preventDefault()
  navigator.clipboard?.writeText(cmd)
  copied.value = true
  setTimeout(() => { copied.value = false }, 1400)
}
</script>

<template>
  <div class="td tm-rv">
    <a class="td-card" href="https://killercoda.com/xyzlab-dev/scenario/traefik-manager" target="_blank" rel="noopener noreferrer" @pointermove="glow">
      <span class="td-k">Killercoda</span>
      <b>Your own sandbox, in the browser</b>
      <p>A private Linux machine with Traefik and Traefik Manager running. Nothing to install, gone after an hour.</p>
      <span class="td-go">Launch sandbox &rarr;</span>
    </a>
    <a class="td-card" href="https://codespaces.new/chr0nzz/tm-demo" target="_blank" rel="noopener noreferrer" @pointermove="glow">
      <span class="td-k">GitHub Codespaces</span>
      <b>Open it in Codespaces</b>
      <p>Runs the demo stack on your GitHub account's free hours, with the compose file right next to it.</p>
      <span class="td-go">Open in Codespaces &rarr;</span>
    </a>
    <a class="td-card" :href="withBase('/tm-cli')" @pointermove="glow">
      <span class="td-k">Your server</span>
      <b>Install it for real</b>
      <p>One command installs Traefik and Traefik Manager together.</p>
      <span class="td-cmd" @click="copy"><code>{{ cmd }}</code><span class="td-copy">{{ copied ? 'copied' : 'copy' }}</span></span>
    </a>
  </div>
  <p class="td-note">Demo password: <code>traefik-demo</code>. Sample data only.</p>
</template>

<style scoped>
.td { display: grid; grid-template-columns: repeat(3, 1fr); gap: 18px; margin-top: 50px; }
@media (max-width: 900px) { .td { grid-template-columns: 1fr; } }
.td-card { position: relative; border-radius: 20px; padding: 28px; background: var(--vp-c-bg-soft); border: 1px solid var(--tm-line); overflow: hidden; text-decoration: none; display: flex; flex-direction: column; gap: 10px; min-height: 260px; color: var(--vp-c-text-1); transition: transform .25s, border-color .25s; }
.td-card:hover { transform: translateY(-4px); border-color: var(--vp-c-brand-2); }
.td-card::before { content: ""; position: absolute; width: 300px; height: 300px; left: var(--mx, 50%); top: var(--my, 0%); transform: translate(-50%, -50%); background: radial-gradient(closest-side, var(--tm-glow), transparent); opacity: 0; transition: opacity .3s; pointer-events: none; }
.td-card:hover::before { opacity: 1; }
.td-k { font: 500 12px var(--vp-font-family-mono); letter-spacing: .12em; text-transform: uppercase; color: var(--vp-c-brand-1); }
.td-card b { font-size: 26px; letter-spacing: -0.025em; line-height: 1.1; }
.td-card p { margin: 0; color: var(--vp-c-text-2); font-size: 15px; line-height: 1.55; }
.td-go { margin-top: auto; font-weight: 600; }
.td-cmd { display: flex; align-items: center; gap: 8px; margin-top: auto; background: var(--vp-c-bg); border: 1px solid var(--tm-line); border-radius: 8px; padding: 8px 8px 8px 12px; cursor: copy; }
.td-cmd code { flex: 1; min-width: 0; overflow-x: auto; white-space: nowrap; font: 13px var(--vp-font-family-mono); background: none; padding: 0; }
.td-copy { flex: none; font: 11px var(--vp-font-family-mono); color: var(--vp-c-text-3); background: var(--vp-c-bg-soft); border: 1px solid var(--tm-line); padding: 2px 7px; border-radius: 5px; }
.td-note { text-align: center; color: var(--vp-c-text-3); font-size: 14px; margin-top: 18px; }
.td-note code { font-size: 13px; }
</style>
