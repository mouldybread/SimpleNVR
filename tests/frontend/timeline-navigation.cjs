'use strict';
// The timeline's scroll bar, zoom buttons and draggable playhead (web/static/js/timeline-navigation.js).
const assert=require('node:assert/strict'),fs=require('node:fs'),vm=require('node:vm'),{test}=require('node:test');
const HOUR=3600000;

function page() {
  const element=(width,rect)=>({style:{},attributes:{},listeners:{},width,height:85,disabled:false,
    setAttribute(name,value){this.attributes[name]=value;},focus(){},setPointerCapture(){},releasePointerCapture(){},
    addEventListener(type,fn){(this.listeners[type]=this.listeners[type] || []).push(fn);},getBoundingClientRect(){return rect();}});
  const box=(left,width)=>({left,right:left+width,width,top:0,height:85});
  const bar=element(1000,()=>box(0,1000)),thumb=element(0,()=>box(parseFloat(thumb.style.left)*10,parseFloat(thumb.style.width)*10));
  const canvas=element(1000,()=>box(0,1000)),zoomOut=element(),zoomIn=element(),texts=[],seeks=[],frames=new Map(),docListeners=[];let frame=0;
  canvas.offsetWidth=1000;
  canvas.getContext=()=>new Proxy({measureText:s=>({width:s.length*7}),fillText:s=>texts.push(s)},{get:(o,k)=>k in o?o[k]:()=>{},set:(o,k,v)=>{o[k]=v;return true;}});
  const ids={'timeline-canvas':canvas,'timeline-scroll':bar,'timeline-scroll-thumb':thumb,'timeline-zoom-out':zoomOut,'timeline-zoom-in':zoomIn};
  const context=vm.createContext({console,Path2D:class{},window:{},setTimeout(){return 1;},clearTimeout(){},
    requestAnimationFrame(fn){frames.set(++frame,fn);return frame;},cancelAnimationFrame(id){frames.delete(id);},
    document:{readyState:'loading',body:{},getElementById:id=>ids[id] || null,addEventListener:(type,fn)=>docListeners.push([type,fn])}});
  for (const file of ['icons','events','timeline-geometry','playback-state','playback-canvas','timeline-navigation']) vm.runInContext(fs.readFileSync(`web/static/js/${file}.js`,'utf8'),context,{filename:file+'.js'});
  const run=code=>vm.runInContext(code,context);
  context.seekToTime=date=>{seeks.push(date.getTime());run('currentTimePosition='+date.getTime());};
  run('currentDate=new Date(2026,10,10)');context.setupTimelineControls();context.setupTimelineZoom();context.setupTimelineNavigation();context.renderTimeline();
  const start=run('timelineViewport().dayStart');
  const fire=(target,type,props={})=>{const e={button:0,pointerId:1,pointerType:'mouse',clientX:0,clientY:40,deltaX:0,deltaY:0,prevented:false,preventDefault(){this.prevented=true;},stopPropagation(){},...props};for (const fn of target.listeners[type] || []) fn(e);return e;};
  return {run,context,bar,thumb,canvas,zoomIn,zoomOut,texts,seeks,start,fire,docListeners,
    key(key){for (const [type,fn] of docListeners) if (type==='keydown') fn({key,preventDefault(){},stopImmediatePropagation(){}});},
    nextFrame(){const due=[...frames.values()];frames.clear();due.forEach(fn=>fn());},frames,
    hour:()=>run('timelineOffset')};
}
const near=(a,b,by=1e-6)=>assert.ok(Math.abs(a-b)<=by,`${a} != ${b}`);

