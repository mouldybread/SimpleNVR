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

A typical lead-in is about 25 to 30 s, and `partial` is the normal status. The ring is made of 5 s segments that are indexed when they finish, so the segment still being written when the trigger arrives is not part of the window. `full` happens only when a trigger lands just after a segment closes. In a test with an idle test-pattern camera, two events declared 24.5 s and 25.4 s of the 30 s requested, both `partial`.

## Limits

- **Declared, not measured.** Segment times come from segment file names and the segmenter's CSV, as elsewhere in event evidence. They are not checked against media timestamps, so `declared_seconds` is what the buffer index claims, not a verified duration of video.
- After a process start or a segmenter interruption the ring is empty or has a gap, so the status is `none` or `partial` until 30 s of segments exist; the shortfall is reported, not hidden.
- The window is relative to the event's `start_time`, but segments are selected relative to when the trigger is processed. A trigger whose `start_time` is well in the past or future reports less or no lead-in.
- The recovery manifest, coverage assessment and concat plan are unchanged.
