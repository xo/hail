# D26. A word in the tree holds its text, and expansion reads its parts

Status: Decided. Amends D5.

The maintainer decided on 2026-11-28 that a word in the tree holds its text
and its span, as brush-parser holds it, and not a list of parts. When the
interpreter expands the word, it reads the parts with `syntax.ParseWord`. Each
part has its offsets in the word and its raw text, so expansion still knows
which bytes came from a quote.

This changes the paragraph of D5 on words. D5 said that a word in the tree is
a list of parts. The rest of D5 holds.

## Why

bash reports a fault in a word, such as a bad `${...}`, only when the command
runs. A script that never runs the command never sees the error. Parts that
the parser reads find the fault too early. Parts that expansion reads find it
when bash does, with no extra code.

The port of W4 also matches brush-parser exactly, tree for tree, and a tree
with the same words keeps that check simple. The test that compares with
brush-parser covers the words through `ParseWord`, on 8,870 words.

## What follows

- W7 reads the parts of each word when it expands it. A cache of the parts
  for each word is a choice of W17, when speed is measured.
- The coloring of the editor uses transit, and does not depend on this.