test('the scroll bar is full and does nothing while the whole day is visible',()=>{
  const p=page();assert.equal(p.thumb.style.width,'100%');assert.equal(p.bar.attributes['aria-disabled'],'true');assert.equal(p.zoomOut.disabled,true);
  p.fire(p.bar,'pointerdown',{clientX:700});p.fire(p.bar,'pointermove',{clientX:900});assert.equal(p.hour(),0);
});
test('dragging the scroll bar moves through the day and stops at both ends',()=>{
  const p=page();p.context.zoomTimeline(4,0);assert.equal(p.thumb.style.width,'25%');
  p.fire(p.bar,'pointerdown',{clientX:100});assert.equal(p.hour(),0,'grabbing the thumb does not move it');
  p.fire(p.bar,'pointermove',{clientX:475});near(p.hour(),9);near(parseFloat(p.thumb.style.left),37.5);
  p.fire(p.bar,'pointermove',{clientX:5000});near(p.hour(),18);near(parseFloat(p.thumb.style.left),75);assert.equal(p.bar.attributes['aria-valuenow'],'100');
  p.fire(p.bar,'pointermove',{clientX:-5000});assert.equal(p.hour(),0);
  p.fire(p.bar,'pointerup');p.fire(p.bar,'pointermove',{clientX:475});assert.equal(p.hour(),0,'released');
});
test('pressing beside the thumb brings it there, also at the closest zoom',()=>{
  const p=page();p.context.zoomTimeline(4,0);p.fire(p.bar,'pointerdown',{clientX:500});near(p.hour(),9);
  const q=page();q.context.zoomTimeline(96,0);assert.equal(q.thumb.style.width,'4%');q.fire(q.bar,'pointerdown',{clientX:1000});near(q.hour(),23.75);near(parseFloat(q.thumb.style.left),96);
});
test('the keyboard scrolls',()=>{
  const p=page();p.context.zoomTimeline(4,0);
  for (const [key,hour] of [['ArrowRight',0.6],['PageDown',6.6],['ArrowLeft',6],['PageUp',0],['End',18],['Home',0]]) {assert.ok(p.fire(p.bar,'keydown',{key}).prevented);near(p.hour(),hour);}
  assert.equal(p.fire(p.bar,'keydown',{key:'Tab'}).prevented,false);
});
test('the wheel zooms; with Shift or sideways it scrolls',()=>{
  const p=page();p.fire(p.canvas,'wheel',{clientX:500,deltaY:-1});near(p.run('timelineZoomLevel'),1.25);
  p.context.zoomTimeline(4,0);const at=p.hour();
  p.fire(p.canvas,'wheel',{deltaY:1,shiftKey:true});near(p.hour(),at+0.6);p.fire(p.canvas,'wheel',{deltaX:-5});near(p.hour(),at);near(p.run('timelineZoomLevel'),4);
});
test('the buttons zoom around the visible playhead and stop at the limits',()=>{
  const p=page();p.run(`currentTimePosition=${p.start+6*HOUR}`);p.context.zoomTimelineStep(2);near(p.hour(),3);assert.equal(p.zoomOut.disabled,false);
  for (let i=0;i<9;i++) p.context.zoomTimelineStep(2);
  assert.equal(p.run('timelineZoomLevel'),96);assert.equal(p.zoomIn.disabled,true);near(p.run('TimelineGeometry.fractionAt(currentTimePosition,timelineViewport())'),0.25);
});
test('dragging the playhead shows the time and seeks once, on release',()=>{
  const p=page();p.run(`currentTimePosition=${p.start+12*HOUR}`);
  p.fire(p.canvas,'mousemove',{clientX:503});assert.equal(p.canvas.style.cursor,'ew-resize');
  p.fire(p.canvas,'pointerdown',{clientX:503});p.texts.length=0;p.fire(p.canvas,'pointermove',{clientX:253});
  assert.ok(p.texts.includes('06:00:00'),'the line keeps its distance to the pointer');assert.deepEqual(p.seeks,[]);
  p.run(`currentTimePosition=${p.start+12*HOUR+1000}`);p.texts.length=0;p.context.renderTimeline();assert.ok(p.texts.includes('06:00:00'),'playback does not move the dragged line');
  p.fire(p.canvas,'pointerup',{clientX:253});assert.deepEqual(p.seeks,[p.start+6*HOUR]);
  p.fire(p.canvas,'click',{clientX:253});assert.equal(p.seeks.length,1,'the click after the release is not a second seek');assert.equal(p.frames.size,0);
  p.fire(p.canvas,'pointerdown',{clientX:500});p.fire(p.canvas,'pointerup',{clientX:500});p.fire(p.canvas,'click',{clientX:500});assert.equal(p.seeks.length,2,'the next click works');
});
test('a press without movement stays a click',()=>{
  const p=page();p.run(`currentTimePosition=${p.start+12*HOUR}`);p.fire(p.canvas,'pointerdown',{clientX:500});p.fire(p.canvas,'pointermove',{clientX:501});p.fire(p.canvas,'pointerup',{clientX:501});assert.deepEqual(p.seeks,[]);
  p.fire(p.canvas,'click',{clientX:501});assert.equal(p.seeks.length,1);
});
test('Escape and a cancelled touch put the line back',()=>{
  for (const cancel of [p=>p.key('Escape'),p=>p.fire(p.canvas,'pointercancel')]) {
    const p=page();p.run(`currentTimePosition=${p.start+12*HOUR}`);p.fire(p.canvas,'pointerdown',{clientX:500});p.fire(p.canvas,'pointermove',{clientX:300});cancel(p);
    p.fire(p.canvas,'pointerup',{clientX:300});p.fire(p.canvas,'click',{clientX:300});
    assert.deepEqual(p.seeks,[]);assert.equal(p.run('timelineScrubTime'),null);assert.equal(p.run('currentTimePosition'),p.start+12*HOUR);
  }
});
test('away from the line nothing is dragged; touch may miss by more',()=>{
  const p=page();p.run(`currentTimePosition=${p.start+12*HOUR}`);
  p.fire(p.canvas,'pointerdown',{clientX:515});p.fire(p.canvas,'pointermove',{clientX:300});assert.equal(p.run('timelineScrubTime'),null);
  p.fire(p.canvas,'pointerdown',{clientX:515,pointerType:'touch'});p.fire(p.canvas,'pointermove',{clientX:300});assert.notEqual(p.run('timelineScrubTime'),null);
});
test('an unplayable part is refused, as for a click',()=>{
  const p=page();p.context.openRecUnplayableAt=()=>true;p.run(`currentTimePosition=${p.start+12*HOUR}`);
  p.fire(p.canvas,'pointerdown',{clientX:500});p.fire(p.canvas,'pointermove',{clientX:600});p.fire(p.canvas,'pointerup');assert.deepEqual(p.seeks,[]);
});
test('held at the edge, the line scrolls the timeline; it cannot leave the day',()=>{
  const p=page();p.run(`currentTimePosition=${p.start+3*HOUR}`);p.context.zoomTimeline(4,0);
  p.fire(p.canvas,'pointerdown',{clientX:500});p.fire(p.canvas,'pointermove',{clientX:995});p.nextFrame();assert.ok(p.hour()>0);
  for (let i=0;i<2000;i++) p.nextFrame();
  near(p.hour(),18);p.fire(p.canvas,'pointermove',{clientX:1400});p.fire(p.canvas,'pointerup',{clientX:1400});assert.deepEqual(p.seeks,[p.start+24*HOUR-1]);
});
