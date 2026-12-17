'use strict';
const assert=require('node:assert/strict'),fs=require('node:fs'),vm=require('node:vm');
const file='web/static/js/playback-canvas.js',source=fs.readFileSync(file,'utf8');
const context=vm.createContext({console});
vm.runInContext(source,context,{filename:file});
const plain=value=>JSON.parse(JSON.stringify(value));
const ms=seconds=>Date.UTC(2026,10,10,12,0,seconds);
const seg=(a,b)=>({camera_id:'a',start_time:new Date(ms(a)).toISOString(),end_time:new Date(ms(b)).toISOString()});
const join=(list,gap)=>plain(gap===undefined?context.joinTimelineSegments(list):context.joinTimelineSegments(list,gap));
const span=(a,b)=>({start:ms(a),end:ms(b)});

assert.equal(vm.runInContext('TIMELINE_JOIN_GAP_MS',context),5000);
assert.deepEqual(join([]),[]);
assert.deepEqual(join([seg(0,60)]),[span(0,60)]);

// Chunks that meet, or overlap by the one second the stamped names can overlap by, are one block.
assert.deepEqual(join([seg(0,60),seg(60,120)]),[span(0,120)]);
assert.deepEqual(join([seg(0,61),seg(60,120)]),[span(0,120)]);

// Gaps up to the limit are joined; a larger gap stays visible.
assert.deepEqual(join([seg(0,60),seg(61,120)]),[span(0,120)]);
assert.deepEqual(join([seg(0,60),seg(64,120)]),[span(0,120)]);
assert.deepEqual(join([seg(0,60),seg(65,120)]),[span(0,120)]);
assert.deepEqual(join([seg(0,60),seg(66,120)]),[span(0,60),span(66,120)]);
assert.deepEqual(join([seg(0,60),seg(61,120)],0),[span(0,60),span(61,120)]);

// Order does not matter, a contained segment does not shorten the block, and a chain is one block.
assert.deepEqual(join([seg(60,120),seg(0,60)]),[span(0,120)]);
assert.deepEqual(join([seg(0,120),seg(10,20)]),[span(0,120)]);
assert.deepEqual(join([seg(0,60),seg(62,122),seg(124,184)]),[span(0,184)]);

// Invalid and empty segments are dropped, and the input is left alone.
assert.deepEqual(join([{camera_id:'a',start_time:'invalid',end_time:'invalid'},seg(5,5),seg(10,0),seg(0,60)]),[span(0,60)]);
const input=[seg(60,120),seg(0,60)],before=JSON.stringify(input);
context.joinTimelineSegments(input);assert.equal(JSON.stringify(input),before);

// renderTimeline must draw the joined spans, not the raw segments.
assert.ok(source.includes('joinTimelineSegments(timelineSegments.filter(segment=>segment.camera_id===id))'));

console.log('Timeline segment join regressions passed in '+process.env.TZ);
