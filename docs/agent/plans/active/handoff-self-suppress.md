# Handoff self-suppression (owner directive 2026-12-10)

## Directive
When a handoff fires, a person who is an assignee of BOTH the source
(completed) task and the receiving task does not need to be told. Suppress
the handoff notification for that person only.

## Scope
- Handoff signals only: the forum-post mention for the handoff, the
  immediate DM, and the morning-digest fallback listing.
- Other signals (WFA / Retake / Done / comment mentions) are unchanged.
- Per-person suppression: other receiving assignees are still notified.
- Full overlap (every receiving assignee is also a source assignee): no
  notification is sent, and the event must NOT surface later as an
  unanswered/fallback handoff in the morning digest. Record the event in a
  terminal/suppressed state so the audit trail shows the handoff happened
  and was intentionally not notified.
- Partial overlap: the event's expected responders are the notified
  recipients only (an OK/reply is not awaited from suppressed persons).

## Notes
- Recipient computation lives in src/forum/handoff_watcher.go (event
  creation; assigneeIDs(receiver)) and src/handoff_notify.go
  (handoffRecipients / sendImmediateHandoffs); forum mentions flow through
  src/forum/recipients.go / planner. The implementer chooses the layer
  where BOTH the forum mention and the DM are covered exactly once.
- Assignee identity is the Kitsu person ID, consistent on both tasks.

## Verification
- New tests: mixed overlap (only non-overlapping recipients notified),
  full overlap (no send, no digest fallback entry, event recorded
  suppressed), no overlap (unchanged behavior incl. fallback rules).
- Existing handoff tests keep passing; go vet clean.

## Review notes (accepted)
- A new episode (including a suppressed one) supersedes the receiver's
  earlier pending/notified episodes via RecordHandoffEventForEpisode —
  accepted as the existing supersede semantics (2026-12-10 review).
- The fired/suppressed counters are log-only; NoTarget counts as fired —
  accepted as-is.
