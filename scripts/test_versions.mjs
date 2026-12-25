import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { dirname, join } from 'node:path';
import vm from 'node:vm';

const src = readFileSync(join(dirname(fileURLToPath(import.meta.url)), '..', 'static', 'js', 'settings.js'), 'utf8');
const at = src.indexOf('function compareVersions(');
const ctx = vm.createContext({});
vm.runInContext(src.slice(at, src.indexOf('\n}\n', at) + 3), ctx);
let fails = 0;
for (const [a, b, want] of [['1.13.0', '1.12.0', 1], ['1.12.0', '1.12', 0], ['1.9.1', '1.10.0', -1], ['2.0.0', '2.0.0-beta.1', 1], ['2.0.0-beta.1', '2.0.0', -1],
    ['2.0.0-beta.10', '2.0.0-beta.9', 1], ['2.0.0-beta.1', '1.17.1', 1], ['1.17.2', '2.0.0-beta.1', -1], ['2.0.1', '2.0.0-beta.3', 1], ['2.0.0-beta.1', '2.0.0-beta.1', 0]]) {
    const got = Math.sign(ctx.compareVersions(a, b));
    console.log(`  ${got === want ? 'ok  ' : 'FAIL'} ${a} and ${b}`);
    if (got !== want) fails++;
}
console.log(fails ? `\n${fails} check(s) failed` : '\nall checks passed');
process.exit(fails ? 1 : 0);
