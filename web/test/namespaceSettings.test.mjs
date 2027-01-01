import assert from 'node:assert/strict';
import test from 'node:test';
import { JSDOM } from 'jsdom';
import { setTimeout as delay } from 'node:timers/promises';

test('Accounts stays separate from namespace permissions and namespace lifecycle stays in sync', async () => {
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
    const root = {id:'root',name:'Root',username:'root',admin:true};
    const alice = {id:'alice',name:'Alice',username:'alice',admin:false};
    const admin = {readAuthRequired:true,admin:true,configured:true,bootstrap:false,user:root,writerNamespaces:[],readerNamespaces:[],canCreateNamespace:true,canManageTemplates:true};
    const namespaces = {default:{name:'default'},private:{name:'private'}};
    let grants = [];
    const updates = [];
    let failService = true;
    let allowConfirm = true;
    globalThis.confirm = () => allowConfirm;
    globalThis.fetch = async (path, init = {}) => {
        const { pathname } = new URL(path, location.origin);
        switch (pathname) {
            case '/v1/admin/session': return Response.json(admin);
            case '/v1/get/namespaces': return Response.json({response:{msg:Object.keys(namespaces)}});
            case '/v1/get': return Response.json({response:{notes:[]}});
            case '/v1/access/can-write': return Response.json({canWrite:true});
            case '/v1/admin/templates': return Response.json({templates:[]});
            case '/v1/access/state': return Response.json({grants,keys:[],namespaces,users:[root,alice],services:[{id:'crawler',name:'crawler'}]});
            case '/v1/admin/namespaces': {
                assert.equal(init.method,'POST');
                const { namespace } = JSON.parse(init.body);
                namespaces[namespace] = {name:namespace};
                return Response.json(namespaces[namespace], {status:201});
            }
            case '/v1/admin/namespaces/testing':
                assert.equal(init.method,'DELETE');
                delete namespaces.testing;
                grants = grants.filter(g=>g.namespace!=='testing');
                return Response.json({status:'ok'});
            case '/v1/access/grants': {
                assert.equal(init.method,'PUT');
                const update = JSON.parse(init.body);
                updates.push(update);
                if (update.ownerType==='service' && failService) {
                    failService=false;
                    return Response.json({message:'Failed'}, {status:500});
                }
                for (const [namespace, role] of Object.entries(update.permissions)) {
                    grants=grants.filter(g=>!(g.ownerType===update.ownerType && g.ownerId===update.ownerId && g.namespace===namespace));
                    if (role!=='none') grants.push({ownerType:update.ownerType,ownerId:update.ownerId,namespace,role});
                }
                return Response.json({status:'ok'});
            }
            default: throw new Error('Unexpected request: '+path);
        }
    };
    const labelled = label => document.querySelector('[aria-label="'+label+'"]');
    const button = text => [...document.querySelectorAll('button')].find(el=>el.textContent.trim()===text);
    const namespaceButton = text => [...document.querySelectorAll('button[aria-pressed]')].find(el=>el.textContent.trim()===text);
    const tab = text => [...document.querySelectorAll('[role="tab"]')].find(el=>el.textContent.trim()===text);
    async function waitFor(predicate, message) {
        for(let i=0;i<150;i++){if(predicate()) return;await delay(20);}
        assert.fail(message);
    }
    function fill(input,value) {
        Object.getOwnPropertyDescriptor(window.HTMLInputElement.prototype,'value').set.call(input,value);
        input.dispatchEvent(new window.Event('input',{bubbles:true}));
    }
    const canSave = () => button('Save permissions') && !button('Save permissions').disabled;
    try {
        await import('../js/react/desktop.js');
        await waitFor(()=>labelled('Open settings'),'desktop ready');
        labelled('Open settings').click();
        await waitFor(()=>tab('Accounts') && tab('Namespaces'),'separate tabs');
        assert.equal(tab('Access'),undefined);
        await waitFor(()=>[...document.querySelectorAll('summary')].some(el=>el.textContent.trim()==='Users') && document.body.textContent.includes('Alice (@alice)'),'account management loaded');
        assert.equal(labelled('New namespace'),null,'Accounts has no duplicate namespace creation');
        assert.equal(button('Delete namespace'),undefined,'Accounts has no namespace deletion');
        assert.equal(button('Manage permissions'),undefined,'Accounts has no direct permissions shortcuts');
        assert.equal(button('Namespaces'),tab('Namespaces'),'only the top-level Namespaces tab navigates to namespace settings');
        tab('Namespaces').click();
        await waitFor(()=>button('By account'),'namespace management loaded');
        button('By account').click();
        await waitFor(()=>labelled('Grant owner'),'account selector');
        const owner = labelled('Grant owner');
        owner.value='user:alice';
        owner.dispatchEvent(new window.Event('change',{bubbles:true}));
        await waitFor(()=>labelled('Writer access to private'),'selected grant owner');
        labelled('Writer access to private').click();
        await waitFor(canSave,'grant changed');
        assert.equal(labelled('Reader access to private').disabled,true,'Writer implies Reader');
        button('Save permissions').click();
        await waitFor(()=>updates.length===1 && !canSave() && !button('By namespace').disabled,'account grant persisted');
        assert.deepEqual(updates[0],{ownerType:'user',ownerId:'alice',permissions:{private:'writer'}});
        button('By namespace').click();
        await waitFor(()=>labelled('Reader access to @alice'),'namespace view');
        namespaceButton('private').click();
        await waitFor(()=>labelled('Writer access to @alice')?.checked,'both views show same grant');
        assert.ok(labelled('Writer access to @root').checked && labelled('Writer access to @root').disabled,'admin implicit full access');
        assert.equal(labelled('Writer access to Anonymous (public)'),null,'anonymous cannot write');
        labelled('Writer access to @alice').click();
        labelled('Writer access to crawler (service account)').click();
        await waitFor(canSave,'dirty rows');
        allowConfirm=false;
        button('By account').click();
        assert.ok(labelled('Writer access to @alice'),'discard confirmation protects edits');
        allowConfirm=true;
        button('Save permissions').click();
        await waitFor(()=>document.body.textContent.includes('1 saved; 1 failed.') && canSave(),'partial failure retains only failed row');
        assert.deepEqual(updates.slice(1),[
            {ownerType:'user',ownerId:'alice',permissions:{private:'reader'}},
            {ownerType:'service',ownerId:'crawler',permissions:{private:'writer'}},
        ]);
        button('Save permissions').click();
        await waitFor(()=>updates.length===4 && !canSave() && !button('By namespace').disabled,'retry succeeds');
        assert.deepEqual(updates[3],updates[2],'only failed account retried');
        fill(labelled('New namespace'),'testing');
        await waitFor(()=>!button('Create namespace').disabled,'valid namespace');
        button('Create namespace').click();
        await waitFor(()=>document.body.textContent.includes('Permissions for testing') && !button('Delete namespace').disabled,'created namespace selected');
        assert.ok(namespaces.testing);
        tab('Preferences').click();
        await waitFor(()=>labelled('testing color'),'new namespace appears in Preferences without reopening');
        localStorage.setItem('cartographer_color_preferences',JSON.stringify({namespace:{testing:'#123456'},source:{},noteType:{}}));
        tab('Namespaces').click();
        await waitFor(()=>namespaceButton('testing'),'namespace refreshed');
        namespaceButton('testing').click();
        await waitFor(()=>document.body.textContent.includes('Permissions for testing') && !button('Delete namespace').disabled,'selected namespace before deletion');
        button('Delete namespace').click();
        await waitFor(()=>!namespaces.testing && !namespaceButton('testing') && !button('By namespace').disabled,'deleted namespace removed');
        assert.equal(JSON.parse(localStorage.getItem('cartographer_color_preferences')).namespace.testing,undefined);
        tab('Preferences').click();
        await waitFor(()=>labelled('default color'),'preferences loaded');
        assert.equal(labelled('testing color'),null,'deleted namespace no longer appears in Preferences');
        labelled('Close settings').click();
        await delay(300);
    } finally {
        window.close();
    }
});
