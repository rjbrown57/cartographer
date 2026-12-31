import assert from 'node:assert/strict';
import test from 'node:test';
import { Window } from 'happy-dom';
import { setTimeout as delay } from 'node:timers/promises';

// Exercise the actual built desktop entry point with local session/API fixtures.
test('desktop refreshes note actions after login and logout in the same namespace', async () => {
    const window = new Window({ url: 'http://cartographer.test/?namespace=default' });
    const globals = ['window', 'document', 'navigator', 'location', 'history', 'localStorage',
        'HTMLElement', 'Element', 'Node', 'DocumentFragment', 'Event', 'MouseEvent', 'ResizeObserver', 'MutationObserver',
        'getComputedStyle', 'requestAnimationFrame', 'cancelAnimationFrame'];
    for (const key of globals) {
        const value = key === 'window' ? window : window[key];
        Object.defineProperty(globalThis, key, { configurable: true, value: typeof value === 'function' && /^(get|request|cancel)/.test(key) ? value.bind(window) : value });
    }
    document.body.innerHTML = '<div id="react-desktop-root"></div>';

    const visitor = { readAuthRequired: false, admin: false, configured: true, bootstrap: false, writerNamespaces: [], writerPatterns: [], canCreateNamespace: false, canManageTemplates: false };
    const writer = { ...visitor, user: { id: 'writer', name: 'Writer', username: 'writer', admin: false }, writerNamespaces: ['default'], canCreateNamespace: true, canManageTemplates: true };
    let session = visitor;
    globalThis.fetch = async (path, init = {}) => {
        const { pathname } = new URL(path, location.origin);
        const method = init.method || 'GET';
        switch (pathname) {
            case '/v1/admin/session':
                return Response.json(session);
            case '/v1/access/session':
                session = method === 'POST' ? writer : visitor;
                return Response.json(session);
            case '/v1/access/can-write':
                return Response.json({ canWrite: session === writer });
            case '/v1/get/namespaces':
                return Response.json({ response: { msg: ['default'] } });
            case '/v1/get':
                return Response.json({ response: { notes: [{ id: 'note-1', title: 'Example', namespace: 'default', tags: [] }] } });
            case '/v1/access/state':
                return Response.json({ grants: [], keys: [], namespaces: {} });
            case '/v1/admin/templates':
                return Response.json({ templates: [] });
            default:
                throw new Error('Unexpected request: ' + path);
        }
    };

    const find = label => document.querySelector('[aria-label="' + label + '"]');
    const button = title => [...document.querySelectorAll('button')].find(item => item.textContent.trim() === title);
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
    const actionsVisible = () => ['Add note', 'Edit Example', 'Delete Example'].every(label => find(label));
    const actionsHidden = () => ['Add note', 'Edit Example', 'Delete Example'].every(label => !find(label));

    try {
        await import('../js/react/desktop.js');
        await waitFor(() => find('Open settings') && document.querySelector('article'), 'Desktop loaded');
        assert.ok(actionsHidden(), 'Visitors must not see write actions');
        find('Open settings').click();
        await waitFor(() => button('Sign in'), 'Sign-in form loaded');
        fill(document.querySelector('input[required]:not([type="password"])'), 'writer');
        fill(document.querySelector('input[type="password"]'), 'fixture-password');
        button('Sign in').click();
        await waitFor(() => button('Sign out'), 'Signed in as writer');
        find('Close settings').click();
        await waitFor(actionsVisible, 'Writer should see all write actions without changing namespace');
        find('Open settings').click();
        await waitFor(() => button('Sign out'), 'Sign-out button loaded');
        button('Sign out').click();
        await waitFor(() => button('Sign in'), 'Signed out');
        find('Close settings').click();
        await waitFor(actionsHidden, 'Write actions should disappear without changing namespace');
        assert.equal(new URL(location.href).searchParams.get('namespace'), 'default');
    } finally {
        await window.happyDOM.close();
    }
});
