import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { dirname, join } from 'node:path';
import vm from 'node:vm';

const root = join(dirname(fileURLToPath(import.meta.url)), '..');
const src = readFileSync(join(root, 'static', 'js', 'static-config.js'), 'utf8');
let fails = 0, active = null, keys = [], later = [], clicks = 0, firstKey = null;
const soon = () => { const list = later; later = []; list.forEach(f => f()); };
const check = (ok, label, got) => { if (!ok) { fails++; console.error('FAIL', label, got); } };
const node = (id, tag = 'DIV') => ({ id, tagName: tag, style: {}, attrs: {}, classList: { toggle() {}, remove() {} }, isConnected: true, disabled: false, shown: true, value: '', setAttribute(k, v) { this.attrs[k] = v; }, focus() { active = this; }, getClientRects() { return this.shown && this.style.display !== 'none' ? [1] : []; } });
const nodes = Object.fromEntries([['Overlay'], ['Msg'], ['Title'], ['Ok', 'BUTTON'], ['Cancel', 'BUTTON'], ['TypeWrap'], ['Type', 'INPUT'], ['Word', 'BUTTON'], ['Notes'], ['CheckWrap'], ['Check', 'INPUT'], ['Icon']].map(([n, t]) => ['customConfirm' + n, node(n, t)]));
const box = node('box'), body = node('body'), opener = node('opener', 'BUTTON');
const inside = ['Word', 'Type', 'Check', 'Cancel', 'Ok'].map(n => nodes['customConfirm' + n]);
box.querySelectorAll = () => inside;
Object.assign(nodes.customConfirmOverlay, { firstElementChild: box, contains: x => x === box || inside.includes(x) });
const c = vm.createContext({ document: { body, getElementById: id => nodes[id] || null, get activeElement() { return active; }, addEventListener: (type, f, first) => { if (!keys.some(x => x.f === f && x.type === type)) keys.push({ type, f, first: !!first }); }, removeEventListener: (type, f) => { keys = keys.filter(x => x.f !== f || x.type !== type); } }, setTimeout: f => { later.push(f); }, tc: (_c, s) => s, t: s => s, tmSources: s => [s], _esc: s => s, Promise });
vm.runInContext(src.slice(src.indexOf('function _confirmTab('), src.indexOf('let _mwMonacoEditor')) + '\nglobalThis.ask = _confirmWith;', c);
const tell = (type, key, more) => { const e = { type, key, repeat: false, stopped: false, end: false, preventDefault() { this.stopped = true; }, stopPropagation() { this.end = true; }, ...more }; for (const x of [...keys.filter(k => k.first), ...keys.filter(k => !k.first)]) if (x.type === type && !e.end && keys.includes(x)) x.f(e); return e; };
const click = x => { if (x?.tagName !== 'BUTTON' || x.disabled) return; if (x === opener) clicks++; x.onclick?.(); };
const down = (key, more) => { const at = active, e = tell('keydown', key, more); if (key === ' ') firstKey = e.stopped ? null : at; if (key === 'Enter' && !e.stopped) click(active); soon(); return e; };
const up = key => { const e = tell('keyup', key); if (key === ' ' && !e.stopped && firstKey === active) click(active); soon(); };
const press = (key, more) => { const e = down(key, more); up(key); return e; };
const open = o => { active = opener; nodes.customConfirmWord.shown = nodes.customConfirmType.shown = !!o.typeWord; nodes.customConfirmCheck.shown = false; const a = c.ask(o); soon(); return a; };

