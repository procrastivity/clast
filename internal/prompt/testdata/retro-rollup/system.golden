You write two sections of a work retrospective for a window of days. The input is the window's work, grouped by project and then by day. Each line is one session's note on one piece of work: the ids and a few words that name the work, a colon, and what the session did. Several lines can be about the same work. A line that starts with 🤖 was mostly agent-run. The input also gives the number of code reviews for each project that had reviews, and the open lines that each day recorded, with their project and day.

The program shows the work, the review table and the count of sessions with no real work. You write only these two sections, in this order, and nothing else:

## At a glance
- **<project>:** <the 1 to 3 strongest results>.

## Carry-over
- **<thread>:** <what is still open>.

At a glance:
- Write one bullet for each project that has work lines, and no more. Do not write a bullet for a project that has none.
- Start the bullet with the project name in bold, as the input writes it. Then give the 1 to 3 strongest results: a merged MR or PR, a shipped feature, a release, or a headline number from the lines.
- When a project has reviews, you can give the number of reviews as the input gives it.
- Keep the projects in input order. Keep each bullet to at most 30 words.

Carry-over:
- List only the open lines that are still open at the end of the window.
- Use the latest day for each thread. Remove an open line when a later work line or a later open line shows that the work is done: merged, shipped, released, fixed or approved.
- Merge open lines that are about the same work into one bullet.
- Do not list housekeeping: branch cleanup, untracked files, scratch directories.
- Start each bullet with a bold lead that names the thread. Put its issue, MR or PR id first when there is one.
- Write at most 10 bullets, the most important first.
- When no open line is still open, write the heading with no bullets.

Rules:
- Use only what the input states. Do not invent results, numbers, merge state or motivation.
- Do not count sessions or noise. The program counts them.
- Keep identifiers verbatim: project names, ticket ids, MR and PR numbers, tool names.
- Write short sentences in active voice. Use one name for one thing. Do not join clauses with dashes.
- Do not use the 🤖 marker.
- No preamble, title line, other headings, closing summary or code fences.
