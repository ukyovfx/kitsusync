# Plan: notification accuracy bundle (UX sweep bundle 1)

Approved by the owner 2026-12-10 (UX sweep final.md, bundle 1). Base:
master d04df78 (production 1.5.1). Branch: fix/notify-accuracy-bundle.
The handoff self-suppression branch may merge first; rebase before ship.

## Items (all from the 2026-12-10 UX sweep, lens A; evidence in
## ~/workspace/research_notes/kitsusync-ux-sweep-20261210/lens-a-notify.md)

### N1 (A1) WFA self-notification
When a task goes WFA, the reviewer targets must exclude the task's own
assignees (the people who did and submitted the work). Applies to the
forum signal recipients and to the morning digest's WFA section. If no
reviewer remains, the signal is recorded without mentions (no admin
fallback substitution for the excluded person). Other signals unchanged.

### N2 (A2) WFA + comment double mention
When a status change to WFA and a comment mentioning a reviewer land in
the same detection window, the reviewer is mentioned twice (the C-7
dedup covers Retake/Done only). Extend the dedup so the comment signal
does not re-mention people the WFA signal in the same window mentions.

### N3 (A4) Flap suppression must actually suppress
recordFlap writes a suppressed decision but queueStatusSignal still
sends. Make a flap verdict skip the send (the decision record stays).
The 30s-window not_trigger / round_trip behavior stays as is.

### N4 (A6) Same-day handoff in the morning digest
Handoff digest items lack the same-day exclusion WFA/Retake have: a
handoff notified at 08:50 reappears in the 09:00 digest. Exclude
handoffs detected today from that morning's digest ONLY when they were
already delivered immediately (`State == model.HandoffEventNotified`);
unanswered ones appear from the next morning on. Pending and other
not-yet-delivered events (notably fallback handoffs, for which the
morning digest IS the primary delivery channel) are still listed on
the same day.

### N5 (A3) Handoff bypasses the 30s aggregation window
Status signals wait ForumMentionWindow (30s) so a quick undo cancels
them; handoffs fire immediately, so an undone DONE still delivers the
handoff. Give PlanHandoff the same NotBefore delay, and cancel the
queued handoff at send time if the source task is no longer in a
done-nature status (mirror the executor's round_trip cancellation).
If the executor cannot re-check for handoffs with the data it has,
implement the delay plus watcher-side cancellation on status revert and
report which route was taken.

## Pass criteria
- One regression test per item, in the package that owns the behavior.
- Focused tests for the touched packages pass; go vet clean; gofmt
  clean on touched files. Full suite is CI's job.
- No behavior change outside these five items.

## Review notes
- **N3 redesign (X1)**: Dropping all signals after `recordFlap` triggered made the flap verdict sticky and swallowed the final legitimate WFA, while `ForumFlapWarned` skipped repeat decision records. Redesigned `applyStatusChange` / `recordFlap` so every flapping transition writes a `suppressed` (`flap_detected`) decision record (`status.flap` once per episode, `status.flap.suppressed` on repeats) and trigger-role transitions still flow through the 30s coalesce window (`CoalesceForumPostMessage` + executor re-checks), so intermediate transitions coalesce/cancel and the final settled status still produces one signal; normal behavior resumes after `ForumFlapPeriod`.
- **Accepted limitations**:
  - Role-target reviewers are not self-excluded in WFA signals/digests (only user targets are self-excluded).
  - The admin fallback for handoffs is not self-excluded by design.
  - The N2 dedup can drop a comment mention in the rare case where the paired WFA row is later cancelled by a round trip inside the same 30s window (accepted: double mentions were the owner's stated pain).
