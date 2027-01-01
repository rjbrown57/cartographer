import assert from 'node:assert/strict';
import test from 'node:test';
import { JSDOM } from 'jsdom';
import { setTimeout as delay } from 'node:timers/promises';

test('administrator can publish and revoke an anonymous reader grant in Namespaces settings', async () => {
    const { window } = new JSDOM('<!doctype html><html><body></body></html>', { url: 'http://cartographer.test/?namespace=default', pretendToBeVisual: true });
    window.ResizeObserver = class { observe() {} unobserve() {} disconnect() {} };
    window.matchMedia = () => ({ matches:false, addListener() {}, removeListener() {}, addEventListener() {}, removeEventListener() {} });
    for (const key of ['window', 'document', 'navigator', 'location', 'history', 'localStorage',
        'HTMLElement', 'Element', 'Node', 'DocumentFragment', 'Event', 'MouseEvent', 'CustomEvent', 'ResizeObserver', 'MutationObserver',
        'getComputedStyle', 'requestAnimationFrame', 'cancelAnimationFrame']) {
        const value = key === 'window' ? window : window[key];
        Object.defineProperty(globalThis, key, { configurable: true, value: typeof value === 'function' && /^(get|request|cancel)/.test(key) ? value.bind(window) : value });
    }
    document.body.innerHTML = '<div id="react-desktop-root"></div>';
    const admin = { readAuthRequired: true, admin: true, configured: true, bootstrap: false, user: {id:'root',name:'Root',username:'root',admin:true}, writerNamespaces:[],writerPatterns:[],readerNamespaces:[],readerPatterns:[],canCreateNamespace:true,canManageTemplates:true };
    globalThis.confirm = () => true;
    const grants = [];
    let submitted = false;
    let revoked = false;
    globalThis.fetch = async (path, init = {}) => {
        const u = new URL(path, location.origin);
        switch (u.pathname) {
            case '/v1/admin/session': return Response.json(admin);
            case '/v1/get/namespaces': return Response.json({response:{msg:['default']}});
            case '/v1/get': return Response.json({response:{notes:[]}});
            case '/v1/access/can-write': return Response.json({canWrite:true});
            case '/v1/admin/templates': return Response.json({templates:[]});
            case '/v1/access/state': return Response.json({ grants, keys:[], namespaces:{default:{name:'default'},private:{name:'private'}}, users:[admin.user], services:[] });
            case '/v1/access/grants':
                assert.equal(init.method,'PUT');
                const update=JSON.parse(init.body);
                assert.equal(update.ownerType,'anonymous');
                assert.equal(update.ownerId,'anonymous');
                if (!submitted) {
                    assert.deepEqual(update.permissions,{default:'reader'});
                    submitted=true;grants.push({ownerType:'anonymous',ownerId:'anonymous',namespace:'default',role:'reader'});
                } else {
                    assert.deepEqual(update.permissions,{default:'none'});
                    revoked=true; grants.length=0;
                }
                return Response.json({status:'ok'});
            default: throw new Error('Unexpected request: '+path);
        }
    };
    const labelled = label => document.querySelector('[aria-label="'+label+'"]');
    const button = label => [...document.querySelectorAll('button')].find(item=>item.textContent.trim()===label);
    async function waitFor(predicate, message) {
        for(let i=0;i<150;i++){if(predicate()) return;await delay(20);}
        assert.fail(message);
    }
    try {
        await import('../js/react/desktop.js');
        await waitFor(()=>labelled('Open settings'),'desktop ready');
        labelled('Open settings').click();
        await waitFor(()=>button('Namespaces'),'namespace tab');
        [...document.querySelectorAll('[role="tab"]')].find(el=>el.textContent.trim()==='Namespaces').click();
        await waitFor(()=>button('By account'),'namespace management');
        button('By account').click();
        await waitFor(()=>labelled('Grant owner'),'grant form');
        const owner=labelled('Grant owner');
        owner.value='anonymous:anonymous';
        owner.dispatchEvent(new window.Event('change',{bubbles:true}));
        await waitFor(()=>labelled('Reader access to default'),'known namespaces listed');
        assert.equal(labelled('Writer access to default'),null,'Anonymous cannot receive a writer role');
        assert.ok(labelled('Reader access to private'),'all known namespaces listed');
        labelled('Reader access to default').click();
        await waitFor(()=>!button('Save permissions').disabled,'checkbox enables save');
        button('Save permissions').click();
        await waitFor(()=>submitted && labelled('Reader access to default').checked && button('Save permissions').disabled && !button('By namespace').disabled,'reader grant saved');
        labelled('Reader access to default').click();
        await waitFor(()=>!button('Save permissions').disabled,'revocation enables save');
        button('Save permissions').click();
        await waitFor(()=>revoked && !labelled('Reader access to default').checked && !button('By namespace').disabled,'role-specific grant revoked');
        await waitFor(()=>button('Save permissions').disabled && !button('Discard changes') && document.body.textContent.includes('Namespace permissions saved.'),'revocation completed');
        labelled('Close settings').click();
        await waitFor(()=>!labelled('Grant owner'),'settings closed');
        await delay(300);
    } finally {
        window.close();
    }
});
