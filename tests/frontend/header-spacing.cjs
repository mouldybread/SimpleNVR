'use strict';
const assert=require('node:assert/strict'),fs=require('node:fs'),path=require('node:path');
const root=path.join(__dirname,'..','..');
const read=(...p)=>fs.readFileSync(path.join(root,...p),'utf8');
const html=read('web','templates','index.html'),layout=read('web','static','header-layout.css'),style=read('web','static','style.css');
const flat=layout.replace(/\s+/g,' ');
const inline=re=>{const m=html.match(re);assert.ok(m,String(re));return m[1];};
const px=(text,re)=>{const m=text.match(re);assert.ok(m,String(re));return Number(m[1]);};

function boxPaddings(){
 assert.ok(inline(/<div class="section-header" style="([^"]*)"/).includes('padding: 15px 20px 5px;'));
 assert.ok(inline(/<div class="timeline-controls" style="([^"]*)"/).includes('padding: 8px 15px;'));
 assert.ok(inline(/<div class="header-transport-box" style="([^"]*)"/).includes('padding: 5px 15px;'));
}

function controlsHaveNoVerticalMargin(){
 assert.ok(flat.includes('.timeline-controls .control-group input, .timeline-controls .control-group select, .timeline-controls .control-group button { margin-top: 0; margin-bottom: 0; }'));
 assert.ok(flat.includes('.header-icon-box button { margin: 0; }'));
}

function gapsAroundTheViewportAreEqual(){
 const viewportToTimeline=px(style,/#video-grid\s*\{[^}]*margin-bottom:\s*(\d+)px/);
 const padding=inline(/<div class="section-header" style="([^"]*)"/).match(/padding:\s*(\d+)px\s+\d+px\s+(\d+)px;/);
 assert.ok(padding,'header padding is top, sides, bottom');
 const headerTop=Number(padding[1]),headerBottom=Number(padding[2]);
 const sectionTop=px(style,/\.section\s*\{[^}]*padding:\s*(\d+)px/);
 const headerMarginTop=px(style,/\.section-header\s*\{[^}]*margin:\s*(-?\d+)px/);
 assert.equal(sectionTop+headerMarginTop+headerTop,viewportToTimeline,'above the top bar equals viewport to timeline');
 const contentTop=px(layout,/#playback-content\s*\{\s*margin-top:\s*(\d+)px/);
 assert.equal(headerBottom+contentTop,viewportToTimeline,'top bar to viewport equals viewport to timeline');
 const timelineBottom=px(style,/\.timeline-container\s*\{[^}]*margin-bottom:\s*(\d+)px/);
 const sectionBottom=px(layout,/#playback-section\s*\{\s*padding-bottom:\s*(\d+)px/);
 assert.equal(timelineBottom+sectionBottom,viewportToTimeline,'under the timeline equals viewport to timeline');
}

for(const t of [boxPaddings,controlsHaveNoVerticalMargin,gapsAroundTheViewportAreEqual])t();
console.log('PASS header spacing: compact box paddings and no vertical control margins; the gaps above the top bar, bar-to-viewport, viewport-to-timeline and under-timeline are equal');
