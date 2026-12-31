import assert from 'node:assert/strict';
import { Window } from 'happy-dom';
import { setTimeout as delay } from 'node:timers/promises';

export async function exercisePrivateReads(view, entry) {
    const path = view === 'desktop' ? '/?namespace=default' : view === 'mobile' ? '/mobile?namespace=default' : '/note?id=private-note&namespace=default';
    const window = new Window({ url: 'http://cartographer.test' + path });
    const globals = ['window', 'document', 'navigator', 'location', 'history', 'localStorage',
        'HTMLElement', 'HTMLCanvasElement', 'HTMLImageElement', 'Image', 'Element', 'Node', 'DocumentFragment', 'Event', 'MouseEvent', 'KeyboardEvent',
        'CustomEvent', 'DOMRect', 'Range', 'SVGElement', 'ResizeObserver', 'MutationObserver',
        'devicePixelRatio', 'getComputedStyle', 'requestAnimationFrame', 'cancelAnimationFrame'];
    for (const key of globals) {
        const value = key === 'window' ? window : window[key];
        Object.defineProperty(globalThis, key, { configurable: true, value: typeof value === 'function' && /^(get|request|cancel)/.test(key) ? value.bind(window) : value });
    }
    window.HTMLCanvasElement.prototype.getContext = () => ({ filter: 'none' });
    document.body.innerHTML = '<div id="react-' + view + '-root"></div>';
    const visitor = { readAuthRequired: true, admin: false, configured: true, bootstrap: false, readerNamespaces: [], readerPatterns: [], writerNamespaces: [], writerPatterns: [], canCreateNamespace: false, canManageTemplates: false };
    const user = { ...visitor, user: { id: 'reader', name: 'Reader', username: 'reader', admin: false }, canCreateNamespace: true, readerNamespaces: ["default"] };
    const note = { id: 'private-note', title: 'Protected fixture', body: 'Private fixture body', namespace: 'default', tags: [] };
    let session = visitor;
    let dataRequests = 0;
    // Model data persisted before a deployment switched to private reads.
    localStorage.setItem('cartographer_cache', JSON.stringify({ '/v1/get?namespace=default': { data: { notes: [note] }, timestamp: Date.now(), ttl: 100000 } }));
    globalThis.fetch = async (path, init = {}) => {
        const url = new URL(path, location.origin);
        switch (url.pathname) {
            case '/v1/admin/session': return Response.json(session);
            case '/v1/access/session':
                session = init.method === 'POST' ? user : visitor;
                return Response.json(session);
            case '/v1/access/can-write': return Response.json({ canWrite: false });
            case '/v1/access/state': return Response.json({ grants: [], keys: [], namespaces: {} });
            case '/v1/get/namespaces':
                dataRequests++;
                return session.user || session.anonymousReadAvailable ? Response.json({ response: { msg: [...new Set([...(session.readerNamespaces || []), ...(session.publicReaderNamespaces || [])])] } }) : new Response(null, { status: 401 });
            case '/v1/get':
                dataRequests++;
                return session.user || session.anonymousReadAvailable ? ([...(session.readerNamespaces || []), ...(session.publicReaderNamespaces || [])].includes(url.searchParams.get("namespace")) ? Response.json({ response: { notes: [note] } }) : new Response(null, { status: session.user ? 403 : 401 })) : new Response(null, { status: 401 });
            case '/v1/admin/templates': return session.user ? Response.json({ templates: [] }) : new Response(null, { status: 401 });
            default: throw new Error('Unexpected request: ' + path);
        }
    };
    const button = title => [...document.querySelectorAll('button')].find(item => item.textContent.trim() === title);
    const shown = () => document.body.textContent.includes('Protected fixture');
    async function waitFor(predicate, message) {
        for (let i = 0; i < 150; i++) {
            if (predicate()) return;
            await delay(20);
        }
        assert.fail(message);
    }
    function fill(input, value) {
        Object.getOwnPropertyDescriptor(window.HTMLInputElement.prototype, 'value').set.call(input, value);
        input.dispatchEvent(new window.Event('input', { bubbles: true }));
    }
    async function signIn() {
        await waitFor(() => button('Sign in'), 'Login gate is visible');
        fill(document.querySelector('input[required]:not([type="password"])'), 'reader');
        fill(document.querySelector('input[type="password"]'), 'fixture-password');
        button('Sign in').click();
        await waitFor(shown, 'Protected data appears after sign-in');
    }
    try {
        await entry();
        await waitFor(() => button('Sign in'), 'Login gate is visible');
        assert.equal(dataRequests, 0, 'No data requests before authentication');
        assert.equal(shown(), false, 'Cached notes do not appear before authentication');
        assert.equal(localStorage.getItem('cartographer_cache'), null, 'Legacy persistent cache cleared');
        await signIn();
        assert.equal(localStorage.getItem('cartographer_cache'), null, 'Private notes never written to browser cache');
        if (view === 'desktop') {
            document.querySelector('[aria-label="Open settings"]').click();
            await waitFor(() => button('Sign out'), 'Sign out in desktop settings');
        }
        button('Sign out').click();
        await waitFor(() => button('Sign in') && !shown(), 'Sign-out clears the protected view');
        await signIn();
        // A grant revocation clears the data while the same user remains signed in.
        session = { ...user, readerNamespaces: [] };
        window.dispatchEvent(new window.Event('focus'));
        await waitFor(() => !shown(), 'Revoked namespace data is removed');
        assert.equal(Boolean(button('Sign in')), false, 'The same user remains signed in');
        session = user;
        window.dispatchEvent(new window.Event('focus'));
        await waitFor(shown, 'Restored grant permits reads');
        // A server-side session revocation is observed on focus even without navigation.
        session = visitor;
        window.dispatchEvent(new window.Event('focus'));
        await waitFor(() => button('Sign in') && !shown(), 'Revocation removes the protected view');
        // Publishing the namespace allows anonymous browsing without making
        // the whole instance public. Revoking it returns to the login gate.
        session = { ...visitor, anonymousReadAvailable: true, publicReaderNamespaces: ['default'], publicReaderPatterns: [] };
        window.dispatchEvent(new window.Event('focus'));
        await waitFor(shown, 'Published namespace is visible without sign-in');
        assert.equal(localStorage.getItem('cartographer_cache'), null, 'Scoped public reads do not persist query data');
        session = visitor;
        window.dispatchEvent(new window.Event('focus'));
        await waitFor(() => button('Sign in') && !shown(), 'Anonymous grant revocation clears public data');
    } finally {
        await window.happyDOM.close();
    }
}
