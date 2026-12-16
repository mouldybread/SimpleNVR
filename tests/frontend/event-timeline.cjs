'use strict';
const assert=require('node:assert/strict'),fs=require('node:fs'),vm=require('node:vm');
class Element {
 constructor(tag){this.tagName=tag.toUpperCase();this.children=[];this.style={};this.parent=null;this.text='';this.attrs={};}
 setAttribute(name,value){this.attrs[name]=String(value);}
 set textContent(value){this.text=String(value);this.children=[];}
 get textContent(){return this.text+this.children.map(child=>child.textContent).join('');}
 set innerHTML(_){throw new Error('Unexpected HTML sink in tooltip');}
 appendChild(child){child.parent=this;this.children.push(child);return child;}
 remove(){if(this.parent){this.parent.children=this.parent.children.filter(child=>child!==this);this.parent=null;}}
}
const body=new Element('body');
const labels=[];
const ctx={fillRect(){},fillText(s){labels.push(String(s));},measureText(s){return {width:s.length*5};},beginPath(){},moveTo(){},lineTo(){},stroke(){},arc(){},fill(){},save(){},restore(){},translate(){},scale(){}};
const canvas={offsetWidth:1000,width:1000,height:85,style:{},getContext(){return ctx;},getBoundingClientRect(){return {left:0,top:0,width:500,height:170};},addEventListener(){}};
const context=vm.createContext({console,document:{readyState:'loading',body,createElement:tag=>new Element(tag),createElementNS:(ns,tag)=>new Element(tag),addEventListener(){},getElementById:id=>id==='timeline-canvas'?canvas:null},window:{},Path2D:class{constructor(d){this.d=d;}},setTimeout(){return 1;},clearTimeout(){}});
for(const file of ['web/static/js/icons.js','web/static/js/events.js','web/static/js/timeline-geometry.js','web/static/js/playback-state.js','web/static/js/playback-camera-date.js','web/static/js/playback-timeline-load.js','web/static/js/playback-canvas.js','web/static/js/playback-seek-session.js','web/static/js/playback-video-controls.js']) vm.runInContext(fs.readFileSync(file,'utf8'),context,{filename:file});
const run=code=>vm.runInContext(code,context);
const json=code=>JSON.parse(run(`JSON.stringify(${code})`));
function approx(a,b){assert.ok(Math.abs(a-b)<1e-7,`${a} != ${b}`);}
assert.ok(process.env.TZ,'test must run in a configured time zone');
const eventAt=(id,ms)=>({id,camera_name:'Front Door',label:'Custom',start_time:new Date(ms).toISOString(),duration_seconds:5});

// Day membership and marker position agree across DST days and local midnight.
for (const day of ['2026-03-08','2026-11-01','2026-11-10','2026-12-31']) {
 const bounds=context.timelineWindowForDay(day),start=Date.parse(bounds.start_time),end=Date.parse(bounds.end_time);
 const [y,m,d]=day.split('-').map(Number);
 run(`allEvents=${JSON.stringify([eventAt('before',start-1),eventAt('first',start),eventAt('last',end-1),eventAt('after',end)])};currentDate=new Date(${y},${m-1},${d});timelineZoomLevel=1;timelineOffset=0;timelineSegments=[];`);
 context.loadTimelineEvents(day);
 assert.deepEqual(json('timelineEvents.map(event=>event.id)'),['first','last'],day);
 context.renderTimeline();
 assert.equal(run(`timelineEvents.find(event=>event.id==='first')._canvasX`),0);
 approx(run(`timelineEvents.find(event=>event.id==='last')._canvasX`),1000*(end-1-start)/(end-start));
 context.loadTimelineEvents(context.localDateKey(new Date(end)));
 const next=json('timelineEvents.map(event=>event.id)');assert.ok(next.includes('after'));assert.equal(next.includes('last'),false);
 context.loadTimelineEvents(context.localDateKey(new Date(start-1)));
 const previous=json('timelineEvents.map(event=>event.id)');assert.ok(previous.includes('before'));assert.equal(previous.includes('first'),false);
}

// The tooltip shows the zone abbreviation, so the repeated DST hour is distinguishable.
{
 const times=['2026-11-01T01:30:00-05:00','2026-11-01T01:30:00-06:00'];
 const zoneName=iso=>new Intl.DateTimeFormat(undefined,{timeZoneName:'short'}).formatToParts(new Date(iso)).find(part=>part.type==='timeZoneName').value;
 for (const iso of times) {
  const text=context.eventTriggerTimeText(iso);
  assert.ok(text.includes(zoneName(iso)),`${text} lacks ${zoneName(iso)}`);
  context.showEventTooltip({id:'z',label:'Custom',camera_name:'Front Door',start_time:iso,duration_seconds:5},0,0);
  assert.ok(body.textContent.includes(text));
 }
 if (process.env.TZ==='America/Chicago') {
  assert.notEqual(zoneName(times[0]),zoneName(times[1]));
  assert.notEqual(context.eventTriggerTimeText(times[0]),context.eventTriggerTimeText(times[1]));
 }
 context.hideEventTooltip();assert.equal(body.children.length,0);
}

// Grouping follows the zoom level: one minute apart is one marker for the day and two when zoomed in.
{
 const start=Date.parse(context.timelineWindowForDay('2026-11-10').start_time);
 run(`currentDate=new Date(2026,10,10);timelineZoomLevel=1;timelineOffset=0;timelineSegments=[];timelineEvents=${JSON.stringify([eventAt('p',start+30000),eventAt('q',start+90000)])};`);
 const sizes=()=>json('timelineEvents.map(event=>event._cluster.length)');
 context.renderTimeline();assert.deepEqual(sizes(),[2,2]);
 run('timelineZoomLevel=24;timelineOffset=0;');context.renderTimeline();assert.deepEqual(sizes(),[1,1]);
}
console.log('Event timeline day, DST and grouping regressions passed in '+process.env.TZ);
