'use strict';
const assert=require('node:assert/strict'),fs=require('node:fs'),path=require('node:path');
const root=path.join(__dirname,'..','..');
const read=(...p)=>fs.readFileSync(path.join(root,...p),'utf8');
const html=read('web','templates','index.html'),css=read('web','static','style.css');
const attr=(tag,name)=>{const m=tag.match(new RegExp('\\s'+name+'="([^"]*)"'));return m?m[1]:null;};
const rootVars={};for(const m of ((css.match(/:root\s*\{([^}]*)\}/)||['',''])[1]).matchAll(/(--[a-z0-9-]+)\s*:\s*([^;]+);/g))rootVars[m[1]]=m[2].trim();
const resolve=v=>v.replace(/var\((--[a-z0-9-]+)\)/g,(m,n)=>rootVars[n]);
const boxes=[...html.matchAll(/<div class="header-icon-box"[^>]*>([\s\S]*?)<\/div>/g)];

function oneBoxWithTheIconButtonsInOrder(){
 assert.equal(boxes.length,1);
 const inner=boxes[0][1];
 const clicks=[...inner.matchAll(/<button\b[^>]*>/g)].map(m=>attr(m[0],'onclick'));
 assert.deepEqual(clicks,['openEventsModal()','toggleExportPanel()','openCameraSettings();','openSessionSettings();','openMQTTSettings();','openESPHomeSettings();','cycleTheme()','toggleNotices()','signOut()']);
 assert.match(inner.replace(/<button\b[^>]*>[\s\S]*?<\/button>/g,''),/^\s*$/,'only the icon buttons are inside');
}

function boxSitsAfterTheCameraControlBox(){
 const controls=html.indexOf('class="timeline-controls"');
 assert.ok(controls>-1&&controls<boxes[0].index);
 assert.ok(boxes[0].index<html.indexOf('id="download-btn"'));
 assert.ok(html.indexOf('id="fullscreen-btn"')<boxes[0].index,'the toolbar buttons are not inside the box');
}

function boxLooksLikeTheCameraControlBox(){
 const rule=css.match(/\.timeline-controls\s*\{([^}]*)\}/);
 assert.ok(rule);
 const decl=name=>{const m=rule[1].match(new RegExp(name+':\\s*([^;]+);'));assert.ok(m,name);return m[1].trim();};
 const style=attr(boxes[0][0],'style');
 assert.ok(resolve(style).includes('background: '+resolve(decl('background'))+';'),'same background as the camera control box');
 assert.ok(style.includes('border-radius: '+decl('border-radius')+';'),'same corner radius as the camera control box');
 assert.ok(style.includes('gap: 10px;'));
}

function headerWrapsWhenNarrow(){
 const header=html.match(/<div class="section-header" style="([^"]*)"/);
 assert.ok(header&&header[1].includes('flex-wrap: wrap;'));
}

for(const t of [oneBoxWithTheIconButtonsInOrder,boxSitsAfterTheCameraControlBox,boxLooksLikeTheCameraControlBox,headerWrapsWhenNarrow])t();
console.log('PASS header icon box: one box with the icon buttons in order, styled like the camera control box, header wraps when narrow');
