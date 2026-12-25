const WORD = /^\{\{-?\s*(?:if|else|end|range|with|define|block|template|break|continue|\/\*|\$\w+\s*:?=)/;
const spaces = text => text.replace(/[^\n]/g, ' ');

export function maskActions(text) {
    return text
        .replace(/\{\{else\}\}[^\n{]*(?=\{\{end\}\})/g, spaces)
        .replace(/\{\{[\s\S]*?\}\}/g, m => (WORD.test(m) ? spaces(m) : 'null' + spaces(m.slice(4))));
}
