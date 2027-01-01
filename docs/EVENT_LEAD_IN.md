# Event lead-in: requested versus declared (#15)

The pre-recording window is the fixed 30 s prebuffer ring (`bufferDuration`); it is not configurable. Each event that starts a capture records how much of that window was actually available when the trigger was processed.

## Field

Events that queued a capture carry an optional `lead_in` object in `cameras.json`, in the `POST /api/events/trigger` response and in `GET /api/events/list`:

| Field | Meaning |
|---|---|
| `requested_seconds` | The window requested: 30 s ending at the event's trigger time (`start_time`) |
| `declared_seconds` | Union of the pinned prebuffer segments' declared time ranges inside that window |
| `status` | `full` (at most 1 s of the window uncovered), `partial`, or `none` |
| `basis` | Always `declared_segment_times` |

Events logged without a capture (camera not recording in event mode) have no `lead_in`. Files written before this field existed load unchanged.

## What to expect

A typical declared lead-in is about 25 to 30 s, and `partial` is the normal status. The ring is made of segments of about 5 s that are indexed when they finish, so the segment still being written when the trigger arrives is not counted. `full` happens only when a trigger lands just after a segment closes. In a test with an idle test-pattern camera, two events declared 24.5 s and 25.4 s of the 30 s requested, both `partial`.

## The join between prebuffer and capture

The segment that was still being written at the trigger is added to the clip after the capture ends, so the clip usually has more footage before the trigger than `lead_in` declares. The capture's first video frames are looked up in that segment by content, and the segment is cut exactly there. The clip then has no gap and no repeated footage at the join.

- A short event can be published up to 15 s later than before, because its clip waits for that segment to close. If many short events follow each other, the wait ends early so that the next event is never refused because of it.
- Stopping the recorder during that wait ends it. The clip is then published from what there is, see [interrupted events](#interrupted-events).
- Segments that closed up to 45 s after the trigger stay in the prebuffer until the event's clip is assembled.
- If the frames are not found, or are found more than once (a completely still, synthetic picture), the clip is assembled without that segment and can skip a few seconds at the join, as in earlier versions. The log then has a line that starts with `Event clip for camera`.
- An event shorter than the camera's keyframe interval can end before its capture gets any video. Its clip is then made only of prebuffer segments, up to the first one that closes after the event, so the footage of the event is in it. The clip runs on to that keyframe and is published after it, at most 45 s after the trigger. If no such segment arrives (the camera disconnected, the recorder stopped, or a newer event needs the place and has the same footage in its own prebuffer), the clip holds the segments there are and the working files are kept.

## Interrupted events

If the camera drops or the recorder stops during a capture, the event is published as a partial clip (`_partial` in its name). The clip has the prebuffer, the capture up to the interruption if FFmpeg could close it, and otherwise the prebuffer segments that closed up to 45 s after the trigger. If those segments cover the whole event, the clip is a normal one. The times in the name of a partial clip follow the footage in it, not the requested duration. The event's working files are kept until the camera's retention or the disk limit deletes them.

- If the camera ends the stream cleanly, FFmpeg can finish without an error. The clip then has a normal name, but its duration follows the assembled video, not the request.
- The marker and requested interval still use the event's occurrence time. The clip starts at the first pinned segment's declared start, or at event creation if there is no prebuffer. Its end is that start plus the measured assembled video duration, rounded up to a whole second. This counts overlapping footage only once at a matched join. A late report can therefore have a marker outside the clip. The name does not certify uninterrupted wall-clock coverage.
- At assembly the recorder checkpoints the ordered join, including cuts and segments-only selections. Restart can also read a legacy concat list. It checks cut instructions against the pinned video and capture before replaying them, retains ambiguous evidence, and publishes recovered footage as partial. Unmeasured assembly files are not startup publication candidates.
- Recovery has two exclusive working slots per event. If a restart is interrupted, the next attempt can use the other slot without overwriting the first. If both are occupied, automatic assembly stops for inspection. These files and the original inputs remain subject to normal retention. An older checkpoint without a saved join or concat list cannot establish where an overlap was cut.
- A stopping recorder spends at most 15 s on this. What it cannot finish is published after the next start.
- After a crash, a power loss or a killed container, the event is published once, about 30 s after the next start. A capture that FFmpeg could not close is unreadable, so this clip usually ends at the trigger.
- A pending follow-on clip is dropped when the capture before it is interrupted.

## Limits

- **Declared, not measured.** Segment times come from segment file names and the segmenter's CSV, as elsewhere in event evidence. They are not checked against media timestamps, so `declared_seconds` is what the buffer index claims, not a verified duration of video.
- After a process start or a segmenter interruption the ring is empty or has a gap, so the status is `none` or `partial` until 30 s of segments exist; the shortfall is reported, not hidden.
- The window is relative to the event's `start_time`, but segments are selected relative to when the trigger is processed. A trigger whose `start_time` is well in the past or future reports less or no lead-in.
- `lead_in` is reported when the trigger is accepted and is not updated afterwards. The recovery manifest and the coverage assessment do list the added segments.
