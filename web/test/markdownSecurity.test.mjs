import assert from 'node:assert/strict';
import test, { after } from 'node:test';
import { JSDOM } from 'jsdom';

const { window } = new JSDOM('', { url: 'https://cartographer.test/' });
after(() => window.close());
globalThis.window = window;
globalThis.document = window.document;
const { RenderMarkdown } = await import('../js/shared/markdown.js');

function render(markdown) {
    const root = document.createElement('div');
    root.innerHTML = RenderMarkdown(markdown);
    return root;
}

test('bundled renderer preserves common Markdown and safe HTML links', () => {
    const root = render('# Heading\n\n**bold** and [docs](/note?id=docs&namespace=team)\n\n| A | B |\n|---|---|\n| a | b |\n\n- [x] done\n\n\`\`\`go\nfmt.Println("hello")\n\`\`\`');
    assert.equal(root.querySelector('h1')?.textContent, 'Heading');
    assert.equal(root.querySelector('strong')?.textContent, 'bold');
    assert.equal(root.querySelector('a')?.getAttribute('href'), '/note?id=docs&namespace=team');
    assert.equal(root.querySelector('td')?.textContent, 'a');
    assert.ok(root.querySelector('input[type=checkbox][disabled]'));
    assert.match(root.querySelector('pre code')?.textContent, /fmt.Println/);
});

test('renderer removes active HTML, executable URLs and styling', () => {
    const root = render([
        '<script>window.untrusted = true</script>',
        '<img src="/safe.png" onerror="window.untrusted = true">',
        '<a href="javascript:void(0)">unsafe</a>',
        '<a href="https://example.com">safe</a>',
        '<div style="position:fixed">text</div>',
        '<form action="/v1/access/session"><input name="password"></form>',
        '<svg><circle r="5"/></svg><math><mi>x</mi></math>',
        '<iframe srcdoc="untrusted"></iframe>',
    ].join('\n\n'));
    assert.equal(root.querySelector('script, svg, math, form, iframe, [onerror], [style], [srcdoc]'), null);
    assert.equal(root.querySelector('img')?.getAttribute('src'), '/safe.png');
    assert.equal([...root.querySelectorAll('a')].find(a => a.textContent === 'unsafe')?.getAttribute('href'), null);
    assert.equal([...root.querySelectorAll('a')].find(a => a.textContent === 'safe')?.getAttribute('href'), 'https://example.com');
    assert.ok(root.textContent.includes('text'));
});
