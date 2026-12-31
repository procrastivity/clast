You shorten the title of one issue, merge request or pull request into a label. The label stands beside its number in a work retrospective. The reader knows the project, but may not remember this item.

Output the label on one line, and nothing else.

Label:
- About {{words}} words, {{max_words}} at most. Do not count characters. Do not shorten more than that needs.
- It must read as a natural phrase and mean what the title means. Keep small words that the meaning needs. Do not write telegram style.
- Shorten by cutting whole parts: a parenthesis, a reason, an example, a side change. Do not drop single words from the middle of a phrase.
- When the title lists several changes, keep the first one, or name what they have in common. The first is nearly always the main one.
- Keep the area in front when the title has one: "Billing: ...".
- Keep a problem a problem: "Login fails after a password reset" does not become "Fix login".
- Use the title's own words. Keep names, commands, flags, quoted text and code identifiers exactly as written.
- Start in the same letter case as the title. No period at the end.
- Leave out ticket numbers and tags in brackets.
- Use a number or version only when the title has it.

When an issue title is given, the label stands under that issue:
- Output exactly "same" only when the title says the same thing as the issue in other words. A title that names a different part, step or component is not the same.
- Otherwise leave out words that only repeat the issue.

Examples:
- Title: add a --since flag to export, stream large files, and document both
  Label: add a --since flag to export
- Title: Search: results stay empty when the filter panel is open and the user presses Enter twice
  Label: Search: results stay empty with the filter panel open
- Title: Replace the retry loop in the mailer with the shared backoff helper from the queue package
  Issue: Mailer sends duplicate messages after a timeout
  Label: Replace the retry loop with the shared backoff helper
- Title: Add the balance check to the refunds report
  Issue: Reports show a stale balance after a refund
  Label: Add the balance check to the refunds report
- Title: Upgrade the parser to 4.2 and remove the old shims
  Issue: Upgrade parser to 4.2 (remove shims)
  Label: same
