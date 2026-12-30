const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const { test } = require('node:test');
const source = fs.readFileSync('web/static/js/camera-sort.js', 'utf8') + fs.readFileSync('web/static/js/cameras.js', 'utf8');
const fragment = '<div class="camera-box">Current camera list</div>';
function element(role, options) {
    const classes = new Set(); let html = '';
    return {value:'',textContent:'',disabled:false,style:{},focuses:0,
        focus() { this.focuses++; }, querySelectorAll: () => [],
        classList:{add:n => classes.add(n),remove:n => classes.delete(n),contains:n => classes.has(n)},
        set innerHTML(value) {
            assert.ok(role==='camera-list' || role==='modal-camera-list', 'unexpected HTML sink'); html=value;
        }, get innerHTML() { return html; }
    };
}
function harness(options = {}) {
    const ids=['delete-cameras-code','delete-cameras-code-input','delete-cameras-btn','delete-cameras-modal','camera-list','modal-camera-list'];
    const nodes=Object.fromEntries(ids.map(id => [id,element(id,options)]));
    for (const id of options.missing || []) delete nodes[id];
    const timers=new Map(),calls=[],notices=[]; let next=0,now=1000,refreshes=0,watches=0;
    class Clock extends Date { static now() { return now; } }
    const c=vm.createContext({
        Date:Clock,document:{getElementById:id => nodes[id] || null,addEventListener(){}},watchOperations(){ watches++; },
        event:{target:element('single-remove-button',options)},
        setTimeout(fn,delay) { const id=++next; timers.set(id,{fn,delay}); return id; },clearTimeout:id => timers.delete(id),
        console:{error(){}},
        showSuccess:message => notices.push({level:'success',message}),showInfo:message => notices.push({level:'info',message}),
        showWarning:message => notices.push({level:'warning',message}),showError:message => notices.push({level:'error',message}),
        updateSectionHeight(id) { assert.equal(id,'cameras-content'); },
        loadTimelineCameras() {
            refreshes++; return options.refreshReject ? Promise.reject(new Error('refresh rejected')) : Promise.resolve();
        },
        fetch(url,init) {
            if (url==='/api/cameras') return Promise.resolve({ok:!options.listStatus,status:options.listStatus || 200,text:async () => options.list ?? fragment});
            assert.equal(url,options.endpoint || '/api/cameras/delete-all');
            let resolve,reject; const promise=new Promise((a,b) => { resolve=a;reject=b; });
            calls.push({url,init,resolve,reject});
            return promise;
        }
    });
    vm.runInContext(source,c,{filename:'web/static/js/cameras.js'}); c.setupDeleteCamerasModal();
    const state=code => vm.runInContext(code,c);
    return {c,nodes,timers,calls,notices,state,get refreshes() { return refreshes; },get watches() { return watches; },
        advance(ms) { now+=ms; },flush(delay) { for (const [id,t] of [...timers]) if(t.delay===delay) { timers.delete(id);t.fn(); } },
        type(value) { nodes['delete-cameras-code-input'].value=value;nodes['delete-cameras-code-input'].oninput(); },
        async arm() { c.openDeleteAllCamerasModal();this.type(nodes['delete-cameras-code'].textContent);await c.removeAllCameras(); },
        reply(status=200,operation='1',index=calls.length-1) {
            calls[index].resolve({status,ok:status>=200 && status<300,
                headers:{get(name) { assert.equal(name,'X-SimpleNVR-Operation'); return operation; }}});
        },
        checkSpent() {
            assert.equal(state('deleteCamerasCode'),'');assert.equal(state('deleteCamerasConfirmCount'),0);
            assert.equal(state('deleteCamerasPending'),false);assert.equal(state('deleteCamerasDeadline'),0);
            assert.equal(nodes['delete-cameras-code-input'].value,'');assert.equal(nodes['delete-cameras-btn'].disabled,true);
            assert.equal(nodes['delete-cameras-btn'].classList.contains('confirm'),false);
        }
    };
}
const settle = () => new Promise(resolve => setImmediate(resolve));
async function removeOne(h) { h.c.removeCamera('camera-1'); assert.equal(h.calls.length,0); h.c.removeCamera('camera-1'); await settle(); }
for (const status of [200,500,503]) test('single-camera-answer-' + status + '-is-left-to-the-bar-and-the-list-is-reloaded', async () => {
    const h=harness({endpoint:'/api/cameras/delete',list:'<div>What is left</div>'}); await removeOne(h);
    assert.equal(h.calls.length,1); assert.equal(h.calls[0].init.method,'POST'); assert.equal(h.calls[0].init.redirect,'error');
    assert.deepEqual(JSON.parse(h.calls[0].init.body),{id:'camera-1'}); assert.equal(h.watches,1);
    h.reply(status); await settle(); h.flush(3000); await settle();
    assert.equal(h.watches,2); assert.deepEqual(h.notices,[]); assert.equal(h.calls.length,1); assert.equal(h.refreshes,1);
    for (const id of ['camera-list','modal-camera-list']) assert.equal(h.nodes[id].innerHTML,'<div>What is left</div>');
});
test('answer-that-did-not-come-from-a-removal-is-an-error', async () => {
    const h=harness({endpoint:'/api/cameras/delete'}); await removeOne(h); h.reply(504,null); await settle();
    assert.equal(h.notices.length,1); assert.equal(h.notices[0].level,'error'); assert.match(h.notices[0].message,/HTTP 504/);
});
test('connection-loss-is-an-error', async () => {
    const h=harness({endpoint:'/api/cameras/delete'}); await removeOne(h); h.calls[0].reject(new Error('<img src=x>')); await settle();
    assert.equal(h.notices[0].level,'error'); assert.doesNotMatch(h.notices[0].message,/<img/);
});
for (const [name,options] of [['status',{listStatus:500}],['page',{list:'<!DOCTYPE html><html></html>'}],['empty',{list:''}],['timeline',{refreshReject:true}]])
    test('failed-list-refresh-is-a-warning-' + name, async () => {
        const h=harness({endpoint:'/api/cameras/delete',...options}); await removeOne(h); h.reply(); await settle();
        assert.deepEqual(h.notices.map(n => n.level),['warning']);
        if (name!=='timeline') assert.equal(h.nodes['camera-list'].innerHTML,'');
    });
