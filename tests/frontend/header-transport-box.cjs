'use strict';
const assert=require('node:assert/strict'),fs=require('node:fs'),path=require('node:path');
const root=path.join(__dirname,'..','..');
const read=(...p)=>fs.readFileSync(path.join(root,...p),'utf8');
const html=read('web','templates','index.html'),css=read('web','static','style.css');
const attr=(tag,name)=>{const m=tag.match(new RegExp('\\s'+name+'="([^"]*)"'));return m?m[1]:null;};
const rootVars={};for(const m of ((css.match(/:root\s*\{([^}]*)\}/)||['',''])[1]).matchAll(/(--[a-z0-9-]+)\s*:\s*([^;]+);/g))rootVars[m[1]]=m[2].trim();
const resolve=v=>v.replace(/var\((--[a-z0-9-]+)\)/g,(m,n)=>rootVars[n]);
const transport=[...html.matchAll(/<div class="header-transport-box"[^>]*>([\s\S]*?)<\/div>/g)];
const icons=[...html.matchAll(/<div class="header-icon-box"[^>]*>([\s\S]*?)<\/div>/g)];
const IDS=['play-pause','mute-all-btn','fullscreen-btn'];

function oneBoxWithPlayMuteFullscreen(){
 assert.equal(transport.length,1);
 const inner=transport[0][1];
 assert.deepEqual([...inner.matchAll(/<button\b[^>]*>/g)].map(m=>attr(m[0],'id')),IDS);
 assert.match(inner.replace(/<button\b[^>]*>[\s\S]*?<\/button>/g,''),/^\s*$/,'only the three buttons are inside');
}

function outsideTheCameraControlBox(){
 const controls=html.indexOf('class="timeline-controls"');
 assert.ok(controls>-1&&controls<transport[0].index);
 const camera=html.slice(controls,transport[0].index);
 for(const id of IDS)assert.ok(!camera.includes('id="'+id+'"'),id+' is not inside the camera control box');
 for(const id of ['timeline-camera-selector','timeline-date-picker','speed-control'])assert.ok(camera.includes('id="'+id+'"'),id+' stays in the camera control box');
 assert.equal(icons.length,1);
 assert.ok(transport[0].index<icons[0].index,'the transport box comes before the icon box');
}

function styledLikeTheOtherBoxes(){
 const rule=css.match(/\.timeline-controls\s*\{([^}]*)\}/);
 assert.ok(rule);
 const decl=name=>{const m=rule[1].match(new RegExp(name+':\\s*([^;]+);'));assert.ok(m,name);return m[1].trim();};
 const style=attr(transport[0][0],'style');
 assert.ok(resolve(style).includes('background: '+resolve(decl('background'))+';'));
 assert.ok(style.includes('border-radius: '+decl('border-radius')+';'));
 const iconStyle=attr(icons[0][0],'style');
 assert.ok(style.includes('padding: 5px 15px;'),'vertical padding so the box is not cramped when it wraps onto its own row');
 assert.equal(style.replace('padding: 5px 15px;','padding: 0 15px;'),iconStyle,'otherwise the same style as the icon box');
}

for(const t of [oneBoxWithPlayMuteFullscreen,outsideTheCameraControlBox,styledLikeTheOtherBoxes])t();
console.log('PASS header transport box: Play, Mute and Fullscreen in their own box after the camera control box, styled like the icon box');
