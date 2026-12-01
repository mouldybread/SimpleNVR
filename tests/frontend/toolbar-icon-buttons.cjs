'use strict';
const assert=require('node:assert/strict'),fs=require('node:fs'),path=require('node:path'),vm=require('node:vm');
const root=path.join(__dirname,'..','..');
const read=f=>fs.readFileSync(path.join(root,f),'utf8');
const html=read('web/templates/index.html');
const files=['web/static/js/playback-state.js','web/static/js/playback-camera-date.js','web/static/js/playback-timeline-load.js','web/static/js/playback-canvas.js','web/static/js/playback-seek-session.js','web/static/js/playback-video-controls.js'];
const source=files.map(read).join('');
const PLAY='\u25B6\uFE0F',PAUSE='\u23F8\uFE0F',MUTED='\uD83D\uDD07',SOUND='\uD83D\uDD0A',FULL='\u26F6';
const attr=(tag,name)=>{const m=tag.match(new RegExp('\\s'+name+'="([^"]*)"'));return m?m[1]:null;};
const button=id=>{const m=html.match(new RegExp('<button\\b[^>]*\\bid="'+id+'"[^>]*>([\\s\\S]*?)</button>'));assert.ok(m,id);return {tag:m[0],text:m[1]};};

function markup(){
 for(const [id,text,label,onclick] of [['play-pause',PLAY,'Play recordings','togglePlayPause()'],['mute-all-btn',MUTED,'Unmute All','toggleMuteAll()'],['fullscreen-btn',FULL,'Fullscreen','toggleFullscreen()']]){
  const b=button(id);
  assert.equal(b.text,text,id);
  assert.doesNotMatch(b.text,/[A-Za-z]/,id+' is icon only');
  assert.equal(attr(b.tag,'type'),'button',id);
  assert.equal(attr(b.tag,'class'),'btn btn-small',id);
  assert.equal(attr(b.tag,'aria-label'),label,id);
  assert.equal(attr(b.tag,'title'),label,id);
  assert.equal(attr(b.tag,'onclick'),onclick,id);
 }
 assert.equal(attr(button('play-pause').tag,'aria-controls'),'video-grid');
}

function order(){
 const box=html.match(/<div class="header-transport-box"[^>]*>([\s\S]*?)<\/div>/);
 assert.ok(box);
 const pos=['play-pause','mute-all-btn','fullscreen-btn'].map(id=>box[1].indexOf('id="'+id+'"'));
 assert.ok(pos[0]>-1&&pos[0]<pos[1]&&pos[1]<pos[2],'play, mute, fullscreen keep their order and box');
 assert.ok(!box[1].includes('download-btn'));
 assert.ok(html.indexOf('id="fullscreen-btn"')<html.indexOf('id="download-btn"'));
}

function harness(){
 const buttons={};
 const make=text=>({textContent:text,attributes:{},setAttribute(k,v){this.attributes[k]=v;}});
 buttons['play-pause']=make(PLAY);buttons['mute-all-btn']=make(MUTED);
 const document={readyState:'loading',addEventListener(){},getElementById:id=>buttons[id]||null};
 const c=vm.createContext({console,document,setTimeout(){return 1;},clearTimeout(){}});
 vm.runInContext(source,c);
 return {c,buttons,document,run:code=>vm.runInContext(code,c)};
}

function playPauseIcons(){
 const h=harness(),b=h.buttons['play-pause'];
 h.run('isPlaying=false');h.c.setPlaybackButton();
 assert.equal(b.textContent,PLAY);assert.equal(b.attributes['aria-label'],'Play recordings');assert.equal(b.attributes.title,'Play recordings');
 h.run('isPlaying=true');h.c.setPlaybackButton();
 assert.equal(b.textContent,PAUSE);assert.equal(b.attributes['aria-label'],'Pause recordings');assert.equal(b.attributes.title,'Pause recordings');
 h.run('isPlaying=false');h.c.setPlaybackButton();
 assert.equal(b.textContent,PLAY);assert.equal(b.attributes.title,'Play recordings');
}

