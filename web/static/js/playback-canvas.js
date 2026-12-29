function timelineViewport() {
  const bounds = timelineWindowForDay(localDateKey(currentDate));
  const viewport = TimelineGeometry.view(Date.parse(bounds.start_time),Date.parse(bounds.end_time),timelineZoomLevel,timelineOffset);
  timelineOffset = viewport.offsetHours;
  return viewport;
}
function timelinePointer(canvas,event) {
  const rect=canvas.getBoundingClientRect();
  if (!(rect.width>0) || !(rect.height>0)) return null;
  return {fraction:Math.max(0,Math.min(1,(event.clientX-rect.left)/rect.width)),x:(event.clientX-rect.left)*canvas.width/rect.width,y:(event.clientY-rect.top)*canvas.height/rect.height};
}
const EVENT_CLUSTER_PX=12;
// Events in the viewport, grouped by horizontal distance from the first event of each group.
// Each event keeps its own position fields and a reference to its group (sorted by time).
function timelineEventClusters(events,viewport,width) {
  const visible=[];
  events.forEach(event=>{
    delete event._canvasX;delete event._canvasY;delete event._cluster;
    const time=Date.parse(event.start_time);
    if (!Number.isFinite(time) || time<viewport.start || time>=viewport.end) return;
    visible.push({event,time,x:TimelineGeometry.fractionAt(time,viewport)*width});
  });
  visible.sort((a,b)=>a.time-b.time);
  const clusters=[];
  visible.forEach(item=>{
    const last=clusters.length?clusters[clusters.length-1]:null;
    if (last && item.x-last.x<EVENT_CLUSTER_PX) last.events.push(item.event);
    else clusters.push({x:item.x,events:[item.event]});
  });
  return clusters;
}
// Recording chunks are cut by separate FFmpeg runs, so consecutive chunks of one camera meet, overlap by
// up to a second (stamped names have second precision) or leave a gap of about one keyframe interval
// (issue 54). The timeline draws chunks that are at most this far apart as one block. Only drawing
// changes: timelineSegments, playback and exports still see the real boundaries.
const TIMELINE_JOIN_GAP_MS=5000;
// Merges the segments of one camera into {start,end} spans in milliseconds. Segments that are not
// valid, or have no length, are dropped; the input is not changed.
function joinTimelineSegments(segments,maxGap=TIMELINE_JOIN_GAP_MS) {
  const spans=segments.map(segment=>({start:Date.parse(segment.start_time),end:Date.parse(segment.end_time)}))
    .filter(span=>Number.isFinite(span.start) && Number.isFinite(span.end) && span.end>span.start)
    .sort((a,b)=>a.start-b.start);
  const joined=[];
  spans.forEach(span=>{
    const last=joined.length?joined[joined.length-1]:null;
    if (last && span.start-last.end<=maxGap) last.end=Math.max(last.end,span.end);
    else joined.push({start:span.start,end:span.end});
  });
  return joined;
}
// Canvas drawing cannot read CSS variables, so timeline icons are always white. They use the same path data as the page icons, scaled from the 24 by 24 grid to the size given.
function drawTimelineIcon(ctx,name,x,y,size) {
  if (!iconKnown(name) || typeof Path2D!=='function') return;
  const scale=size/24;
  ctx.save();ctx.translate(x-size/2,y-size/2);ctx.scale(scale,scale);
  ctx.strokeStyle='#fff';ctx.lineWidth=1.5/scale;ctx.lineCap='round';ctx.lineJoin='round';
  ICON_PATHS[name].forEach(d=>ctx.stroke(new Path2D(d)));
  ctx.restore();
}
// Canvas drawing cannot use CSS variables directly, so the timeline reads them from the root element. The
// fallback is the dark set. It is used when the page has no computed style (the test fake) or a variable is empty.
const TIMELINE_THEME_FALLBACK={bg:'#1a1a1a',tickMajor:'#555',tickMinor:'#333',label:'#888',playhead:'#fff',accent:'#4CAF50',accentLine:'rgba(76, 175, 80, 0.3)',danger:'#f44336',onFill:'#fff',warning:'#ffb300'};
const TIMELINE_THEME_VARIABLES={bg:'--tl-bg',tickMajor:'--tl-tick-major',tickMinor:'--tl-tick-minor',label:'--tl-label',playhead:'--tl-playhead',accent:'--accent',accentLine:'--accent-shadow',danger:'--danger',onFill:'--on-fill',warning:'--warn-text'};
function timelineTheme() {
  const theme={...TIMELINE_THEME_FALLBACK};
  if (typeof getComputedStyle!=='function' || typeof document!=='object' || !document || !document.documentElement) return theme;
  let style=null; try {style=getComputedStyle(document.documentElement);} catch (_) {return theme;}
  if (!style || typeof style.getPropertyValue!=='function') return theme;
  Object.keys(TIMELINE_THEME_VARIABLES).forEach(key=>{const value=String(style.getPropertyValue(TIMELINE_THEME_VARIABLES[key])||'').trim();if (value) theme[key]=value;});
  return theme;
}
function redrawTimelineTheme() {
  if (typeof document!=='object' || !document || typeof document.getElementById!=='function' || !document.getElementById('timeline-canvas')) return;
  try {renderTimeline();} catch (error) {console.error('Timeline redraw after a theme change failed:',error);}
}
// The theme switch fires themechange on the document; a change of the system setting reaches the media query.
function setupTimelineTheme() {
  if (typeof document==='object' && document && typeof document.addEventListener==='function') document.addEventListener('themechange',redrawTimelineTheme);
  if (typeof window==='object' && window && typeof window.matchMedia==='function') {
    const query=window.matchMedia('(prefers-color-scheme: light)');
    if (query && typeof query.addEventListener==='function') query.addEventListener('change',redrawTimelineTheme);
  }
}
setupTimelineTheme();
function renderTimeline() {
  const canvas=document.getElementById('timeline-canvas'); if (!canvas) return;
  const ctx=canvas.getContext('2d'),width=canvas.width=canvas.offsetWidth,height=canvas.height=85,viewport=timelineViewport();
  const theme=timelineTheme();ctx.fillStyle=theme.bg; ctx.fillRect(0,0,width,height); ctx.lineWidth=1;
  ctx.font='10px monospace'; ctx.textAlign='left'; ctx.textBaseline='alphabetic';
  const steps=viewport.visibleHours>=12?[2,1]:viewport.visibleHours>=4?[1,0.5]:viewport.visibleHours>=2?[0.5,1/6]:viewport.visibleHours>=1?[1/6,1/60]:[1/12,1/60];
  function ticks(step,major) {
    const stepMs=step*3600000; let previousLabelRight=-Infinity;
    for (let index=Math.ceil((viewport.start-viewport.dayStart)/stepMs);;index++) {
      const time=viewport.dayStart+index*stepMs; if (time>viewport.end) break;
      const x=TimelineGeometry.fractionAt(time,viewport)*width;
      ctx.strokeStyle=major?theme.tickMajor:theme.tickMinor;ctx.beginPath();ctx.moveTo(x,major?0:height-10);ctx.lineTo(x,height);ctx.stroke();
      if (major) {
        const label=TimelineGeometry.label(time),labelWidth=ctx.measureText(label).width;
        if (x+2>=previousLabelRight+6 && x+2+labelWidth<=width) {ctx.fillStyle=theme.label;ctx.fillText(label,x+2,12);previousLabelRight=x+2+labelWidth;}
      }
    }
  }
  ticks(steps[1],false);ticks(steps[0],true);
  timelineEventClusters(timelineEvents,viewport,width).forEach(cluster=>{
    const x=cluster.x,y=23,first=cluster.events[0],count=cluster.events.length;
    ctx.strokeStyle=theme.accentLine;ctx.lineWidth=1;ctx.beginPath();ctx.moveTo(x,30);ctx.lineTo(x,height);ctx.stroke();
    ctx.fillStyle=theme.accent;ctx.beginPath();ctx.arc(x,y,6,0,Math.PI*2);ctx.fill();
    drawTimelineIcon(ctx,eventIconName(first.label),x,y,8);ctx.textAlign='center';ctx.textBaseline='middle';
    if (count>1) {
      ctx.fillStyle=theme.danger;ctx.beginPath();ctx.arc(x+7,y-7,6,0,Math.PI*2);ctx.fill();
      ctx.font='bold 9px Arial';ctx.fillStyle=theme.onFill;ctx.fillText(count>99?'99+':String(count),x+7,y-7);
    }
    cluster.events.forEach(event=>{event._canvasX=x;event._canvasY=y;event._radius=6;event._cluster=cluster.events;});
  });
  const cameras=[...new Set(timelineSegments.map(segment=>segment.camera_id))],blockHeight=(height-32)/Math.max(cameras.length,1);
  cameras.forEach((id,index)=>joinTimelineSegments(timelineSegments.filter(segment=>segment.camera_id===id)).forEach(joined=>{
    const span=TimelineGeometry.clip(joined.start,joined.end,viewport);if (!span) return;
    ctx.fillStyle=cameraColorMap[id] || '#888';ctx.fillRect(span.left*width,32+index*blockHeight,(span.right-span.left)*width,blockHeight-2);
  }));
  // The part of an open block that cannot be played yet (playback-open-recording.js) is amber: at least 3 px wide, with a
  // gap of the background colour either side so it shows on a whole day and against camera colours that are amber too.
  if (typeof openRecUnplayableSpans==='function') openRecUnplayableSpans().forEach(span=>{
    const index=cameras.indexOf(span.camera_id),clip=TimelineGeometry.clip(span.start,span.end,viewport);if (index<0 || !clip) return;
    const spanWidth=Math.max(3,(clip.right-clip.left)*width),left=Math.max(0,clip.right*width-spanWidth),top=32+index*blockHeight;
    ctx.fillStyle=theme.bg;ctx.fillRect(left-1,top,spanWidth+2,blockHeight-2);
    ctx.fillStyle=theme.warning;ctx.fillRect(left,top,spanWidth,blockHeight-2);
  });
  const dragged=timelineScrubTime!==null,playhead=dragged?timelineScrubTime:currentTimePosition;
  if (Number.isFinite(playhead) && playhead>=viewport.start && playhead<viewport.end) {
    const x=TimelineGeometry.fractionAt(playhead,viewport)*width;
    ctx.strokeStyle=theme.playhead;ctx.lineWidth=2;ctx.beginPath();ctx.moveTo(x,0);ctx.lineTo(x,height);ctx.stroke();ctx.lineWidth=1;
    // The grip shows that the line can be moved.
    ctx.fillStyle=theme.playhead;ctx.beginPath();ctx.moveTo(x-6,0);ctx.lineTo(x+6,0);ctx.lineTo(x,8);ctx.fill();
    if (dragged) drawPlayheadTime(ctx,playhead,x,width,height,theme);
  }
  // Keep the export range bar aligned with the timeline after zoom, pan or day changes.
  if (typeof renderExportRangeOverlay==='function') renderExportRangeOverlay();
  if (typeof updateTimelineScroll==='function') updateTimelineScroll(viewport);
}
// The time next to the playhead while it is dragged, on the side where it fits.
function drawPlayheadTime(ctx,time,x,width,height,theme) {
  const date=new Date(time),pad=value=>String(value).padStart(2,'0'),text=`${pad(date.getHours())}:${pad(date.getMinutes())}:${pad(date.getSeconds())}`;
  ctx.font='bold 13px monospace';ctx.textAlign='left';ctx.textBaseline='middle';
  const box=ctx.measureText(text).width+12,left=x+6+box<=width?x+6:x-6-box,top=height-26;
  ctx.fillStyle=theme.playhead;ctx.fillRect(left,top,box,20);
  ctx.fillStyle=theme.bg;ctx.fillText(text,left+6,top+11);
}
function setupTimelineZoom() {
  const canvas=document.getElementById('timeline-canvas');if (!canvas) return;
  canvas.addEventListener('wheel',e=>{
    e.preventDefault();const pointer=timelinePointer(canvas,e);if (!pointer) return;
    // Sideways, or with Shift, the wheel scrolls. Browsers differ in which of the two values Shift changes.
    if (e.shiftKey || Math.abs(e.deltaX)>Math.abs(e.deltaY)) {panTimeline(Math.sign(e.deltaX || e.deltaY)*timelineViewport().visibleHours/10);return;}
    if (e.deltaY) zoomTimeline(timelineZoomLevel*(e.deltaY>0?0.8:1.25),pointer.fraction);
  },{passive:false});
}
function timelineEventAt(pointer) {return timelineEvents.find(event=>Number.isFinite(event._canvasX) && Number.isFinite(event._canvasY) && Math.hypot(pointer.x-event._canvasX,pointer.y-event._canvasY)<=event._radius+5);}
function setupTimelineControls() {
  const canvas=document.getElementById('timeline-canvas');if (!canvas) return;
  canvas.addEventListener('click',e=>{
    if (typeof timelineClickIgnored!=='undefined' && timelineClickIgnored) {timelineClickIgnored=false;return;}
    const pointer=timelinePointer(canvas,e);if (!pointer) return;const event=timelineEventAt(pointer);
    if (event) {
      // A marker that stands for several events opens the earliest one.
      const target=Array.isArray(event._cluster) && event._cluster.length?event._cluster[0]:event;
      navigateToEvent(target.camera_name,target.start_time);return;
    }
    const viewport=timelineViewport(),when=new Date(Math.min(viewport.dayEnd-1,TimelineGeometry.timeAt(pointer.fraction,viewport)));
    // The amber part of an open block cannot be played yet; a click there does nothing.
    if (typeof openRecUnplayableAt==='function' && openRecUnplayableAt(when)) return;
    seekToTime(when);
  });
  canvas.addEventListener('mousemove',e=>{
    if (timelineScrubTime!==null) return;
    const pointer=timelinePointer(canvas,e),event=pointer && timelineEventAt(pointer);
    canvas.style.cursor=event?'pointer':'default';if (event) showEventTooltip(event,e.clientX,e.clientY);else hideEventTooltip();
  });
  canvas.addEventListener('mouseleave',hideEventTooltip);
}
function appendEventTooltipDetails(parent,event) {
  parent.appendChild(eventIconLine('div',eventIconName(event.label),event.label ?? '','font-weight:bold;color:#4CAF50;margin-bottom:4px;'));
  const details=document.createElement('div'); details.style.cssText='font-size:11px;color:#ccc;';
  details.appendChild(eventIconLine('div','video',`${event.camera_name ?? ''}`));
  details.appendChild(eventIconLine('div','clock',`${eventTriggerTimeText(event.start_time)}`));
  details.appendChild(eventIconLine('div','timer',`${event.duration_seconds || event.duration || 0}s`));
  details.appendChild(eventTextElement('div',eventLeadInText(event)));
  parent.appendChild(details);
}
// Where a tooltip of this size goes for a pointer at (x,y): below and right of the pointer when it
// fits, above or left of it when it would leave the viewport, and never outside a margin of 8 px.
function eventTooltipPosition(x,y,width,height,viewWidth,viewHeight) {
  const margin=8,gap=10,shownHeight=Math.min(height,viewHeight-2*margin);
  let left=x+gap,top=y+gap;
  if (left+width>viewWidth-margin) left=x-gap-width;
  if (top+shownHeight>viewHeight-margin) top=y-gap-shownHeight;
  left=Math.max(margin,Math.min(left,viewWidth-margin-width));
  top=Math.max(margin,Math.min(top,viewHeight-margin-shownHeight));
  return {left,top,maxHeight:viewHeight-2*margin};
}
function eventTooltipViewport() {
  const view=typeof window==='object' && window?window:{};
  const root=typeof document==='object' && document && document.documentElement?document.documentElement:{};
  return {width:view.innerWidth||root.clientWidth||0,height:view.innerHeight||root.clientHeight||0};
}
// The reminder what a click does is help; it goes when help is turned off in Settings.
function eventClickHint() { return typeof hintsEnabled!=='function' || hintsEnabled(); }
// Measures the tooltip at the top left corner, where it has the most room, then moves it. Without a
// measurable size or viewport it stays where it was first put.
function placeEventTooltip(tooltip,x,y) {
  if (typeof tooltip.getBoundingClientRect!=='function') return;
  const view=eventTooltipViewport(); if (!(view.width>0) || !(view.height>0)) return;
  tooltip.style.left='0px'; tooltip.style.top='0px';
  const rect=tooltip.getBoundingClientRect();
  if (!rect || !(rect.width>0) || !(rect.height>0)) {tooltip.style.left=(x+10)+'px'; tooltip.style.top=(y+10)+'px'; return;}
  const place=eventTooltipPosition(x,y,rect.width,rect.height,view.width,view.height);
  tooltip.style.left=place.left+'px'; tooltip.style.top=place.top+'px';
}
function showEventTooltip(event,x,y) {
  hideEventTooltip(); const tooltip=document.createElement('div'); tooltip.id='event-tooltip';
  tooltip.style.cssText='position:fixed;background:rgba(0,0,0,0.9);color:#fff;padding:8px 12px;border-radius:6px;font-size:12px;z-index:10000;pointer-events:none;max-width:320px;max-height:calc(100vh - 16px);overflow:hidden;box-shadow:0 2px 8px rgba(0,0,0,0.3);';
  tooltip.style.left=(x+10)+'px'; tooltip.style.top=(y+10)+'px';
  const group=Array.isArray(event._cluster) && event._cluster.length>1?event._cluster:null;
  if (!group) {
    appendEventTooltipDetails(tooltip,event);
    if (eventClickHint()) tooltip.appendChild(eventTextElement('div','Click to view recording','font-size:10px;color:#888;margin-top:4px;font-style:italic;'));
  } else {
    tooltip.appendChild(eventTextElement('div',`${group.length} events close together`,'font-weight:bold;color:#4CAF50;margin-bottom:6px;'));
    group.slice(0,5).forEach(member=>{const item=document.createElement('div');item.style.cssText='margin-bottom:6px;';appendEventTooltipDetails(item,member);tooltip.appendChild(item);});
    if (group.length>5) tooltip.appendChild(eventTextElement('div',`+${group.length-5} more`,'font-size:11px;color:#ccc;'));
    if (eventClickHint()) tooltip.appendChild(eventTextElement('div','Click to view the earliest recording','font-size:10px;color:#888;margin-top:4px;font-style:italic;'));
  }
  document.body.appendChild(tooltip); eventTooltip=tooltip;
  placeEventTooltip(tooltip,x,y);
}
function hideEventTooltip() { if (eventTooltip) { eventTooltip.remove(); eventTooltip=null; } }
