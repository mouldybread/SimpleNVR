// Moving around in the timeline: the scroll bar and zoom buttons below it, and dragging the playhead.
// The scroll bar covers the selected day. While the playhead is dragged only its line and time move; playback
// goes there when it is released. Escape puts it back.
const TIMELINE_GRAB_PX=8,TIMELINE_GRAB_TOUCH_PX=18,TIMELINE_EDGE_PX=24;
let timelineClickIgnored=false;

function panTimeline(hours) {
  const before=timelineOffset;timelineOffset+=hours;
  timelineViewport(); // keeps the offset inside the day
  if (timelineOffset!==before) renderTimeline();
}
function zoomTimeline(zoom,fraction) {
  const next=Math.max(1,Math.min(TimelineGeometry.MAX_ZOOM,zoom));if (next===timelineZoomLevel) return;
  const viewport=TimelineGeometry.zoomAt(timelineViewport(),fraction,next);
  timelineZoomLevel=next;timelineOffset=viewport.offsetHours;renderTimeline();
}
// The buttons zoom around the playhead while it is in view, otherwise around the middle.
function zoomTimelineStep(factor) {
  const fraction=Number.isFinite(currentTimePosition)?TimelineGeometry.fractionAt(currentTimePosition,timelineViewport()):-1;
  zoomTimeline(timelineZoomLevel*factor,fraction>=0 && fraction<=1?fraction:0.5);
}
// Called by renderTimeline, so it follows every zoom, pan and day change.
function updateTimelineScroll(viewport) {
  const bar=document.getElementById('timeline-scroll'),thumb=document.getElementById('timeline-scroll-thumb');if (!bar || !thumb) return;
  const share=viewport.visibleHours/viewport.hours,room=viewport.hours-viewport.visibleHours,whole=room<=0;
  // A thumb below its smallest width would stand beyond the end, so its position is a share of the free room.
  const width=Math.max(share*100,4);
  thumb.style.width=width+'%';thumb.style.left=(whole?0:viewport.offsetHours/room*(100-width))+'%';
  bar.setAttribute('aria-disabled',String(whole));bar.setAttribute('aria-valuenow',String(whole?0:Math.round(viewport.offsetHours/room*100)));
  bar.setAttribute('aria-valuetext',TimelineGeometry.label(viewport.start)+' to '+TimelineGeometry.label(viewport.end));
  const zoomOut=document.getElementById('timeline-zoom-out'),zoomIn=document.getElementById('timeline-zoom-in');
  if (zoomOut) zoomOut.disabled=timelineZoomLevel<=1;
  if (zoomIn) zoomIn.disabled=timelineZoomLevel>=TimelineGeometry.MAX_ZOOM;
}
function setupTimelineScroll() {
  const bar=document.getElementById('timeline-scroll'),thumb=document.getElementById('timeline-scroll-thumb');if (!bar || !thumb) return;
  let grab=null;
  bar.addEventListener('pointerdown',e=>{
    if (e.button) return;
    const viewport=timelineViewport(),room=viewport.hours-viewport.visibleHours;if (room<=0) return;
    e.preventDefault();bar.focus?.({preventScroll:true});
    const at=thumb.getBoundingClientRect();
    // Outside the thumb: the middle of the thumb comes to the pointer, and the drag goes on from there.
    if (e.clientX<at.left || e.clientX>at.right) {
      const track=bar.getBoundingClientRect(),free=track.width-at.width;
      if (free>0) {timelineOffset=(e.clientX-track.left-at.width/2)/free*room;renderTimeline();}
    }
    grab={x:e.clientX,offset:timelineOffset};bar.setPointerCapture?.(e.pointerId);
  });
  bar.addEventListener('pointermove',e=>{
    if (!grab) return;
    const viewport=timelineViewport(),free=bar.getBoundingClientRect().width-thumb.getBoundingClientRect().width;if (!(free>0)) return;
    timelineOffset=grab.offset+(e.clientX-grab.x)/free*(viewport.hours-viewport.visibleHours);renderTimeline();
  });
  const stop=()=>{grab=null;};
  bar.addEventListener('pointerup',stop);bar.addEventListener('pointercancel',stop);
  bar.addEventListener('keydown',e=>{
    const page=timelineViewport().visibleHours,move={ArrowLeft:-page/10,ArrowRight:page/10,PageUp:-page,PageDown:page,Home:-48,End:48}[e.key];
    if (move===undefined) return;
    e.preventDefault();e.stopPropagation();panTimeline(move);
  });
}
function setupPlayheadDrag() {
  const canvas=document.getElementById('timeline-canvas');if (!canvas) return;
  let drag=null;
  const near=(clientX,reach)=>{
    if (!Number.isFinite(currentTimePosition)) return false;
    const rect=canvas.getBoundingClientRect(),fraction=TimelineGeometry.fractionAt(currentTimePosition,timelineViewport());
    return rect.width>0 && fraction>=0 && fraction<=1 && Math.abs(rect.left+fraction*rect.width-clientX)<=reach;
  };
  const place=()=>{
    const rect=canvas.getBoundingClientRect(),viewport=timelineViewport();if (!(rect.width>0)) return;
    timelineScrubTime=Math.min(viewport.dayEnd-1,TimelineGeometry.timeAt((drag.x-drag.grip-rect.left)/rect.width,viewport));renderTimeline();
  };
  // Held at an edge of a zoomed timeline, the view moves on; faster the further out the pointer is.
  const follow=()=>{
    if (!drag) return;
    const rect=canvas.getBoundingClientRect(),left=rect.left+TIMELINE_EDGE_PX-drag.x,right=drag.x-(rect.right-TIMELINE_EDGE_PX);
    const over=left>0?-left:right>0?right:0;
    if (drag.moved && over) {panTimeline(Math.max(-2,Math.min(2,over/TIMELINE_EDGE_PX))*timelineViewport().visibleHours/120);place();}
    drag.frame=requestAnimationFrame(follow);
  };
  const finish=commit=>{
    if (!drag) return;
    const {moved,frame,id}=drag,time=timelineScrubTime;
    drag=null;timelineScrubTime=null;cancelAnimationFrame(frame);
    try {canvas.releasePointerCapture?.(id);} catch (_) {}
    if (!moved) return;
    // The browser sends a click after the release, also when Escape ended the drag before it. The next press clears this.
    timelineClickIgnored=true;
    const when=new Date(time);
    if (commit && !(typeof openRecUnplayableAt==='function' && openRecUnplayableAt(when))) seekToTime(when);
    renderTimeline();
  };
  canvas.addEventListener('pointerdown',e=>{
    timelineClickIgnored=false;
    const pointer=timelinePointer(canvas,e);
    if (e.button || drag || !pointer || timelineEventAt(pointer) || !near(e.clientX,e.pointerType==='touch'?TIMELINE_GRAB_TOUCH_PX:TIMELINE_GRAB_PX)) return;
    e.preventDefault();hideEventTooltip();
    const rect=canvas.getBoundingClientRect(),line=rect.left+TimelineGeometry.fractionAt(currentTimePosition,timelineViewport())*rect.width;
    drag={id:e.pointerId,start:e.clientX,x:e.clientX,grip:e.clientX-line,moved:false,frame:0};
    try {canvas.setPointerCapture?.(e.pointerId);} catch (_) {}
    drag.frame=requestAnimationFrame(follow);
  });
  canvas.addEventListener('pointermove',e=>{
    if (!drag || e.pointerId!==drag.id) return;
    drag.x=e.clientX;
    if (!drag.moved && Math.abs(drag.x-drag.start)<3) return;
    drag.moved=true;place();
  });
  canvas.addEventListener('pointerup',e=>{if (drag && e.pointerId===drag.id) finish(true);});
  canvas.addEventListener('pointercancel',()=>finish(false));
  document.addEventListener('keydown',e=>{if (e.key==='Escape' && drag) {e.preventDefault();e.stopImmediatePropagation();finish(false);}},true);
  // After the handler of the event markers, which sets the cursor as well.
  canvas.addEventListener('mousemove',e=>{
    const pointer=timelinePointer(canvas,e);
    if (drag || (pointer && !timelineEventAt(pointer) && near(e.clientX,TIMELINE_GRAB_PX))) canvas.style.cursor='ew-resize';
  });
}
function setupTimelineNavigation() { setupTimelineScroll(); setupPlayheadDrag(); }