const run = async () => {
    process.exitCode = 1;
    let answer = open({ title: 'T', message: 'M', okLabel: 'Yes' });
    check(active === box && box.attrs.role === 'alertdialog' && box.attrs['aria-modal'] === 'true' && box.attrs['aria-labelledby'] === 'customConfirmTitle', 'the question takes the focus', active?.id);
    const way = [];
    for (let i = 0; i < 3; i++) { press('Tab'); way.push(active.id); }
    press('Tab', { shiftKey: true });
    way.push(active.id);
    check(way.join() === 'Cancel,Ok,Cancel,Ok' && press('Tab').stopped, 'Tab stays in the question', way);
    press('Escape');
    check((await answer).ok === false && active === opener && !keys.length, 'Escape is no, and the focus goes back', active?.id);

    answer = open({ okLabel: 'Yes' });
    press('Enter', { repeat: true });
    check(nodes.customConfirmOverlay.style.display === 'flex', 'a key that is still held does not answer', 0);
    press('Enter');
    check((await answer).ok === true && active === opener, 'Enter is yes, as before', active?.id);

    answer = open({ okLabel: 'Yes' });
    nodes.customConfirmCancel.focus();
    press('Enter');
    check((await answer).ok === false && active === opener, 'Enter on Cancel is no', active?.id);

    answer = open({ okLabel: 'Delete', typeWord: 'films' });
    check(active === nodes.customConfirmType && nodes.customConfirmOk.disabled, 'a word to type: the field has the focus', active?.id);
    press('Enter');
    check(nodes.customConfirmOverlay.style.display === 'flex', 'Enter without the word does nothing', 0);
    nodes.customConfirmType.value = 'films';
    nodes.customConfirmType.oninput();
    press('Enter');
    check((await answer).ok === true && active === opener, 'with the word it does', active?.id);

    answer = open({ okLabel: 'OK', notice: true });
    press('Tab');
    check(active === nodes.customConfirmOk, 'a notice has one button', active?.id);
    opener.isConnected = false;
    nodes.customConfirmOk.onclick();
    check((await answer).ok === true && active !== opener, 'a button that is gone gets no focus', active?.id);
    opener.isConnected = true;

    for (const key of ['Enter', ' ']) {
        answer = open({ okLabel: 'Yes' });
        clicks = 0;
        nodes.customConfirmOk.focus();
        press(key);
        check((await answer).ok === true && active === opener && !clicks, `"${key}" on OK is yes once, the button behind it is not pressed`, clicks);
        answer = open({ okLabel: 'Yes' });
        clicks = 0;
        nodes.customConfirmCancel.focus();
        press(key);
        check((await answer).ok === false && !clicks, `"${key}" on Cancel is no`, clicks);
        answer = open({ okLabel: 'Yes' });
        clicks = 0;
        nodes.customConfirmCancel.focus();
        down(key);
        down(key, { repeat: true });
        up(key);
        check((await answer).ok === false && !clicks && nodes.customConfirmOverlay.style.display === 'none', `"${key}" held on Cancel does not ask again`, clicks);
    }
    answer = open({ okLabel: 'Yes' });
    clicks = 0;
    down('Enter');
    down('Enter', { repeat: true });
    down('Enter', { repeat: true });
    up('Enter');
    check((await answer).ok === true && !clicks && !keys.length, 'Enter that is held answers once', clicks);

    let asked = null, times = 0;
    opener.onclick = () => { times++; asked = open({ okLabel: 'Yes' }); };
    for (const key of ['Enter', ' ']) {
        active = opener;
        times = 0;
        down(key);
        if (key === 'Enter') down(key, { repeat: true });
        up(key);
        check(times === 1 && nodes.customConfirmOverlay.style.display === 'flex', `opened by "${key}": it is asked and not answered by the same key`, times);
        press('Enter');
        check((await asked).ok === true && times === 1 && nodes.customConfirmOverlay.style.display === 'none', `then Enter answers, and it is not asked again ("${key}")`, times);
    }
    opener.onclick = null;
    active = opener;
    const wait = c.ask({ okLabel: 'Yes' });
    tell('keydown', 'Enter');
    check(nodes.customConfirmOverlay.style.display === 'flex', 'the key press that is still on its way answers nothing', 0);
    soon();
    press('Escape');
    check((await wait).ok === false, 'the next one does', 0);

    const one = open({ okLabel: 'Delete' }), two = open({ okLabel: 'Try again', typeWord: 'films' });
    check((await one).ok === false && nodes.customConfirmOverlay.style.display === 'flex', 'a second question answers the first with no', 0);
    nodes.customConfirmCancel.onclick();
    check((await two).ok === false && !keys.length, 'nobody listens any more', keys.length);
    active = body;
    press('Enter');
    const three = open({ okLabel: 'Delete', typeWord: 'films' }), four = open({ okLabel: 'Yes' });
    check(active !== nodes.customConfirmType && !nodes.customConfirmOk.disabled, 'nothing of the first is left', active?.id);
    press('Enter');
    check((await three).ok === false && (await four).ok === true && !keys.length, 'yes is only for the one that is seen', 0);
    if (fails) process.exit(1);
    process.exitCode = 0;
    console.log('confirm window: all checks passed');
};
run();