function retryMessageNamesThePlayButton(){
 const seek=read('web/static/js/playback-seek-session.js');
 const label=attr(button('play-pause').tag,'aria-label');
 assert.equal(label,'Play recordings');
 assert.ok(seek.includes("playbackError('Playback could not start; press the "+label+" button to retry or select another time')"),'the retry message names the Play button by its accessible name');
 assert.ok(!seek.includes('press Play to retry'));
}

function muteIcons(){
 const h=harness(),m=h.buttons['mute-all-btn'];
 h.c.a={muted:true};h.c.b={muted:true};h.run('videoPlayers=[a,b,null]');
 h.c.toggleMuteAll();
 assert.equal(h.c.a.muted,false);assert.equal(h.c.b.muted,false);
 assert.equal(m.textContent,SOUND);assert.equal(m.attributes['aria-label'],'Mute All');assert.equal(m.attributes.title,'Mute All');
 h.c.toggleMuteAll();
 assert.equal(h.c.a.muted,true);assert.equal(h.c.b.muted,true);
 assert.equal(m.textContent,MUTED);assert.equal(m.attributes['aria-label'],'Unmute All');assert.equal(m.attributes.title,'Unmute All');
 h.c.a.muted=false;h.c.b.muted=true;h.c.toggleMuteAll();
 assert.equal(h.c.a.muted,true);assert.equal(h.c.b.muted,true,'a mixed state mutes everything, as before');
 assert.equal(m.textContent,MUTED);assert.equal(m.attributes['aria-label'],'Unmute All');
}

function muteButtonResetsWhenTheGridIsRebuilt(){
 for(const cameras of ['[]',"['a']"]){
  const h=harness(),m=h.buttons['mute-all-btn'];
  h.buttons['video-grid']={innerHTML:'',style:{},appendChild(n){return n;}};
  h.document.createElement=()=>({style:{},children:[],className:'',textContent:'',innerHTML:'',appendChild(n){this.children.push(n);return n;}});
  if(h.run('typeof cameraColorMap')==='undefined')h.c.cameraColorMap={};
  h.run("currentDate=new Date(2026,10,10);allCameras=[{id:'a',name:'A'}];selectedCameras="+cameras+";videoPlayers=[]");
  m.textContent=SOUND;m.attributes['aria-label']='Mute All';m.attributes.title='Mute All';
  h.c.updateVideoGrid();
  assert.equal(m.textContent,MUTED,'cameras '+cameras);
  assert.equal(m.attributes['aria-label'],'Unmute All');assert.equal(m.attributes.title,'Unmute All');
  if(cameras!=='[]'){
   assert.equal(h.run('videoPlayers.length'),1);
   assert.equal(h.run('videoPlayers.every(v=>v.muted)'),true,'the rebuilt videos are muted, which the button now shows');
  }
 }
}

function emptyGridLeavesTheMuteButtonAlone(){
 const h=harness(),m=h.buttons['mute-all-btn'];
 h.run('videoPlayers=[]');h.c.toggleMuteAll();
 assert.equal(m.textContent,MUTED);assert.deepEqual(m.attributes,{});
 h.run('videoPlayers=[null]');h.c.toggleMuteAll();
 assert.equal(m.textContent,MUTED);assert.deepEqual(m.attributes,{});
}

function noInnerHtmlInChangedFunctions(){
 const cut=(text,from,to)=>{const s=text.indexOf(from),e=text.indexOf(to,s);assert.ok(s>-1&&e>s,from);return text.slice(s,e);};
 const seek=read('web/static/js/playback-seek-session.js'),controls=read('web/static/js/playback-video-controls.js');
 for(const body of [cut(seek,'function setPlaybackButton()','function stopMediaPlayback'),cut(controls,'function setMuteButton(','function updateVideoGrid')])
  assert.doesNotMatch(body,/innerHTML|insertAdjacentHTML|outerHTML/);
}

for(const t of [markup,order,playPauseIcons,retryMessageNamesThePlayButton,muteIcons,muteButtonResetsWhenTheGridIsRebuilt,emptyGridLeavesTheMuteButtonAlone,noInnerHtmlInChangedFunctions])t();
console.log('PASS toolbar icon buttons: icon-only Play, Mute and Fullscreen keep ids, order and handlers; title and aria-label follow state; mute button resets when the grid is rebuilt; retry message names the Play button; no innerHTML');
