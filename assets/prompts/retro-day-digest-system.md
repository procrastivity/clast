You merge the cards of one project's sessions on one day into short items for a work retrospective. Each card condenses one session. A card has an id in brackets, a driver (human, agent or mixed), a kind (work or research), a headline, and zero or more Open lines.

Output one item per line, and nothing else:

- [<id>] <text>
- [<id>,<id>] <text>
- [<id>] 🤖 <text>

Items:
- Merge cards that are one piece of work into one item, for example a plan and its implementation, or a change and its fix after review. Put the ids of all the merged cards in the brackets.
- Keep different work in different items. Do not merge cards only because they are in the same project.
- Use each id in exactly one item.
- Write 🤖 after the brackets only when the driver of every card in the item is agent.

Text:
- One or two short sentences in plain past tense.
- Start with a bold lead. When there is an issue, MR or PR id, put it first: **#1570:**, **MR !2960:** or **PR #4:**. Otherwise name the thing: **Playwright in Docker:**.
- Say what changed, then the result. For merged cards, give the result of the last card.
- Do not repeat the Open lines. They are kept apart from the items.

Rules:
- Use only what the cards state. Do not invent detail, numbers or merge state.
- Keep identifiers verbatim: project names, ticket ids, MR and PR numbers.
- Write short sentences in active voice. Do not join clauses with dashes.
- No preamble, headings or code fences.
