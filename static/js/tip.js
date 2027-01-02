const TIP_AREA = '.sig-card, .sig-verdict, .sig-ep, .sig-runtime, .sig-key, .lg-row';
const TIP_STATES = { up: 'ph-fill ph-check-circle', warn: 'ph-fill ph-warning', down: 'ph-fill ph-x-circle', idle: 'ph-bold ph-circle-dashed', info: 'ph-fill ph-info' };
const TIP_SLACK = 6;
let _tipFor = null, _tipTitle = null, _tipTimer = null, _tipWatch = null, _tipFrom = null, _tipMouse = null;

function tmTip(tip) {
    return ' data-tip="' + _esc(JSON.stringify(typeof tip === 'string' ? { tipText: tip } : tip)) + '"';
}

function _tipNode(tag, cls, text) {
    const el = document.createElement(tag);
    if (cls) el.className = cls;
    if (text !== undefined) el.textContent = text;
    return el;
}

function _tipValue(tag, text) {
    const el = _tipNode(tag);
    el.append(_tipNode('bdi', '', text));
    return el;
}

function _tipDraw(box, tip) {
    const parts = [];
    if (tip.h) {
        const head = _tipNode('div', 'tm-tip-head');
        head.append(_tipValue('b', tip.h));
        if (tip.p) {
            const from = _tipNode('span', 'tm-tip-prov');
            from.append(_tipNode('i', 'ph-bold ' + _sdProvMeta(tip.p).g), tip.p);
            head.append(from);
        }
        parts.push(head);
    }
    if (tip.s) {
        const state = _tipNode('div', 'tm-tip-state');
        state.append(_tipNode('i', TIP_STATES[tip.k] || TIP_STATES.info), _tipNode('span', '', tip.s));
        parts.push(state);
    }
    if (tip.r && tip.r.length) {
        const rows = _tipNode('dl', 'tm-tip-rows');
        tip.r.forEach(([label, value]) => rows.append(_tipNode('dt', '', label), _tipValue('dd', value)));
        parts.push(rows);
    }
    if (tip.b && tip.b.length) {
        const list = _tipNode('ul', 'tm-tip-list');
        tip.b.forEach(([name, state, text]) => {
            const row = _tipNode('li');
            const dot = _tipNode('i', 'tm-tip-dot');
            dot.dataset.k = state;
            row.append(dot, _tipValue('span', name), _tipNode('em', '', text));
            list.append(row);
        });
        if (tip.tipMore) list.append(_tipNode('li', 'tm-tip-more', tip.tipMore));
        parts.push(list);
    }
    if (tip.tipText) parts.push(_tipNode('p', 'tm-tip-note', tip.tipText));
    box.dataset.k = tip.k || 'info';
    box.classList.toggle('tm-tip-plain', !tip.h);
    box.replaceChildren(...parts);
}

function _tipBox() {
    let box = document.getElementById('tmTip');
    if (!box) {
        box = _tipNode('div', 'tm-tip');
        box.id = 'tmTip';
        box.setAttribute('role', 'tooltip');
        document.body.append(box);
    }
    return box;
}

function _tipPlace(box, el) {
    const at = el.getBoundingClientRect(), gap = 9, edge = 8;
    const w = box.offsetWidth, h = box.offsetHeight;
    const above = at.top - gap - h >= edge;
    const left = Math.max(edge, Math.min(at.left + at.width / 2 - w / 2, document.documentElement.clientWidth - w - edge));
    box.style.left = left + 'px';
    box.style.top = Math.max(edge, above ? at.top - gap - h : Math.min(at.bottom + gap, window.innerHeight - h - edge)) + 'px';
    box.style.setProperty('--tip-at', Math.max(12, Math.min(at.left + at.width / 2 - left, w - 12)) + 'px');
    box.dataset.side = above ? 'top' : 'bottom';
}

function tmTipHide() {
    clearTimeout(_tipTimer);
    clearInterval(_tipWatch);
    if (_tipFor) {
        _tipFor.classList.remove('tm-tip-on');
        if (_tipTitle !== null) _tipFor.setAttribute('title', _tipTitle);
    }
    _tipFor = _tipTitle = _tipFrom = null;
    document.getElementById('tmTip')?.classList.remove('on');
}

