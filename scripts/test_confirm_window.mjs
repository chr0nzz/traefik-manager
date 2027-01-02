import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { dirname, join } from 'node:path';
import vm from 'node:vm';

const root = join(dirname(fileURLToPath(import.meta.url)), '..');
const src = readFileSync(join(root, 'static', 'js', 'static-config.js'), 'utf8');
let fails = 0, active = null, keys = [];
const check = (ok, label, got) => { if (!ok) { fails++; console.error('FAIL', label, got); } };
const node = (id, tag = 'DIV') => ({ id, tagName: tag, style: {}, attrs: {}, classList: { toggle() {}, remove() {} }, isConnected: true, disabled: false, shown: true, value: '', setAttribute(k, v) { this.attrs[k] = v; }, focus() { active = this; }, getClientRects() { return this.shown && this.style.display !== 'none' ? [1] : []; } });
const nodes = Object.fromEntries([['Overlay'], ['Msg'], ['Title'], ['Ok', 'BUTTON'], ['Cancel', 'BUTTON'], ['TypeWrap'], ['Type', 'INPUT'], ['Word', 'BUTTON'], ['Notes'], ['CheckWrap'], ['Check', 'INPUT'], ['Icon']].map(([n, t]) => ['customConfirm' + n, node(n, t)]));
const box = node('box'), body = node('body'), opener = node('opener', 'BUTTON');
const inside = ['Word', 'Type', 'Check', 'Cancel', 'Ok'].map(n => nodes['customConfirm' + n]);
box.querySelectorAll = () => inside;
Object.assign(nodes.customConfirmOverlay, { firstElementChild: box, contains: x => x === box || inside.includes(x) });
const c = vm.createContext({ document: { body, getElementById: id => nodes[id] || null, get activeElement() { return active; }, addEventListener: (_t, f) => { keys.push(f); }, removeEventListener: (_t, f) => { keys = keys.filter(x => x !== f); } }, setTimeout: f => f(), tc: (_c, s) => s, t: s => s, tmSources: s => [s], _esc: s => s, Promise });
vm.runInContext(src.slice(src.indexOf('function _confirmTab('), src.indexOf('let _mwMonacoEditor')) + '\nglobalThis.ask = _confirmWith;', c);
const press = (key, more = {}) => { const e = { key, stopped: false, preventDefault() { this.stopped = true; }, ...more }; [...keys].forEach(f => f(e)); return e; };
const open = o => { active = opener; nodes.customConfirmWord.shown = nodes.customConfirmType.shown = !!o.typeWord; nodes.customConfirmCheck.shown = false; return c.ask(o); };

const run = async () => {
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
    check(nodes.customConfirmOverlay.style.display === 'flex', 'Enter on Cancel is not yes', 0);
    nodes.customConfirmCancel.onclick();
    check((await answer).ok === false && active === opener, 'Cancel', active?.id);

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
    if (fails) process.exit(1);
    console.log('confirm window: all checks passed');
};
run();
