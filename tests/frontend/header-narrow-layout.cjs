'use strict';
const assert=require('node:assert/strict'),fs=require('node:fs'),path=require('node:path');
const root=path.join(__dirname,'..','..');
const read=(...p)=>fs.readFileSync(path.join(root,...p),'utf8');
const html=read('web','templates','index.html'),layout=read('web','static','header-layout.css'),style=read('web','static','style.css');

function stylesheetLinkedAfterStyleCss(){
 const links=[...html.matchAll(/<link rel="stylesheet" href="([^"]+)">/g)].map(m=>m[1]);
 assert.equal(links.filter(l=>l==='/static/header-layout.css').length,1);
 assert.ok(links.indexOf('/static/header-layout.css')>links.indexOf('/static/style.css'),'loaded after style.css');
}

function usesTheSameBreakpointAsStyleCss(){
 assert.ok(style.includes('@media (max-width: 768px)'));
 assert.ok(layout.includes('@media (max-width: 768px)'));
}

function narrowRulesTightenTheCameraControlRows(){
 const flat=layout.slice(layout.indexOf('@media (max-width: 768px)')).replace(/\s+/g,' ');
 assert.ok(flat.includes('.timeline-controls { gap: 6px !important; }'));
 assert.ok(flat.includes('.timeline-controls .control-group input, .timeline-controls .control-group select, .timeline-controls .control-group button { margin: 0; }'));
 const inline=html.match(/<div class="timeline-controls" style="([^"]*)"/);
 assert.ok(inline&&inline[1].includes('gap: 15px;'),'the inline gap that the !important rule overrides is still there');
}

function transportBoxHasRoomOnItsOwnRow(){
 const box=html.match(/<div class="header-transport-box" style="([^"]*)"/);
 assert.ok(box&&box[1].includes('padding: 10px 15px;'));
}

for(const t of [stylesheetLinkedAfterStyleCss,usesTheSameBreakpointAsStyleCss,narrowRulesTightenTheCameraControlRows,transportBoxHasRoomOnItsOwnRow])t();
console.log('PASS header narrow layout: stylesheet linked after style.css, 768px rules tighten the camera control rows, transport box has vertical padding');
