# Documentation style

Applies to every doc page, man page, CLI help string and generated reference in this repo.

## Rules

1. **Lead with the instruction.** The first thing on a page is the command or the fact. Not what
   the page contains, not why it is organised the way it is, not what you are about to be told.
2. **A sentence, not a paragraph.** If it fits in one sentence, it is one sentence.
3. **No leading statements.** Delete "It is worth noting", "Note that", "Keep in mind",
   "Importantly", "The key thing here is", "This section covers", "As mentioned above".
4. **No slang, no analogies, no euphemism, no bro-talk.** Not "under the hood", "magic", "just
   works", "batteries included", "footgun", "happy path", "blast radius", "rabbit hole". Say what
   happens.
5. **No editorialising.** Do not tell the reader how to feel about a fact ("the important part",
   "this is the good bit", "here is the clever part"). State it; they will judge.
6. **Cut superfluous words.** "in order to" → "to". "is able to" → "can". "at this point in time"
   → "now". "a number of" → a number.
7. **Active voice, present tense.** "The installer writes .env" not "the .env file will be written
   by the installer".
8. **Second person for instructions.** "Run X." Not "one should run X" or "we run X".
9. **Tables over prose** for anything enumerable: variables, flags, statuses, file lists.
10. **Warnings stay.** Terseness is not a licence to drop a fact that prevents damage. Cut the
    framing around a warning, never the warning.

## What is NOT covered by this

Comments in source code. Those explain WHY a decision was made and are read by whoever is about to
undo it — the reasoning is the content. This file is about text a USER reads.

## Test

Read the first two lines of any page. If they do not contain a command, a fact, or a definition,
they are throat-clearing and should be deleted.
