const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');

// Deliberately reject every HTML parsing sink during the two renderers.
// This is a DOM-contract test, not a browser integration test.
class Element {
  constructor(tag) { this.tagName = tag.toUpperCase(); this.children = []; this.style = {}; this.listeners = {}; this.text = ''; this.parent = null; this.attrs = {}; }
  set textContent(value) { this.text = String(value); this.children = []; }
  get textContent() { return this.text + this.children.map(child => child.textContent).join(''); }
  set innerHTML(_) { throw new Error('HTML sink used'); }
  insertAdjacentHTML() { throw new Error('HTML sink used'); }
  set outerHTML(_) { throw new Error('HTML sink used'); }
  setAttribute(name, value) { if (/^on/i.test(name)) throw new Error('inline handler used'); this.attrs[name] = String(value); }
  appendChild(child) { child.parent = this; this.children.push(child); return child; }
  replaceChildren(...children) { this.text = ''; this.children = []; children.forEach(child => this.appendChild(child)); }
  addEventListener(name,fn) { this.listeners[name] = fn; }
  remove() { if (this.parent) this.parent.children = this.parent.children.filter(child => child !== this); }
  click() { assert.equal(this.onclick,undefined); this.listeners.click?.(); }
}
const list = new Element('div');
const body = new Element('body');
const context = vm.createContext({console,document:{readyState:'loading',body,addEventListener(){},createElement:tag => new Element(tag),createElementNS:(ns,tag) => new Element(tag),getElementById:id => id === 'events-list' ? list : null},window:{}});
for (const file of ['web/static/js/icons.js','web/static/js/events.js','web/static/js/playback-state.js','web/static/js/playback-camera-date.js','web/static/js/playback-timeline-load.js','web/static/js/playback-canvas.js','web/static/js/playback-seek-session.js','web/static/js/playback-video-controls.js']) vm.runInContext(fs.readFileSync(file,'utf8'),context,{filename:file});
const payload = `<img src=x onerror="globalThis.pwned=1"><svg onload="globalThis.pwned=2">& ' \\ </script>`;
const camera = `front');globalThis.pwned=3;// ${payload}`;
const timestamp = `');globalThis.pwned=4;//`;
const event = {id:payload,label:payload,camera_name:camera,start_time:timestamp,duration_seconds:payload};
let navigation;
context.seekToEvent = (...args) => { navigation = args; };
const descendants = node => [node,...node.children.flatMap(descendants)];
const iconNames = node => descendants(node).filter(n => n.tagName === 'USE').map(n => n.attrs.href.split('#i-')[1]);
context.renderEventsList([event]);
assert.ok(list.textContent.includes(payload)); assert.ok(list.textContent.includes(camera));
assert.equal(descendants(list).filter(node => node.tagName === 'IMG' || node.tagName === 'SCRIPT').length,0);
// Icons are the only SVG. They come from fixed names, never from the payload.
assert.ok(descendants(list).some(node => node.tagName === 'SVG'));
assert.ok(descendants(list).filter(node => node.tagName === 'SVG').every(node => /^icon( icon-[a-z]+)?$/.test(node.attrs.class)));
assert.ok(descendants(list).filter(node => node.tagName === 'USE').every(node => /^\/static\/icons\.svg#i-[a-z0-9-]+$/.test(node.attrs.href)));
const button = descendants(list).find(node => node.tagName === 'BUTTON');
assert.ok(button); button.click(); assert.deepEqual(navigation,[camera,timestamp]); assert.equal(context.pwned,undefined);
context.showEventTooltip(event,10,20);
assert.equal(body.children.length,1); assert.ok(body.children[0].textContent.includes(payload)); assert.ok(body.children[0].textContent.includes(camera));
// Any label that is not an own property of the icon table gets the bell, including prototype names.
for (const label of ['constructor','__proto__','toString','hasOwnProperty']) {
  assert.equal(context.eventIconName(label),'bell');
  context.showEventTooltip({...event,label},10,20);
  assert.equal(body.children.length,1); assert.ok(body.children[0].textContent.startsWith(' '+label)); assert.equal(iconNames(body.children[0])[0],'bell');
}
assert.equal(context.eventIconName('Motion Detected'),'eye');
assert.equal(context.eventIconName('Custom MQTT label'),'bell'); assert.equal(context.eventIconName(undefined),'bell'); assert.equal(context.eventIconName(42),'bell');
context.hideEventTooltip(); assert.equal(body.children.length,0);
context.renderEventsList([]); assert.equal(list.textContent,'No events to display');
const normal = {id:'normal',label:'Motion Detected',camera_name:'Front Door',start_time:'2026-11-10T12:00:00Z',duration_seconds:10,lead_in:{requested_seconds:30,declared_seconds:25,status:'partial',basis:'declared_segment_times'}};
context.renderEventsList([normal]);
assert.ok(list.textContent.includes('Front Door')); assert.ok(list.textContent.includes('10 seconds'));
// The lead-in line is tooltip-only; the log list does not show it.
assert.equal(list.textContent.includes('Lead-in'),false);
for (const name of ['eye','video','clock','timer','monitor-play']) assert.ok(iconNames(list).includes(name),name);
context.renderEventsList([{...normal,label:'Custom label'}]); assert.ok(iconNames(list).includes('bell'));
assert.equal(context.pwned,undefined);

// Lead-in text: declared values only; anything absent or implausible is "not recorded".
const lead = (requested,declared,status) => ({lead_in:{requested_seconds:requested,declared_seconds:declared,status,basis:'declared_segment_times'}});
assert.equal(context.eventLeadInText({...normal,...lead(30,30,'full')}),'Lead-in: 30 s declared of 30 s requested (full)');
assert.equal(context.eventLeadInText({...normal,...lead(30,25,'partial')}),'Lead-in: 25 s declared of 30 s requested (partial)');
assert.equal(context.eventLeadInText({...normal,...lead(30,12.34,'partial')}),'Lead-in: 12.3 s declared of 30 s requested (partial)');
assert.equal(context.eventLeadInText({...normal,...lead(30,0,'none')}),'Lead-in: none declared of 30 s requested');
const unrecorded = 'Lead-in: not recorded';
for (const bad of [undefined,null,{},[],'x',7,true]) assert.equal(context.eventLeadInText({id:'x',lead_in:bad}),unrecorded);
for (const bad of [undefined,null,'event',5]) assert.equal(context.eventLeadInText(bad),unrecorded);
for (const value of ['25',NaN,Infinity,-1,null,undefined,{},[]]) {
  assert.equal(context.eventLeadInText(lead(30,value,'partial')),unrecorded);
  assert.equal(context.eventLeadInText(lead(value,10,'partial')),unrecorded);
}
assert.equal(context.eventLeadInText(lead(0,0,'none')),unrecorded);
assert.equal(context.eventLeadInText(lead(30,31,'partial')),unrecorded);
assert.equal(context.eventLeadInText(lead(30,5,'none')),unrecorded);
assert.equal(context.eventLeadInText(lead(30,0,'partial')),unrecorded);
for (const status of ['',undefined,null,'Partial','unknown',payload,{},['full']]) assert.equal(context.eventLeadInText(lead(30,25,status)),unrecorded);

// Trigger time: date, time and zone abbreviation; hostile or non-string input is "unknown time".
const zoneName = iso => new Intl.DateTimeFormat(undefined,{timeZoneName:'short'}).formatToParts(new Date(iso)).find(part => part.type === 'timeZoneName').value;
const triggerText = context.eventTriggerTimeText(normal.start_time);
assert.ok(triggerText.includes(zoneName(normal.start_time)),triggerText); assert.ok(triggerText.includes('2026'));
for (const bad of [timestamp,'',' ',null,undefined,12345,{},'not-a-date']) assert.equal(context.eventTriggerTimeText(bad),'unknown time');

// Tooltip details: camera, label, trigger time and the lead-in line.
context.showEventTooltip(normal,10,20);
assert.equal(body.children.length,1);
const single = body.children[0].textContent;
for (const expected of ['Motion Detected','Front Door',triggerText,'Lead-in: 25 s declared of 30 s requested (partial)','10s']) assert.ok(single.includes(expected),expected);
assert.equal(single.includes('not recorded'),false);
context.showEventTooltip({...normal,lead_in:undefined},10,20); assert.ok(body.children[0].textContent.includes(unrecorded));
context.showEventTooltip(event,10,20); assert.ok(body.children[0].textContent.includes('unknown time')); assert.ok(body.children[0].textContent.includes(unrecorded));

// A marker that stands for several events lists up to five and counts the rest.
const group = Array.from({length:7},(_,index) => ({...normal,id:'e'+index,label:'Custom '+index,start_time:new Date(Date.UTC(2026,10,10,12,0,index)).toISOString()}));
group.forEach(member => { member._cluster = group; });
context.showEventTooltip(group[0],10,20);
assert.equal(body.children.length,1);
const grouped = body.children[0].textContent;
assert.ok(grouped.includes('7 events close together')); assert.ok(grouped.includes('+2 more'));
assert.equal(grouped.split('Lead-in:').length-1,5); assert.ok(grouped.includes('Custom 4')); assert.equal(grouped.includes('Custom 5'),false);
assert.ok(grouped.includes('Click to view the earliest recording'));
// A one-event group shows the single-event details.
const alone = {...normal}; alone._cluster = [alone];
context.showEventTooltip(alone,10,20); assert.ok(body.children[0].textContent.includes('Click to view recording'));
context.hideEventTooltip(); assert.equal(body.children.length,0);
assert.equal(context.pwned,undefined);
console.log('Event-list and tooltip DOM-contract regressions passed');
