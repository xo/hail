# D15. rline measures a prompt without the bytes in brackets

Status: Decided.

The maintainer decided on 2026-11-28 that rline learns the marks `\[` and
`\]` of bash. hail expands `PS1` and gives rline the whole prompt, with an
empty marker. rline measures the width of the prompt without the bytes
between the marks.

The change is made in rline, and not in hail, so that other programs can use
it. A session in the rline repository makes it.
