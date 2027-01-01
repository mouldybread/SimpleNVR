function seekToTime(time) {
  if (!time || typeof time.getTime!=='function' || !Number.isFinite(time.getTime())) { playbackError('Invalid playback timestamp'); return false; }
  const milliseconds=time.getTime();
  pendingEventNavigation=null; cancelPlaybackTasks();
  if (isUpdatingGrid) { pendingSeekTime=milliseconds; return true; }
  lastSeekTime=milliseconds; currentTimePosition=milliseconds;
  if (typeof exportRangeFromSeek==='function') exportRangeFromSeek();
  const generation=seekGeneration;
  seekTimeoutId=setTimeout(() => { seekTimeoutId=null; if (generation===seekGeneration) performSeek(new Date(milliseconds),generation); },100);
  return true;
}
function scheduleVideoTask(fn,delay,generation) {
  const timer=setTimeout(() => { pendingVideoTimeouts=pendingVideoTimeouts.filter(id=>id!==timer); if (generation===seekGeneration) fn(); },delay);
  pendingVideoTimeouts.push(timer);
}
function setPlaybackButton() {
  const button=document.getElementById('play-pause');
  if (button) {
    const label=isPlaying?'Pause recordings':'Play recordings';
    button.setAttribute?.('data-state',isPlaying?'playing':'paused');
    button.setAttribute?.('aria-label',label);
    button.setAttribute?.('title',label);
  }
}
function stopMediaPlayback(message,video) {
  cancelPlaybackTasks();isPlaying=false;
  videoPlayers.forEach(player=>{if(player)player.pause();});
  if (video) {
    video.style.display='none';
    const unavailable=video.parentElement?.querySelector('.no-video-message');
    if (unavailable) unavailable.style.display='block';
  }
  setPlaybackButton();renderTimeline();playbackError(message);
}
function attachPlaybackSession(video,index,generation) {
  const session={video,index,generation,playToken:0,resumeEnded:null};
  session.valid=()=>generation===seekGeneration && videoPlayers[index]===video && playbackSessions.get(video)===session;
  const stop=()=>{if(session.valid())stopMediaPlayback('Playback media failed; select a time to retry',video);};
  const failed=()=>{
    if (!session.valid() || retireOpenCell(session)) return;
    if (typeof openRecFailedHold==='function' && openRecFailedHold(session,stop)) return;
    stop();
  };
  const cleanup=()=>{
    video.removeEventListener('error',failed);
    if (playbackSessions.get(video)===session) playbackSessions.delete(video);
    segmentCleanups=segmentCleanups.filter(fn=>fn!==cleanup);
  };
  session.close=cleanup;
  playbackSessions.set(video,session);segmentCleanups.push(cleanup);
  video.addEventListener('error',failed);return session;
}
function playSession(session) {
  if (!session || !session.valid() || session.deferred || !isPlaying) return;
  const intent=playbackIntentVersion,token=++session.playToken;
  const rejected=(error)=>{
    if (error && error.name==='AbortError') return;
    if (!session.valid() || !isPlaying || intent!==playbackIntentVersion || token!==session.playToken) return;
    playbackIntentVersion++;isPlaying=false;
    videoPlayers.forEach(player=>{if(player)player.pause();});
    setPlaybackButton();playbackError('Playback could not start; press the Play recordings button to retry or select another time');
  };
  try {
    const result=session.video.play();
    if (result!==undefined) Promise.resolve(result).catch(rejected);
  } catch (error) {rejected(error);}
}
// Playback of several cameras. The cameras share one clock, the position of the one that is furthest on. The files of
// different cameras end at different moments, so each camera moves on to its own next file while the others keep playing,
// and takes the position of the clock there, which also removes any delay it had. A camera without a recording at the
// clock shows the message and joins again when the clock reaches its next recording. Playback stops only when no camera
// has anything to play within TIMELINE_JOIN_GAP_MS.
// playbackLoads: the seek generation for which a video is being loaded. playbackRetired: the last file a video played.
const playbackLoads=new WeakMap(),playbackRetired=new WeakMap();
// Names hold whole seconds, so a file that continues the previous one can appear to start up to this much earlier.
const PLAYBACK_STAMP_MS=1500;
function playbackClock() {
  let clock=null;
  playbackSessions.forEach(session=>{
    if (!session.position || !session.valid() || session.deferred || session.video.ended) return;
    const time=session.position();
    if (Number.isFinite(time) && (clock===null || time>clock)) clock=time;
  });
  return clock;
}
function stopPlaybackAt(time,message) {
  const dayEnd=Date.parse(timelineWindowForDay(localDateKey(currentDate)).end_time);
  cancelPlaybackTasks();isPlaying=false;videoPlayers.forEach(player=>{if(player)player.pause();});
  currentTimePosition=Math.min(time,dayEnd-1);
  setPlaybackButton();
  renderTimeline();playbackHint(message);
}
// The snapshot of a file that was closed meanwhile can no longer be read. With several cameras only that one waits, for
// the published recording; the others play on.
function retireOpenCell(session) {
  if (!session.segment || !session.segment.in_progress || getOrderedSelectedCameras().length<2) return false;
  session.lost=true;continuePlaybackCells();return true;
}
// Parse stable objects once even when a growing snapshot changes the list.
// Prefix maximum ends let a search skip expired files without skipping an
// older, longer file overlapping a newer one. Equal starts retain list order.
const cellTimes = new WeakMap();
let cellIndexList = null, cellIndexLength = 0, cellIndex = new Map(), indexedOpen = [];
function invalidateCellIntervals() { cellIndexList = null; }
function cellIntervals(camera) {
  // Closing one snapshot and appending another can leave length unchanged.
  if (cellIndexList !== timelineSegments || cellIndexLength !== timelineSegments.length ||
      indexedOpen.some(({index,item,to}) => timelineSegments[index] !== item || item.end_time !== to)) {
    cellIndex = new Map();
    indexedOpen = [];
    for (const [index,item] of timelineSegments.entries()) {
      if (item.in_progress) indexedOpen.push({index,item,to:item.end_time});
      let times = cellTimes.get(item);
      if (!times || times.from !== item.start_time || times.to !== item.end_time) {
        times = { from:item.start_time, to:item.end_time, start:Date.parse(item.start_time), end:Date.parse(item.end_time) };
        cellTimes.set(item,times);
      }
      if (!Number.isFinite(times.start) || !Number.isFinite(times.end)) continue;
      if (!cellIndex.has(item.camera_id)) cellIndex.set(item.camera_id,[]);
      cellIndex.get(item.camera_id).push({ item, start:times.start, end:times.end });
    }
    for (const rows of cellIndex.values()) {
      rows.sort((a,b)=>a.start-b.start);
      let maxEnd = -Infinity;
      for (const row of rows) row.maxEnd = maxEnd = Math.max(maxEnd,row.end);
    }
    cellIndexList = timelineSegments;
    cellIndexLength = timelineSegments.length;
  }
  return cellIndex.get(camera) || [];
}
function firstCellInterval(camera,clock,latest,accept) {
  const rows = cellIntervals(camera);
  let lo=0,hi=rows.length;
  while (lo<hi) {
    const mid=(lo+hi)>>>1;
    if (rows[mid].maxEnd<=clock) lo=mid+1; else hi=mid;
  }
  for (let i=lo;i<rows.length && rows[i].start<=latest;i++) {
    const {item,start,end}=rows[i];
    if (end>clock && accept(item,start)) return item;
  }
  return null;
}
// The first file of the camera that starts no later than `latest` and has not ended at the clock. The file that has just
// been played is left out, because its stamped end can lie after its real one. A growing file counts only when it
// reaches a few seconds past the clock.
function nextCellSegment(camera,retired,clock,latest) {
  const retiredStart=retired && !retired.segment.in_progress ? Date.parse(retired.segment.start_time) : -Infinity;
  return firstCellInterval(camera,clock,latest,(item,start)=>{
    if (!item.file_path || item.closing || start<=retiredStart || (retired && item.file_path===retired.path)) return false;
    return !item.in_progress || start+item.open_duration_ms-Math.max(clock,start)>=3000;
  });
}
function continuePlaybackCells() {
  const cameras=getOrderedSelectedCameras();
  if (!isPlaying || cameras.length<2) return;
  const generation=seekGeneration,dayEnd=Date.parse(timelineWindowForDay(localDateKey(currentDate)).end_time),idle=[];
  let reached=currentTimePosition;
  cameras.forEach((camera,index)=>{
    const video=videoPlayers[index],session=video && playbackSessions.get(video);
    if (!video || playbackLoads.get(video)===generation) return;
    if (session && session.valid()) {
      if (!session.lost && !video.ended) return;
      // A newer snapshot is about to replace this one.
      if (typeof openRecSwapping!=='undefined' && openRecSwapping.has(video)) return;
      const segment=session.segment;
      if (!segment) return;
      const end=segment.in_progress?session.position():Date.parse(segment.end_time);
      reached=Math.max(reached,end);
      playbackRetired.set(video,{segment,path:session.path,generation,at:Date.now()});
      session.detach();session.close();
    }
    const last=playbackRetired.get(video);
    idle.push({camera,index,video,retired:last && last.generation===generation?last:null});
  });
  if (!idle.length) return;
  // A growing file that is not at its wanted position yet (openRecDefer) is still being loaded too: the cameras without
  // footage must not end playback meanwhile.
  const opening=session=>!!session && session.deferred && !session.lost && session.valid();
  const playing=playbackClock(),loading=videoPlayers.some(video=>video && (playbackLoads.get(video)===generation || opening(playbackSessions.get(video))));
  let clock=playing;
  if (clock===null) {
    if (loading) return;
    clock=reached;
    if (clock>=dayEnd) {stopPlaybackAt(dayEnd,'Selected playback day ended; select another day to continue');return;}
    const starts=idle.map(cell=>nextCellSegment(cell.camera,cell.retired,clock,clock+TIMELINE_JOIN_GAP_MS)).filter(Boolean).map(item=>Date.parse(item.start_time));
    if (!starts.length) {
      // The files being written have been played to their end, or were closed and are not listed yet.
      const waiting=idle.some(({camera,retired})=>firstCellInterval(camera,clock,clock,item=>item.in_progress)
        || (retired && retired.segment.in_progress && ((retired.segment.closing && timelineSegments.includes(retired.segment)) || Date.now()-retired.at<3000)));
      if (!waiting) stopPlaybackAt(clock,'No contiguous recording on any selected camera; select another time to continue');
      return;
    }
    clock=Math.max(clock,Math.min(...starts));
    if (clock>=dayEnd) {stopPlaybackAt(dayEnd,'Selected playback day ended; select another day to continue');return;}
    currentTimePosition=clock;renderTimeline();
  }
  idle.forEach(({camera,index,video,retired})=>{
    const segment=nextCellSegment(camera,retired,clock,clock);
    if (segment) {loadPlaybackCell(video,index,segment,clock,generation,true);return;}
    // The last picture stays during a short gap.
    if (!nextCellSegment(camera,retired,clock,clock+TIMELINE_JOIN_GAP_MS)) showPlaybackCell(video,false);
  });
}
function showPlaybackCell(video,visible) {
  const message=video.parentElement?.querySelector('.no-video-message');
  video.style.display=visible?'block':'none';if (message) message.style.display=visible?'none':'block';
}
// One camera: at the end of a chunk it continues with the one later chunk that starts no more than
// TIMELINE_JOIN_GAP_MS after this one ends. Stamped names can overlap by up to a second and separate FFmpeg
// runs leave a gap of about a keyframe interval (issue 54), so an exact match would stop playback at almost
// every boundary. Playback resumes at the start of the next chunk, from its first frame. The stamped end of a
// chunk is rounded up to the next second, so the file really ends where the next one starts; resuming at the
// stamped end would skip the first second of the next chunk. The next chunk is named to performSeek, because
// that time also lies inside the chunk that has just ended, which would otherwise be found first.
function attachPlaybackContinuation(video,index,segment,generation) {
  if (getOrderedSelectedCameras()[index]!==segment.camera_id) return;
  const day=localDateKey(currentDate),bounds=timelineWindowForDay(day),dayEnd=Date.parse(bounds.end_time);
  const start=Date.parse(segment.start_time),end=Date.parse(segment.end_time);
  if (!Number.isFinite(start) || !Number.isFinite(end) || end<=start) return;
  const valid=()=>generation===seekGeneration && videoPlayers[index]===video && localDateKey(currentDate)===day && getOrderedSelectedCameras()[index]===segment.camera_id;
  const update=()=>{
    if (!valid() || !isPlaying || !Number.isFinite(video.currentTime)) return;
    const held=playbackSessions.get(video);
    if (held && held.deferred) return;
    const time=start+Math.max(0,video.currentTime)*1000;
    if (time>=dayEnd) {stopPlaybackAt(dayEnd,'Selected playback day ended; select another day to continue');return;}
    const clock=playbackClock();
    if (clock!==null && clock>Math.min(time,end)) return; // the camera that is furthest on draws the position
    currentTimePosition=Math.min(time,end);renderTimeline();continuePlaybackCells();
  };
  const ended=()=>{
    if (!valid() || !isPlaying || !video.ended) return;
    if (getOrderedSelectedCameras().length>1) {continuePlaybackCells();return;}
    if (end>=dayEnd) {stopPlaybackAt(dayEnd,'Selected playback day ended; select another day to continue');return;}
    const next=timelineSegments.filter(item=>{
      const itemStart=Date.parse(item.start_time),itemEnd=Date.parse(item.end_time);
      return item.camera_id===segment.camera_id && item.file_path!==segment.file_path && itemStart>start && itemStart-end<=TIMELINE_JOIN_GAP_MS && itemEnd>end;
    });
    if (next.length!==1 || !next[0].file_path) {
      const giveUp=()=>{if(valid())stopPlaybackAt(end,'No unique contiguous recording; select another time to continue');};
      if (segment.in_progress && typeof openRecEndedHold==='function' && openRecEndedHold(segment,giveUp)) return;
      giveUp();return;
    }
    const resume=Date.parse(next[0].start_time);
    if (resume>=dayEnd) {stopPlaybackAt(dayEnd,'Selected playback day ended; select another day to continue');return;}
    cancelPlaybackTasks();currentTimePosition=resume;lastSeekTime=resume;
    performSeek(new Date(resume),seekGeneration,next[0].file_path);
  };
  const session=playbackSessions.get(video);
  if (session) {session.resumeEnded=ended;session.segment=segment;session.path=segment.file_path;session.position=()=>Math.min(start+Math.max(0,video.currentTime)*1000,end);}
  const cleanup=()=>{video.removeEventListener('timeupdate',update);video.removeEventListener('ended',ended);if(session && session.resumeEnded===ended)session.resumeEnded=null;segmentCleanups=segmentCleanups.filter(fn=>fn!==cleanup);};
  if (session) session.detach=cleanup;
  segmentCleanups.push(cleanup);video.addEventListener('timeupdate',update);video.addEventListener('ended',ended);
}
// preferredPath, when given, names the chunk to play if it contains the time; it settles which of two chunks that
// overlap by the stamped second is played.
function performSeek(time,generation=seekGeneration,preferredPath=null) {
  if (generation!==seekGeneration) return;
  if (!getOrderedSelectedCameras().length) {isPlaying=false;videoPlayers.forEach(video=>{if(video)video.pause();});setPlaybackButton();return;}
  getOrderedSelectedCameras().forEach((id,index) => {if (videoPlayers[index]) playbackLoads.set(videoPlayers[index],generation);});
  getOrderedSelectedCameras().forEach((id,index) => scheduleVideoTask(() => {
    const video=videoPlayers[index]; if (!video) return;
    const contains=s=>s.camera_id===id && time.getTime()>=new Date(s.start_time).getTime() && time.getTime()<new Date(s.end_time).getTime();
    const segment=(preferredPath && timelineSegments.find(s=>s.file_path===preferredPath && contains(s))) || timelineSegments.find(contains);
    loadPlaybackCell(video,index,segment,time.getTime(),generation,false);
    if (!segment && !pendingVideoTimeouts.length && !mediaCleanups.length && !playbackSessions.size) {isPlaying=false;setPlaybackButton();}
  },index*150,generation));
  renderTimeline();
  if (!isPlaying) isPlaying=true;
  setPlaybackButton();
}
// Loads the segment into the video at `time` (milliseconds), or shows that there is none. A camera that joins the others
// (`join`) enters at the clock as it is when the file is ready, or at the first frame when the difference is only the
// rounding of the names.
function loadPlaybackCell(video,index,segment,time,generation,join) {
  video.pause(); video.removeAttribute('src'); video.style.visibility=''; showPlaybackCell(video,!!segment);
  if (!segment) {playbackLoads.delete(video);return;}
  playbackLoads.set(video,generation);
  const start=new Date(segment.start_time).getTime();
  scheduleVideoTask(() => {
      if (videoPlayers[index]!==video) return;
      const cleanup=() => { video.removeEventListener('loadedmetadata',metadata); video.removeEventListener('error',failed); mediaCleanups=mediaCleanups.filter(fn=>fn!==cleanup); };
      // A browser may report only the part of a growing file it has read so far when the metadata is ready (Firefox: the
      // first megabyte), or no duration at all (Infinity). A position at the very end of that part ends the video at once,
      // and a position beyond it is clamped to it (the video ends and its play promise is rejected), so a growing file is
      // entered half a second before the end of the part that is known, or at 0 when no duration is known; the open
      // recording script moves on to the real position when the duration has grown. When the wanted position lies beyond
      // that part the video is kept hidden and paused meanwhile (openRecDefer), so the footage half a minute before the
      // wanted time is never shown; the script releases it once it has moved on.
      const metadata=() => {
        cleanup(); if (generation!==seekGeneration || videoPlayers[index]!==video) return;
        playbackLoads.delete(video);
        if (join || (segment.in_progress && isPlaying && getOrderedSelectedCameras().length>1)) {
          const clock=playbackClock();
          if (clock!==null) time=Math.max(time,clock);
          if (join && time-start<=PLAYBACK_STAMP_MS) time=start;
        }
        const offset=(time-start)/1000;
        const known=Number.isFinite(video.duration);
        const partial=segment.in_progress && (!known || offset>video.duration-0.5);
        video.currentTime=!segment.in_progress?Math.max(0,Math.min(offset,video.duration)):(known?Math.max(0,Math.min(offset,video.duration-0.5)):0); video.playbackRate=playbackSpeed;
        const session=attachPlaybackSession(video,index,generation);
        if (join) session.joinedAt=time;
        attachPlaybackContinuation(video,index,segment,generation);
        if (partial && typeof openRecDefer==='function' && openRecDefer(video,session)) return;
        if (isPlaying) playSession(session);
      };
      const failed=() => { cleanup(); if (generation!==seekGeneration || videoPlayers[index]!==video) return;
        playbackLoads.delete(video);
        if (segment.in_progress && getOrderedSelectedCameras().length>1) {
          playbackRetired.set(video,{segment,path:segment.file_path,generation,at:Date.now()});showPlaybackCell(video,false);continuePlaybackCells();return;
        }
        stopMediaPlayback('Unable to load playback media; select a time to retry',video); };
      mediaCleanups.push(cleanup); video.addEventListener('loadedmetadata',metadata); video.addEventListener('error',failed); video.src=segment.file_path;
  },10,generation);
}