test('closed-and-empty-challenge-cannot-submit', async () => {
    const h=harness();await h.c.removeAllCameras();await h.c.removeAllCameras();
    h.c.openDeleteAllCamerasModal();h.type('');await h.c.removeAllCameras();await h.c.removeAllCameras();assert.equal(h.calls.length,0);
});
for (const id of ['delete-cameras-code','delete-cameras-code-input','delete-cameras-btn','delete-cameras-modal'])
    test('missing-' + id, async () => {
        const h=harness({missing:[id]});h.c.openDeleteAllCamerasModal();await h.c.removeAllCameras();await h.c.removeAllCameras();assert.equal(h.calls.length,0);
    });
test('wrong-code-cannot-submit', async () => {
    const h=harness();h.c.openDeleteAllCamerasModal();h.type('wrong');await h.c.removeAllCameras();await h.c.removeAllCameras();assert.equal(h.calls.length,0);
});
test('first-click-only-arms', async () => {
    const h=harness();await h.arm();assert.equal(h.calls.length,0);assert.equal(h.state('deleteCamerasConfirmCount'),1);
});
test('second-click-rechecks-input-and-displayed-code', async () => {
    for (const id of ['delete-cameras-code-input','delete-cameras-code']) {
        const h=harness();await h.arm();h.nodes[id][id.endsWith('input')?'value':'textContent']='changed';
        await h.c.removeAllCameras();assert.equal(h.calls.length,0);assert.equal(h.state('deleteCamerasConfirmCount'),0);
    }
});
test('editing-away-and-back-disarms', async () => {
    const h=harness();await h.arm();const code=h.nodes['delete-cameras-code'].textContent;h.type('');h.type(code);
    await h.c.removeAllCameras();assert.equal(h.calls.length,0);const pending=h.c.removeAllCameras();h.reply();await pending;h.checkSpent();
});
test('deadline-checked-with-delayed-timer', async () => {
    const h=harness();await h.arm();h.advance(3000);await h.c.removeAllCameras();assert.equal(h.calls.length,0);
    const pending=h.c.removeAllCameras();h.reply();await pending;h.checkSpent();
});
test('timer-expiry-disarms', async () => {
    const h=harness();await h.arm();h.flush(3000);assert.equal(h.state('deleteCamerasConfirmCount'),0);
    await h.c.removeAllCameras();assert.equal(h.calls.length,0);
});
for (const kind of ['edit','reopen']) test('stale-timer-cannot-disarm-new-' + kind, async () => {
    const h=harness();await h.arm();const stale=[...h.timers.values()].find(t => t.delay===3000).fn;
    if(kind==='reopen') { h.c.closeDeleteAllCamerasModal();h.c.openDeleteAllCamerasModal(); }
    h.type(h.nodes['delete-cameras-code'].textContent);await h.c.removeAllCameras();stale();
    assert.equal(h.state('deleteCamerasConfirmCount'),1);const pending=h.c.removeAllCameras();h.reply();await pending;
});
test('confirmation-consumed-before-fetch-and-duplicates-refused', async () => {
    const h=harness();await h.arm();const pending=h.c.removeAllCameras();
    assert.equal(h.nodes['delete-cameras-modal'].classList.contains('active'),false,'the bar takes over from the dialog');
    assert.equal(h.calls.length,1);assert.equal(h.state('deleteCamerasCode'),'');assert.equal(h.state('deleteCamerasConfirmCount'),0);
    assert.equal(h.nodes['delete-cameras-code-input'].disabled,true);assert.equal(h.nodes['delete-cameras-btn'].disabled,true);
    assert.equal(h.calls[0].init.method,'POST');assert.equal(h.calls[0].init.redirect,'error');
    assert.equal(h.calls[0].init.headers['Content-Type'],'application/json');assert.equal(h.calls[0].init.body,'{}');
    await h.c.removeAllCameras();h.type('');await h.c.removeAllCameras();assert.equal(h.calls.length,1);
    h.reply();await pending;h.checkSpent();assert.equal(h.nodes['camera-list'].innerHTML,fragment);
    assert.equal(h.nodes['modal-camera-list'].innerHTML,fragment);assert.equal(h.refreshes,1);
    assert.deepEqual(h.notices,[]);
});
test('close-reopen-during-pending-cannot-start-new-attempt', async () => {
    const h=harness();await h.arm();const pending=h.c.removeAllCameras();h.c.closeDeleteAllCamerasModal();h.c.openDeleteAllCamerasModal();
    await h.c.removeAllCameras();assert.equal(h.calls.length,1);assert.equal(h.state('deleteCamerasPending'),true);
    assert.equal(h.nodes['delete-cameras-modal'].classList.contains('active'),true,'reopening shows the running removal');
    assert.match(h.nodes['delete-cameras-code'].textContent,/^Deleting\./);assert.equal(h.nodes['delete-cameras-btn'].textContent,'Deleting...');
    h.reply();await pending;h.checkSpent();
});
test('outside-close-and-stale-focus-do-not-restore-state', async () => {
    const h=harness();h.c.openDeleteAllCamerasModal();const focus=[...h.timers.values()].find(t => t.delay===100).fn;
    const modal=h.nodes['delete-cameras-modal'];modal.onclick({target:modal});focus();assert.equal(h.nodes['delete-cameras-code-input'].focuses,0);
    await h.c.removeAllCameras();await h.c.removeAllCameras();assert.equal(h.calls.length,0);
});
test('stale-confirmation-timer-cannot-enable-pending-button', async () => {
    const h=harness();await h.arm();const stale=[...h.timers.values()].find(t => t.delay===3000).fn;
    const pending=h.c.removeAllCameras();stale();assert.equal(h.nodes['delete-cameras-btn'].disabled,true);h.reply();await pending;
});
for (const [name,status,operation,network] of [['success',200,'1',false],['failure',500,'1',false],['proxy',504,null,false],['network',0,null,true]])
    test('fresh-confirmation-after-' + name, async () => {
        const h=harness();await h.arm();const pending=h.c.removeAllCameras();
        if(network) h.calls[0].reject(new Error('lost'));else h.reply(status,operation);
        await pending;h.checkSpent();assert.equal(h.calls.length,1);assert.equal(h.notices.length,operation ? 0 : 1);
        await h.c.removeAllCameras();await h.c.removeAllCameras();assert.equal(h.calls.length,1);
        await h.arm();assert.equal(h.calls.length,1);const again=h.c.removeAllCameras();assert.equal(h.calls.length,2);
        h.reply();await again;h.checkSpent();
    });
test('missing-camera-lists-are-fine', async () => {
    const h=harness({missing:['camera-list','modal-camera-list']});await h.arm();const pending=h.c.removeAllCameras();h.reply();await pending;
    h.checkSpent();assert.deepEqual(h.notices,[]);
});
