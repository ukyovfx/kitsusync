# Plan: morning digest layout

Owner request 2026-12-11 (screenshot of the digest DM): the WFA section
joins items with commas on one wrapped line and is hard to read. He
asked for clear section separation: a header line, then the items
listed underneath, one per line.

Target shape (labels/counts/links unchanged, only the layout):
  チェック待ち (WFA): 6件
  ・FX sq01 sh005
  ・Rendering sq01 sh001
  ...

  差し戻し (RETAKE): 0件

  素材の受け渡し: 0件

Rules:
- Apply the same structure to all three sections (WFA / Retake /
  handoff), including any overflow line the handoff cap produces.
- A zero-count section stays a single header line.
- Blank line between sections.
- Keep every link, count, cap, heartbeat/empty-day behavior, and the
  handoff reply buttons exactly as they are.
- Locale safety: the layout must work for every UI language the digest
  supports; do not hardcode Japanese punctuation into item lines beyond
  what the current renderer already does.
- Update the tests that assert the digest text; add/adjust one test
  with multiple items per section proving one item per line.
