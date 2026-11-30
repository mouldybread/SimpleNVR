# Repeated triggers: follow-on clips (#15)

A capture's length is fixed when FFmpeg starts and never changes. A repeat trigger does not lengthen a clip; it can add one more clip of the same length after the open one.

## Rules

- A capture is **open** from admission until its capture finishes (or the job is released).
- A trigger while a capture is open is always logged as its own event entry. It never takes a slot.
  - If no follow-on is pending it queues exactly one, with the **same duration as the open clip** (not the repeat's own duration). The trigger response has `"follow_on":"pending"` and `recording_queued:false`.
  - If one is already pending the trigger is logged only (`"follow_on":"dropped"`).
- When the open capture finishes successfully the pending request is promoted: it reserves the second slot and pins the prebuffer **at that moment**, so its 30 s pre-roll covers the join with about 30 s of overlap. The job starts now (not at the repeat's time) and uses the repeat's event ID.
- The promoted job is the new open capture, so a long alarm produces back-to-back clips.
- If the open capture fails, is canceled, or the recorder stops, the pending request is dropped (and logged). Nothing pending survives a restart. If no slot is free at promotion it is dropped too.
- After the capture finishes (during assembly) a trigger is a normal admission again.

## Behaviour change

This applies to every trigger path, including `POST /api/events/trigger`. Previously a second trigger during a clip could take the second slot and record its own overlapping clip with its own duration (or get 429). Now it is logged and can queue one follow-on of the open clip's duration. A trigger that arrives after the capture ends but while the clip is still assembling is admitted normally, and still gets 429 if both slots are busy.

## Limits

- Follow-on timeline entries carry no `lead_in` (their job is created after the entry).
- Whether the segmenter keeps buffering during capture (so the late pin sees footage up to the first clip's end) is covered by fixture tests only; a real camera run is still needed.
