import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { dirname, join } from 'node:path';

const root = join(dirname(fileURLToPath(import.meta.url)), '..');
const page = readFileSync(join(root, 'internal', 'pages', 'templates', 'modals', 'settings_modal.html'), 'utf8');
const code = readFileSync(join(root, 'static', 'js', 'settings-modal.js'), 'utf8');
const failures = [];

const found = /const titles = (\{[^}]*\});/.exec(code);
if (!found) {
    console.error('FAIL the titles of the settings pages are not in settings-modal.js');
    process.exit(1);
}
const titles = new Function('t', 'tc', `return ${found[1]}`)(text => `t "${text}"`, (context, text) => `tp "${context}" "${text}"`);

for (const [id, title] of Object.entries(titles)) {
    const button = `msb-${id}`;
    const from = page.indexOf(`id="${button}"`);
    const menu = from < 0 ? null : /\{\{(tp? "[^}]*")\}\}/.exec(page.slice(from, page.indexOf('</button>', from)));
    if (!menu) failures.push(`${button} has no text in settings_modal.html`);
    else if (menu[1] !== title) failures.push(`the page ${id} has the title ${title} on a phone, the menu says ${menu[1]}`);
}

if (failures.length) {
    failures.forEach(f => console.error('FAIL ' + f));
    process.exit(1);
}
console.log(`${Object.keys(titles).length} titles of the settings pages are the texts of the menu`);