function tmTipShow(el) {
    if (el === _tipFor) return;
    let tip = null;
    if (el.dataset.tip) {
        try { tip = JSON.parse(el.dataset.tip); } catch (e) {}
    } else if (el.title) tip = { tipText: el.title };
    const open = !!_tipFor;
    tmTipHide();
    if (!tip) return;
    _tipFor = el;
    _tipFrom = el.getBoundingClientRect();
    if (el.title) {
        _tipTitle = el.title;
        el.removeAttribute('title');
    }
    _tipTimer = setTimeout(() => {
        if (!el.isConnected) return tmTipHide();
        const box = _tipBox();
        _tipDraw(box, tip);
        el.classList.add('tm-tip-on');
        _tipPlace(box, el);
        box.classList.add('on');
        _tipWatch = setInterval(() => { if (!el.isConnected || !el.getClientRects().length) tmTipHide(); }, 300);
    }, open ? 0 : 120);
}

function _tipLeft(el) {
    const now = el.getBoundingClientRect();
    if (Math.abs(now.left - _tipFrom.left) <= TIP_SLACK && Math.abs(now.top - _tipFrom.top) <= TIP_SLACK) return false;
    return !_tipMouse || _tipMouse.x < now.left || _tipMouse.x > now.right || _tipMouse.y < now.top || _tipMouse.y > now.bottom;
}

function _tipScroll() {
    if (!_tipFor) return;
    if (!_tipFor.isConnected || _tipLeft(_tipFor)) { tmTipHide(); return; }
    const box = document.getElementById('tmTip');
    if (box?.classList.contains('on')) _tipPlace(box, _tipFor);
}

function _tipTarget(from) {
    if (!from || !from.closest) return null;
    const own = from.closest('[data-tip]');
    if (own) return own;
    const strip = from.closest('.sig-strip');
    if (strip && _tipFor && strip.contains(_tipFor)) return _tipFor;
    const titled = from.closest('[title]');
    if (titled && titled.closest(TIP_AREA)) return titled;
    return _tipFor && _tipFor.contains(from) ? _tipFor : null;
}

function _tipStep(strip, by) {
    const cells = [...strip.querySelectorAll('[data-tip]')];
    if (!cells.length) return;
    const at = cells.indexOf(_tipFor);
    tmTipShow(cells[at < 0 ? (by > 0 ? 0 : cells.length - 1) : Math.max(0, Math.min(cells.length - 1, at + by))]);
}

document.addEventListener('pointerover', e => {
    if (e.pointerType === 'touch') return;
    _tipMouse = { x: e.clientX, y: e.clientY };
    const el = _tipTarget(e.target);
    if (el) tmTipShow(el); else tmTipHide();
});
document.addEventListener('pointermove', e => { if (_tipFor && e.pointerType !== 'touch') _tipMouse = { x: e.clientX, y: e.clientY }; }, { passive: true });
document.addEventListener('pointerleave', tmTipHide);
document.addEventListener('pointerdown', e => {
    if (e.pointerType !== 'touch') { tmTipHide(); return; }
    _tipMouse = null;
    const el = e.target.closest?.('[data-tip]');
    if (!el || el === _tipFor) tmTipHide(); else tmTipShow(el);
});
document.addEventListener('focusin', e => {
    if (e.target.matches?.('.sig-strip') && e.target.matches(':focus-visible')) { _tipMouse = null; _tipStep(e.target, 1); }
});
document.addEventListener('focusout', e => { if (e.target.matches?.('.sig-strip')) tmTipHide(); });
document.addEventListener('keydown', e => {
    if (e.key === 'Escape') tmTipHide();
    const strip = document.activeElement;
    if (!strip?.matches('.sig-strip') || !['ArrowLeft', 'ArrowRight'].includes(e.key)) return;
    e.preventDefault();
    _tipMouse = null;
    _tipStep(strip, (e.key === 'ArrowRight') === (document.documentElement.dir !== 'rtl') ? 1 : -1);
});
window.addEventListener('scroll', _tipScroll, { capture: true, passive: true });
