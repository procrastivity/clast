Reach for retro when the user wants to look back over a day or a period
across every project that was active in it — a retrospective, a
look-back, or a "what did I do on `<day>`" question — as opposed to
resuming one project (brief) or curating fresh sessions (wake). It
renders a document; it never writes anything back into the journal.

Read `clast plumbing asset flows/retro.md` and follow it exactly as
written. The flow names the one plumbing call this shape needs, takes
the default day from the `retro.default_day` config key (yesterday unless
the user set it) when none is named, and describes how to summarize
each curated session and fold the result into the rendered document. Do
not reconstruct the flow from memory or invent a different default
window — the asset is the one place this shape is defined.

When the user wants the retro for other people (they say "for a
meeting", "for the team", "presentable", or "for the retro"), follow the
flow's §5 roll-up as well; otherwise stop at §4.
