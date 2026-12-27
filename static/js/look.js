window.TMLook = (() => {
    const p = (bg, card, border, muted, text, second, button, hover, accent) => ({ bg, card, border, muted, text, second, button, hover, accent });
    const PRESETS = {
        default: { name: 'Default',
            dark: p('#08090b', '#101318', '#1f242c', '#a3abb7', '#eef1f5', '#c9ced6', '#171b21', '#1f242c', '#858b94'),
            light: p('#f7f6f2', '#ffffff', '#dedcd4', '#4b525c', '#0d0f12', '#2c3138', '#efeee8', '#e6e4dc', '#63686e') },
        classic: { name: 'Classic',
            dark: p('#0d1117', '#161b22', '#30363d', '#8b949e', '#e6edf3', '#c9d1d9', '#21262d', '#30363d', '#24a1de'),
            light: p('#f6f8fa', '#ffffff', '#d0d7de', '#656d76', '#1f2328', '#36414c', '#f6f8fa', '#eaeef2', '#0969da') },
        graphite: { name: 'Graphite',
            dark: p('#121212', '#1c1c1c', '#383838', '#9b9b9b', '#ececec', '#d0d0d0', '#282828', '#383838', '#8fb4e8'),
            light: p('#f7f7f7', '#ffffff', '#d4d4d4', '#666666', '#1c1c1c', '#3b3b3b', '#f7f7f7', '#e8e8e8', '#3a5f96') },
        clay: { name: 'Clay',
            dark: p('#191512', '#231e1a', '#40372f', '#a89b8e', '#f0e8de', '#d9cec1', '#2d2721', '#40372f', '#e0987a'),
            light: p('#faf6f0', '#fffdf9', '#dcd1c2', '#6f6558', '#2a241d', '#463d33', '#faf6f0', '#ece3d6', '#9c4a2a') },
        black: { name: 'Black',
            dark: p('#000000', '#0b0b0b', '#2a2a2a', '#929292', '#ededed', '#cfcfcf', '#171717', '#2a2a2a', '#24a1de'),
            light: p('#ffffff', '#ffffff', '#d6d6d6', '#646464', '#111111', '#333333', '#f5f5f5', '#e9e9e9', '#0860c4') },
        harbor: { name: 'Harbor',
            dark: p('#101a24', '#182532', '#2f4254', '#90a3b5', '#e3ebf2', '#c4d0db', '#213140', '#2f4254', '#5fb8c9'),
            light: p('#f3f7fa', '#fdfeff', '#c6d3de', '#566878', '#17232e', '#314250', '#f3f7fa', '#dfe8ef', '#0f6b7d') },
    };
    const DEFAULT = 'default';
    const MODES = ['dark', 'light', 'system'];
    const STATUS = { dark: { green: '#56d364', yellow: '#e3b341', red: '#ff9992' }, light: { green: '#116329', yellow: '#6b4700', red: '#a40e26' } };
    const HEX = /^#[0-9a-f]{6}$/;
    const CACHE = 'tm-look';
    const WAITING = 'tm-prefs-waiting';

    const rgb = h => [1, 3, 5].map(i => parseInt(h.slice(i, i + 2), 16));
    const mix = (a, b, part) => '#' + rgb(a).map((v, i) => Math.round(v + (rgb(b)[i] - v) * part).toString(16).padStart(2, '0')).join('');
    const light = h => rgb(h).map(v => v / 255).map(v => v <= .04045 ? v / 12.92 : ((v + .055) / 1.055) ** 2.4)
        .reduce((sum, v, i) => sum + v * [.2126, .7152, .0722][i], 0);
    const ratio = (a, b) => { const [x, y] = [light(a), light(b)].sort((m, n) => n - m); return (x + .05) / (y + .05); };
    const worst = (c, look) => Math.min(ratio(c, look.bg), ratio(c, look.card), ratio(c, mix(look.card, c, .14)));

    function readable(c, look, dark, need) {
        for (let i = 0; i <= 50; i++) {
            const now = mix(c, dark ? '#ffffff' : '#000000', i / 50);
            if (worst(now, look) >= need) return now;
        }
        return dark ? '#ffffff' : '#000000';
    }

    function clean(choice) {
        const c = choice || {};
        const accent = String(c.accentColor || '').toLowerCase();
        return {
            mode: MODES.includes(c.mode) ? c.mode : 'dark',
            preset: Object.hasOwn(PRESETS, c.themePreset) ? c.themePreset : DEFAULT,
            accent: HEX.test(accent) ? accent : '',
            high: c.contrast === 'high',
        };
    }

    function palette(preset, dark, high) {
        const look = PRESETS[preset][dark ? 'dark' : 'light'];
        if (!high) return look;
        return { ...look, border: mix(look.border, look.text, .45), muted: mix(look.muted, look.text, .6), second: look.text,
            text: dark ? '#ffffff' : '#000000', card: dark ? mix(look.card, '#000000', .5) : '#ffffff', bg: dark ? mix(look.bg, '#000000', .6) : '#ffffff' };
    }

    function compute(choice, systemDark) {
        const c = clean(choice);
        const dark = c.mode === 'dark' || (c.mode === 'system' && systemDark);
        const look = palette(c.preset, dark, c.high);
        const accent = c.accent || c.high ? readable(c.accent || look.accent, look, dark, c.high ? 7 : 4.5) : look.accent;
        const side = `color-mix(in srgb, ${accent} ${dark ? 12 : 7}%, transparent)`;
        const vars = {};
        if (c.preset !== 'classic' || c.high) {
            Object.assign(vars, { bg: look.bg, card: look.card, border: look.border, muted: look.muted, text: look.text, 'text-secondary': look.second,
                'btn-secondary-bg': look.button, 'btn-secondary-hover': look.hover, 'input-bg': dark ? look.bg : look.card, 'code-bg': dark ? look.card : look.bg,
                'nav-bg': `color-mix(in srgb, ${look.bg} 95%, transparent)`,
                scrim: `color-mix(in srgb, ${dark ? '#000000' : look.border} ${dark ? 85 : 70}%, transparent)`,
                'scrim-soft': `color-mix(in srgb, ${dark ? '#000000' : look.border} ${dark ? 60 : 50}%, transparent)` });
        }
        if (Object.keys(vars).length || c.accent) Object.assign(vars, { accent, 'accent-tint': accent, 'side-active-bg': side });
        if (c.high) Object.assign(vars, STATUS[dark ? 'dark' : 'light']);
        return { ...c, dark, look, accentShown: accent, vars };
    }

    const NAMES = ['bg', 'card', 'border', 'muted', 'text', 'text-secondary', 'btn-secondary-bg', 'btn-secondary-hover', 'input-bg', 'code-bg', 'nav-bg',
        'scrim', 'scrim-soft', 'accent', 'accent-tint', 'side-active-bg', 'green', 'yellow', 'red'];
    let current = {};

    function apply(choice) {
        current = { mode: choice.mode, themePreset: choice.themePreset, accentColor: choice.accentColor, contrast: choice.contrast };
        const now = compute(current, matchMedia('(prefers-color-scheme: dark)').matches);
        const root = document.documentElement;
        root.setAttribute('data-theme', now.dark ? 'dark' : 'light');
        for (const n of NAMES) {
            if (now.vars[n]) root.style.setProperty('--' + n, now.vars[n]);
            else root.style.removeProperty('--' + n);
        }
        document.querySelector('meta[name="theme-color"]')?.setAttribute('content', now.look.bg);
        try { localStorage.setItem(CACHE, JSON.stringify(current)); } catch (e) {}
        document.dispatchEvent(new CustomEvent('tm-look', { detail: now }));
        return now;
    }

    function waiting(prefs) {
        let kept = {};
        try {
            const stored = JSON.parse(sessionStorage.getItem(WAITING));
            if (stored && Date.now() - stored.at < 120000 && stored.prefs && typeof stored.prefs === 'object') kept = stored.prefs;
        } catch (e) {}
        if (prefs) Object.assign(prefs, kept);
        return kept;
    }

    function wait(prefs) {
        try {
            if (Object.keys(prefs).length) sessionStorage.setItem(WAITING, JSON.stringify({ at: Date.now(), prefs }));
            else sessionStorage.removeItem(WAITING);
        } catch (e) {}
    }

    function cached() {
        try { return JSON.parse(localStorage.getItem(CACHE)) || {}; } catch (e) { return {}; }
    }

    matchMedia('(prefers-color-scheme: dark)').addEventListener('change', () => { if (current.mode === 'system') apply(current); });
    return { PRESETS, DEFAULT, MODES, apply, cached, waiting, wait, compute, ratio, worst, get choice() { return { ...current }; } };
})();
