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
  const failed=()=>{if(session.valid())stopMediaPlayback('Playback media failed; select a time to retry',video);};
  const cleanup=()=>{
    video.removeEventListener('error',failed);
    if (playbackSessions.get(video)===session) playbackSessions.delete(video);
    segmentCleanups=segmentCleanups.filter(fn=>fn!==cleanup);
  };
  playbackSessions.set(video,session);segmentCleanups.push(cleanup);
  video.addEventListener('error',failed);return session;
}
function playSession(session) {
  if (!session || !session.valid() || !isPlaying) return;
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
// This first continuation policy deliberately excludes multi-camera playback.
// At the end of a chunk it continues with the one later chunk of the same camera that starts no more than
// TIMELINE_JOIN_GAP_MS after this one ends. Stamped names can overlap by up to a second and separate FFmpeg
// runs leave a gap of about a keyframe interval (issue 54), so an exact match would stop playback at almost
// every boundary. Playback resumes at the start of the next chunk, from its first frame. The stamped end of a
// chunk is rounded up to the next second, so the file really ends where the next one starts; resuming at the
// stamped end would skip the first second of the next chunk. The next chunk is named to performSeek, because
// that time also lies inside the chunk that has just ended, which would otherwise be found first.
function attachSingleCameraContinuation(video,index,segment,generation) {
  const cameras=getOrderedSelectedCameras();
  if (cameras.length!==1 || cameras[0]!==segment.camera_id) return;
  const day=localDateKey(currentDate),bounds=timelineWindowForDay(day),dayEnd=Date.parse(bounds.end_time);
  const start=Date.parse(segment.start_time),end=Date.parse(segment.end_time);
  if (!Number.isFinite(start) || !Number.isFinite(end) || end<=start) return;
  const valid=()=>generation===seekGeneration && videoPlayers[index]===video && localDateKey(currentDate)===day && getOrderedSelectedCameras().length===1 && getOrderedSelectedCameras()[0]===segment.camera_id;
  function stop(time,message) {
    cancelPlaybackTasks();isPlaying=false;videoPlayers.forEach(player=>{if(player)player.pause();});
    currentTimePosition=Math.min(time,dayEnd-1);
    setPlaybackButton();
    renderTimeline();playbackError(message);
  }
  const update=()=>{
    if (!valid() || !isPlaying || !Number.isFinite(video.currentTime)) return;
    const held=playbackSessions.get(video);
    if (held && held.deferred) return;
    const time=start+Math.max(0,video.currentTime)*1000;
    if (time>=dayEnd) {stop(dayEnd,'Selected playback day ended; select another day to continue');return;}
    currentTimePosition=Math.min(time,end);renderTimeline();
  };
  const ended=()=>{
    if (!valid() || !isPlaying || !video.ended) return;
    if (end>=dayEnd) {stop(dayEnd,'Selected playback day ended; select another day to continue');return;}
    const next=timelineSegments.filter(item=>{
      const itemStart=Date.parse(item.start_time),itemEnd=Date.parse(item.end_time);
      return item.camera_id===segment.camera_id && item.file_path!==segment.file_path && itemStart>start && itemStart-end<=TIMELINE_JOIN_GAP_MS && itemEnd>end;
    });
    if (next.length!==1 || !next[0].file_path) {
      const giveUp=()=>{if(valid())stop(end,'No unique contiguous recording; select another time to continue');};
      if (segment.in_progress && typeof openRecEndedHold==='function' && openRecEndedHold(segment,giveUp)) return;
      giveUp();return;
    }
    const resume=Date.parse(next[0].start_time);
    if (resume>=dayEnd) {stop(dayEnd,'Selected playback day ended; select another day to continue');return;}
    cancelPlaybackTasks();currentTimePosition=resume;lastSeekTime=resume;
    performSeek(new Date(resume),seekGeneration,next[0].file_path);
  };
  const session=playbackSessions.get(video);
  if (session) session.resumeEnded=ended;
  const cleanup=()=>{video.removeEventListener('timeupdate',update);video.removeEventListener('ended',ended);if(session && session.resumeEnded===ended)session.resumeEnded=null;segmentCleanups=segmentCleanups.filter(fn=>fn!==cleanup);};
  segmentCleanups.push(cleanup);video.addEventListener('timeupdate',update);video.addEventListener('ended',ended);
}
// preferredPath, when given, names the chunk to play if it contains the time; it settles which of two chunks that
// overlap by the stamped second is played.
function performSeek(time,generation=seekGeneration,preferredPath=null) {
  if (generation!==seekGeneration) return;
  if (!getOrderedSelectedCameras().length) {isPlaying=false;videoPlayers.forEach(video=>{if(video)video.pause();});setPlaybackButton();return;}
  getOrderedSelectedCameras().forEach((id,index) => scheduleVideoTask(() => {
    const video=videoPlayers[index]; if (!video) return;
    const contains=s=>s.camera_id===id && time.getTime()>=new Date(s.start_time).getTime() && time.getTime()<new Date(s.end_time).getTime();
    const segment=(preferredPath && timelineSegments.find(s=>s.file_path===preferredPath && contains(s))) || timelineSegments.find(contains);
    const message=video.parentElement?.querySelector('.no-video-message');
    video.pause(); video.removeAttribute('src'); video.style.visibility=''; video.style.display=segment?'block':'none'; if (message) message.style.display=segment?'none':'block';
    if (!segment) {
      if (!pendingVideoTimeouts.length && !mediaCleanups.length && !playbackSessions.size) {isPlaying=false;setPlaybackButton();}
      return;
    }
    scheduleVideoTask(() => {
      if (videoPlayers[index]!==video) return;
      const offset=(time.getTime()-new Date(segment.start_time).getTime())/1000;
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
        const known=Number.isFinite(video.duration);
        const partial=segment.in_progress && (!known || offset>video.duration-0.5);
        video.currentTime=!segment.in_progress?Math.max(0,Math.min(offset,video.duration)):(known?Math.max(0,Math.min(offset,video.duration-0.5)):0); video.playbackRate=playbackSpeed;
        const session=attachPlaybackSession(video,index,generation);
        attachSingleCameraContinuation(video,index,segment,generation);
        if (partial && typeof openRecDefer==='function' && openRecDefer(video,session)) return;
        if (isPlaying) playSession(session);
      };
      const failed=() => { cleanup(); if (generation!==seekGeneration || videoPlayers[index]!==video) return; stopMediaPlayback('Unable to load playback media; select a time to retry',video); };
      mediaCleanups.push(cleanup); video.addEventListener('loadedmetadata',metadata); video.addEventListener('error',failed); video.src=segment.file_path;
    },10,generation);
  },index*150,generation));
  renderTimeline();
  if (!isPlaying) isPlaying=true;
  setPlaybackButton();
}
