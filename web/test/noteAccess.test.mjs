import assert from 'node:assert/strict';
import test from 'node:test';
import { Window } from 'happy-dom';
import { setTimeout as delay } from 'node:timers/promises';

// Exercise the bundled note editor and mock an administrator provisioning a namespace on first save.
test('an administrator can continue editing and save again in the newly created namespace', async () => {
    const window = new Window({ url: 'http://cartographer.test/note?mode=create&namespace=team-new' });
    const globals = ['window', 'document', 'navigator', 'location', 'history', 'localStorage',
        'HTMLElement', 'HTMLCanvasElement', 'HTMLImageElement', 'Image', 'Element', 'Node', 'DocumentFragment', 'Event', 'MouseEvent', 'KeyboardEvent',
        'CustomEvent', 'DOMRect', 'Range', 'SVGElement', 'ResizeObserver', 'MutationObserver',
        'devicePixelRatio', 'getComputedStyle', 'requestAnimationFrame', 'cancelAnimationFrame'];
    for (const key of globals) {
        const value = key === 'window' ? window : window[key];
        Object.defineProperty(globalThis, key, { configurable: true, value: typeof value === 'function' && /^(get|request|cancel)/.test(key) ? value.bind(window) : value });
    }
    // The bundle includes diagram support, whose feature detection expects a canvas.
    window.HTMLCanvasElement.prototype.getContext = () => ({ filter: 'none' });
    document.body.innerHTML = '<div id="react-note-root"></div>';
    localStorage.setItem('cartographer_note_editor_mode', 'preview');

    const writer = { readAuthRequired: false, configured: true, admin: true, bootstrap: false,
        user: { id: 'writer', name: 'Writer', username: 'writer', admin: true },
        writerNamespaces: [], canCreateNamespace: true, canManageTemplates: false };
    let saves = 0;
    let latest;
    let checksBeforeSave = 0;
    let checksAfterSave = 0;
    const delayedChecks = [];
    globalThis.fetch = async (path, init = {}) => {
        const url = new URL(path, location.origin);
        switch (url.pathname) {
            case '/v1/admin/session':
                return Response.json({ ...writer, writerNamespaces: saves ? ['team-new'] : [] });
            case '/v1/access/can-write':
                assert.equal(url.searchParams.get('namespace'), 'team-new');
                if (saves) { checksAfterSave++; return Response.json({ canWrite: true }); }
                checksBeforeSave++;
                return new Promise(resolve => delayedChecks.push(() => resolve(Response.json({ canWrite: false }))));
            case '/v1/get/namespaces':
                return Response.json({ response: { msg: saves ? ['default', 'team-new'] : ['default'] } });
            case '/v1/admin/templates':
                return Response.json({ templates: [{ id: 't', name: 'Fixture template', body: 'A test note.' }] });
            case '/v1/notes':
                assert.equal(init.method, 'POST');
                latest = JSON.parse(init.body);
                assert.equal(latest.namespace, 'team-new');
                saves++;
                return Response.json({ response: { notes: [latest] } }, { status: 201 });
            default:
                throw new Error('Unexpected request: ' + path);
        }
    };

    const find = label => document.querySelector('[aria-label="' + label + '"]');
    const form = () => document.querySelector('#react-note-form');
    const title = () => document.querySelector('input[placeholder="Untitled note"]');
    async function waitFor(predicate, message) {
        for (let i = 0; i < 100; i++) {
            if (predicate()) return;
            await delay(20);
        }
        assert.fail(message);
    }
    function fill(input, value) {
        Object.getOwnPropertyDescriptor(window.HTMLInputElement.prototype, 'value').set.call(input, value);
        input.dispatchEvent(new window.Event('input', { bubbles: true }));
    }

    try {
        await import('../js/react/note.js');
        await waitFor(() => form() && title() && checksBeforeSave > 0, 'Administrator can open editor in a new namespace');
        fill(title(), 'First note');
        const template = [...document.querySelectorAll('button')].find(button => button.textContent.includes('Choose a template'));
        assert.ok(template, 'Template selector available');
        template.click();
        await waitFor(() => document.querySelector('[role="option"]'), 'Template option is visible');
        document.querySelector('[role="option"]').click();
        await waitFor(() => document.body.textContent.includes('3 words'), 'Template body is applied');

        form().requestSubmit();
        await waitFor(() => saves === 1 && new URL(location.href).searchParams.get('mode') === 'edit', 'First note saved');
        const firstID = latest.id;
        await waitFor(() => find('Save note') && form(), 'Refreshed permission keeps edit actions visible without a page reload');
        assert.ok(checksAfterSave > 0, 'Permission is rechecked in the same namespace');

        // A slow denial from the original, pre-creation check must not replace the updated permission.
        delayedChecks.forEach(resolve => resolve());
        await delay(50);
        assert.ok(find('Save note'), 'Old permission responses cannot hide the editor');
        fill(title(), 'Revised note');
        document.dispatchEvent(new window.KeyboardEvent('keydown', { key: 's', ctrlKey: true, bubbles: true, cancelable: true }));
        await waitFor(() => saves === 2 && find('Save note'), 'Keyboard save works after permission refresh');
        assert.equal(latest.id, firstID);
        assert.equal(latest.title, 'Revised note');
        assert.equal(new URL(location.href).searchParams.get('namespace'), 'team-new');
    } finally {
        delayedChecks.forEach(resolve => resolve());
        await window.happyDOM.close();
    }
});
