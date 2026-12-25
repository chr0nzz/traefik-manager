# markup

`check.mjs` reads the page code (`static/js`, scripts in `internal/pages/templates/`) and follows every value back to where it comes from. Run by `scripts/test_markup_escaped.mjs`, which also tests the checker. Needs `make i18n-tools`.

| Kind | Named when |
|---|---|
| `html` | A value reaches markup without `_esc()`: templates and `+` with tags, `innerHTML`, `outerHTML`, `srcdoc`, `insertAdjacentHTML`, `document.write`, `createContextualFragment`, `tmHtml()`, `Object.assign(el, { innerHTML })`, `setAttribute('srcdoc')` |
| `handler` | A value inside an `on...` attribute without `_jsArg()`, `setAttribute('on...')` with anything but fixed text, `setAttribute` with a name that is not fixed |
| `link` | An address that may start with a scheme from data: `href`, `src`, `action`, `formaction` in markup, as a property, with `setAttribute` or `Object.assign`, `location`, `location.assign`, `location.replace`, `window.open`. Also every written out `javascript:`, `vbscript:`, `data:` |
| `exception` | An entry of `EXCEPTIONS` that is not needed any more |

An address is fine when it starts with fixed text (`https://`, `/`, `#`, `?`, `mailto:`, `tel:`), goes through `tmIconUrl()`, or passed `/^https?:/.test(x) ? x : ...`. For data use `tmWebUrl(x) || '#'`. `src` of `<img>` and media is not checked: it runs nothing.

## Not caught

| | |
|---|---|
| Attributes without quotes | `` `<b title=${_esc(v)}>` ``: `_esc()` is not enough there. Always write quotes |
| `url()` in styles | `style="background:url(${v})"` and `el.style` |
| Names built at run time | `el[name] = v`, `Object.assign(el, data)` with an object from data |
| Handlers as text | `setTimeout('...')`, `new Function`, `eval` |
| `src` as a property | Named for every element, an `<img>` needs an entry in `EXCEPTIONS` |
| Markup in the templates | `html/template` escapes there, `internal/pages` tests it |
