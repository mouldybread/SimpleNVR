'use strict';
const assert=require('node:assert/strict'),fs=require('node:fs'),path=require('node:path');
const html=fs.readFileSync(path.join(__dirname,'..','..','web','templates','index.html'),'utf8');
const inlineStyle=re=>{const m=html.match(re);assert.ok(m,String(re));return m[1];};

function titleStaysLeftAndTakesTheFreeSpace(){
 const style=inlineStyle(/<h1 style="([^"]*)">/);
 assert.ok(style.includes('margin: 0 auto 0 0;'));
 assert.ok(style.includes('flex-shrink: 0;'));
}

function cameraControlBoxIsAsWideAsItsContent(){
 const style=inlineStyle(/<div class="timeline-controls" style="([^"]*)"/);
 assert.ok(!/(^|;\s*)flex:\s*1\b/.test(style),'the camera control box no longer stretches to fill the header');
 assert.ok(style.includes('margin: 0;'));
 assert.ok(style.includes('gap: 15px;'));
}

function headerOrder(){
 const at=s=>{const i=html.indexOf(s);assert.ok(i>-1,s);return i;};
 const order=[at('<h1 '),at('class="timeline-controls"'),at('class="header-transport-box"'),at('class="header-icon-box"')];
 assert.deepEqual(order,[...order].sort((a,b)=>a-b),'title, camera control box, transport box, icon box');
}

for(const t of [titleStaysLeftAndTakesTheFreeSpace,cameraControlBoxIsAsWideAsItsContent,headerOrder])t();
console.log('PASS header alignment: title left with auto right margin, camera control box shrinks to its content, boxes keep their order');
