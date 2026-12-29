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
const listeners={},rectangles=[],labels=[],lines=[],iconStrokes=[],timers=new Map(),seeks=[],fills=[],textColors=[],markerFills=[],docListeners={},mediaListeners={};let timerID=0,path=[];
const ctx={fillRect(...a){rectangles.push(a);fills.push(this.fillStyle);},fillText(s){labels.push(s);textColors.push(this.fillStyle);},measureText(s){return {width:s.length*5};},beginPath(){path=[];},moveTo(...a){path.push(a);},lineTo(...a){path.push(a);},stroke(shape){if(shape){iconStrokes.push({d:shape.d,color:this.strokeStyle,width:this.lineWidth});return;}lines.push({color:this.strokeStyle,path:[...path]});},arc(){},fill(){markerFills.push(this.fillStyle);},save(){},restore(){},translate(){},scale(){}};
const rect={left:10,top:20,width:500,height:170};
const canvas={offsetWidth:1000,width:1000,height:85,style:{},getContext(){return ctx;},getBoundingClientRect(){return rect;},addEventListener(k,fn){listeners[k]=fn;}};
const context=vm.createContext({console,document:{readyState:'loading',body,createElement:tag=>new Element(tag),createElementNS:(ns,tag)=>new Element(tag),addEventListener(type,fn){docListeners[type]=fn;},getElementById:id=>id==='timeline-canvas'?canvas:null},window:{matchMedia:()=>({addEventListener(type,fn){mediaListeners[type]=fn;}})},Path2D:class{constructor(d){this.d=d;}},setTimeout(fn,delay){const id=++timerID;timers.set(id,{fn,delay});return id;},clearTimeout(id){timers.delete(id);}});
for(const file of ['web/static/js/icons.js','web/static/js/events.js','web/static/js/timeline-geometry.js','web/static/js/playback-state.js','web/static/js/playback-camera-date.js','web/static/js/playback-timeline-load.js','web/static/js/playback-canvas.js','web/static/js/timeline-navigation.js','web/static/js/playback-seek-session.js','web/static/js/playback-video-controls.js']) vm.runInContext(fs.readFileSync(file,'utf8'),context,{filename:file});
const run=code=>vm.runInContext(code,context);context.performSeek=time=>seeks.push(time.getTime());
function flush(){for(const [id,timer] of [...timers])if(timer.delay===100){timers.delete(id);timer.fn();}}
function click(f,y=80){listeners.click({clientX:rect.left+f*rect.width,clientY:rect.top+y*rect.height/canvas.height});flush();}
function hover(event){listeners.mousemove({clientX:rect.left+event._canvasX*rect.width/canvas.width,clientY:rect.top+event._canvasY*rect.height/canvas.height});}
function approx(a,b){assert.ok(Math.abs(a-b)<1e-7,`${a} != ${b}`);}
context.setupTimelineControls();context.setupTimelineZoom();
for(const [month,day] of [[2,8],[10,1]]){
 run(`currentDate=new Date(2026,${month},${day});timelineZoomLevel=1;timelineOffset=0;timelineEvents=[];`);
 const v=context.timelineViewport(),start=v.dayStart,end=v.dayEnd;
 run(`timelineSegments=[{camera_id:'a',start_time:'${new Date(start-3600000).toISOString()}',end_time:'${new Date(start+3600000).toISOString()}'}];`);
 rectangles.length=0;context.renderTimeline();assert.equal(rectangles.at(-1)[0],0);approx(rectangles.at(-1)[2],1000*3600000/(end-start));
 click(0.5);assert.equal(seeks.at(-1),start+(end-start)/2);
 run('currentTimePosition='+seeks.at(-1));lines.length=0;context.renderTimeline();approx(lines.find(line=>line.color==='#fff').path[0][0],500);
 const anchor=run('TimelineGeometry.timeAt(0.5,timelineViewport())');
 listeners.wheel({clientX:260,clientY:180,deltaY:-1,preventDefault(){}});assert.equal(run('TimelineGeometry.timeAt(0.5,timelineViewport())'),anchor);
 click(0.5);assert.equal(seeks.at(-1),anchor);
 run('timelineZoomLevel=1;timelineOffset=0;');click(1);assert.equal(seeks.at(-1),end-1);
 run(`timelineSegments=[{camera_id:'a',start_time:'${new Date(end-3600000).toISOString()}',end_time:'${new Date(end+3600000).toISOString()}'}];`);
 rectangles.length=0;context.renderTimeline();approx(rectangles.at(-1)[0]+rectangles.at(-1)[2],1000);
 run(`timelineSegments=[{camera_id:'a',start_time:'invalid',end_time:'invalid'}];timelineEvents=[{start_time:'invalid',_canvasX:1,_canvasY:2},{start_time:'${new Date(end).toISOString()}',_canvasX:3,_canvasY:4}];`);
 rectangles.length=0;context.renderTimeline();assert.equal(rectangles.length,1);assert.equal(run('timelineEvents.some(event=>Number.isFinite(event._canvasX))'),false);
}
if(process.env.TZ==='America/Chicago'){
 run(`currentDate=new Date(2026,10,1);timelineZoomLevel=4;timelineOffset=0;timelineSegments=[];timelineEvents=['2026-11-01T01:30:00-05:00','2026-11-01T01:30:00-06:00'].map(start_time=>({start_time,camera_name:'a',label:'Motion Detected'}));`);
 labels.length=0;context.renderTimeline();assert.ok(labels.includes('01:00 UTC-05:00'));assert.ok(labels.includes('01:00 UTC-06:00'));
 assert.ok(run('timelineEvents[1]._canvasX>timelineEvents[0]._canvasX'));
 const navigations=[];context.navigateToEvent=(name,time)=>navigations.push([name,time]);
 for(let i=0;i<2;i++){const event=run(`timelineEvents[${i}]`);click(event._canvasX/canvas.width,event._canvasY);assert.deepEqual(navigations.at(-1),['a',event.start_time]);hover(event);assert.equal(canvas.style.cursor,'pointer');assert.equal(body.children.length,1);assert.equal(body.children[0].id,'event-tooltip');assert.ok(body.textContent.includes('Motion Detected'));}
 listeners.mouseleave();assert.equal(body.children.length,0);
 run('timelineOffset=10;');context.renderTimeline();assert.equal(run('timelineEvents.some(event=>Number.isFinite(event._canvasX))'),false);
}
run(`currentDate=new Date(2026,10,10);timelineZoomLevel=1;timelineOffset=0;timelineSegments=[];timelineEvents=[{start_time:new Date(2026,10,10,12).toISOString(),camera_name:'Front <img src=x>',label:'Motion Detected',duration_seconds:10}];`);
context.renderTimeline();const event=run('timelineEvents[0]');
hover(event);assert.equal(canvas.style.cursor,'pointer');assert.equal(body.children.length,1);assert.ok(body.textContent.includes('Front <img src=x>'));
hover(event);assert.equal(body.children.length,1,'repeat hover replaces the previous tooltip');
listeners.mousemove({clientX:rect.left,clientY:rect.top+rect.height});assert.equal(canvas.style.cursor,'default');assert.equal(body.children.length,0);
hover(event);assert.equal(body.children.length,1);listeners.mouseleave();assert.equal(body.children.length,0);assert.equal(run('eventTooltip'),null);
{
 // Markers closer than 12 px share one drawn marker; click opens the earliest event of the group.
 run(`currentDate=new Date(2026,10,10);timelineZoomLevel=1;timelineOffset=0;timelineSegments=[];`);
 const view=run('timelineViewport()'),msPerPx=(view.dayEnd-view.dayStart)/canvas.width,base=view.dayStart+10*3600000;
 const make=(id,label,px)=>({id,label,camera_name:'Cam '+id,start_time:new Date(base+px*msPerPx).toISOString(),duration_seconds:5});
 const a=make('a','Motion Detected',0),b=make('b','Custom',3),c=make('c','Custom',11.5),d=make('d','Custom',12.5),e=make('e','Custom',40);
 run(`timelineEvents=${JSON.stringify([c,a,e,b,d])};`);
 labels.length=0;iconStrokes.length=0;context.renderTimeline();
 const find=id=>run(`timelineEvents.find(event=>event.id==='${id}')`);
 const group=id=>JSON.parse(run(`JSON.stringify(timelineEvents.find(event=>event.id==='${id}')._cluster.map(event=>event.id))`));
 assert.deepEqual(group('c'),['a','b','c']);assert.deepEqual(group('a'),['a','b','c']);assert.deepEqual(group('d'),['d']);assert.deepEqual(group('e'),['e']);
 assert.equal(find('a')._canvasX,find('c')._canvasX);assert.ok(find('d')._canvasX>find('a')._canvasX+11.9);
 assert.ok(labels.includes('3'));assert.equal(labels.includes('2'),false);
 assert.ok(iconStrokes.some(stroke=>stroke.d===run("ICON_PATHS['eye'][0]")&&stroke.color==='#fff'),'the first event of a group supplies the icon, drawn in white');assert.ok(iconStrokes.every(stroke=>Math.abs(stroke.width-4.5)<1e-7),'strokes stay near 1.5 px after scaling');
 const opened=[];context.navigateToEvent=(name,time)=>opened.push([name,time]);
 const target=find('c');click(target._canvasX/canvas.width,target._canvasY);
 assert.deepEqual(opened.at(-1),[a.camera_name,a.start_time]);
 hover(target);assert.equal(body.children.length,1);assert.ok(body.textContent.includes('3 events close together'));
 listeners.mouseleave();assert.equal(body.children.length,0);
 const lone=find('e');click(lone._canvasX/canvas.width,lone._canvasY);assert.deepEqual(opened.at(-1),[e.camera_name,e.start_time]);
}
rect.width=0;const count=seeks.length;click(0.5);assert.equal(seeks.length,count);
const page=fs.readFileSync('web/templates/index.html','utf8'),scripts=[...page.matchAll(/<script src="([^"]+)"><\/script>/g)].map(match=>match[1]);
assert.equal(scripts.filter(src=>src==='/static/js/timeline-geometry.js').length,1);assert.ok(scripts.indexOf('/static/js/timeline-geometry.js')<scripts.indexOf('/static/js/playback-state.js'));
{
 // Theme: with no computed style the dark literals are drawn; with a computed style the variables are drawn.
 const css=fs.readFileSync('web/static/style.css','utf8'),flat=s=>String(s).replace(/\s+/g,'').toLowerCase();
 const darkValue=name=>{const found=new RegExp('(^|[\\s;{])'+name+':\\s*([^;]+);').exec(css);assert.ok(found,name+' is defined in style.css');return found[2];};
 const names={bg:'--tl-bg',tickMajor:'--tl-tick-major',tickMinor:'--tl-tick-minor',label:'--tl-label',playhead:'--tl-playhead',accent:'--accent',accentLine:'--accent-shadow',danger:'--danger',onFill:'--on-fill'};
 const fallback=run('timelineTheme()');
 for(const [key,name] of Object.entries(names)) assert.equal(flat(fallback[key]),flat(darkValue(name)),key+' fallback equals the dark value of '+name);
 const light={'--tl-bg':'#ffffff','--tl-tick-major':'#7a818a','--tl-tick-minor':'#d0d5db','--tl-label':'#545c65','--tl-playhead':'#14181c','--accent':'#256b29','--accent-shadow':'rgba(37,107,41,0.3)','--danger':'#bd2222','--on-fill':'#ffffff'};
 context.document.documentElement={};context.getComputedStyle=()=>({getPropertyValue:name=>' '+(light[name]||'')+' '});
 run(`currentDate=new Date(2026,10,10);timelineZoomLevel=1;timelineOffset=0;timelineSegments=[];`);
 const view=run('timelineViewport()'),msPerPx=(view.dayEnd-view.dayStart)/canvas.width,base=view.dayStart+10*3600000;
 const pair=[0,3].map(px=>({label:'Custom',camera_name:'c',start_time:new Date(base+px*msPerPx).toISOString(),duration_seconds:5}));
 run(`timelineEvents=${JSON.stringify(pair)};currentTimePosition=${base};`);
 const draw=()=>{fills.length=0;textColors.length=0;markerFills.length=0;lines.length=0;iconStrokes.length=0;context.renderTimeline();};
 draw();
 assert.equal(fills[0],'#ffffff','background reads --tl-bg');
 for(const color of ['#7a818a','#d0d5db','#14181c','rgba(37,107,41,0.3)']) assert.ok(lines.some(line=>line.color===color),'a line is drawn in '+color);
 assert.equal(lines.some(line=>line.color==='#fff'),false,'no dark literal is left in light');
 assert.ok(textColors.includes('#545c65'),'tick labels read --tl-label');assert.ok(textColors.includes('#ffffff'),'the badge count reads --on-fill');
 assert.ok(markerFills.includes('#256b29'),'the marker reads --accent');assert.ok(markerFills.includes('#bd2222'),'the badge reads --danger');
 assert.ok(iconStrokes.length>0&&iconStrokes.every(stroke=>stroke.color==='#fff'),'icons stay white in light');
 assert.equal(typeof docListeners.themechange,'function','themechange is listened for');
 light['--tl-bg']='#fafafa';fills.length=0;docListeners.themechange();assert.equal(fills[0],'#fafafa','themechange redraws the timeline');
 assert.equal(typeof mediaListeners.change,'function','a change of the system setting is listened for');
 light['--tl-bg']='#f0f0f0';fills.length=0;mediaListeners.change();assert.equal(fills[0],'#f0f0f0','a change of the system setting redraws the timeline');
 delete context.getComputedStyle;delete context.document.documentElement;draw();assert.equal(fills[0],'#1a1a1a','dark literals return when there is no computed style');
}
console.log('Real-script timeline canvas regressions passed in '+process.env.TZ);
