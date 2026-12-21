# Compound in plain words

This page is for people who use an AI assistant for office work: letters, reports, tables, plans.
Read the first part before you install anything. It tells you whether Compound can work for you.

## Can you use it?

- **Your computer.** A Mac with an Apple chip and macOS 15 or newer: open the Apple menu and choose
  About This Mac; it must name an Apple chip (for example Apple M1) and macOS 15 or a higher number.
  Or a Linux computer with an Intel or AMD 64-bit processor. Windows is not supported yet.
- **Your assistant.** One that works in a folder on your computer and can run commands there:
  Claude Code, Codex, OpenCode or oh-my-pi. In the Claude desktop app, Claude Code is the **Code**
  tab. The ordinary chat where you write letters cannot do this, in the app or in a web browser.
- **Cost.** Compound is free; the assistant needs its own plan (Claude Code needs a paid Claude
  plan, says [Claude's guide](https://code.claude.com/docs/en/desktop-quickstart.md)). Compound adds
  a short text at the start of each chat, which counts as a small part of what that plan allows.
- **Your login.** If someone else uses the same login on this computer, they can open the files that
  hold your notes, rules and records. Then do not use Compound there.

Compound has been tested with Claude Code and Codex started from a terminal (the text window where
programmers type commands), not yet in the Claude desktop app. Claude's documentation says the Code
tab calls outside programs at the same moments ([details](https://code.claude.com/docs/en/hooks.md)).

## What it does for you

When you close a chat, the assistant forgets it. With Compound, each new chat starts with a short
text: your list of rules, and the newest note saved for the folder you work in, when there is room.
A note says what you decided and what is still left to do. The assistant saves one when you ask;
it is also asked to save one when a piece of work ends. Do not count on a note being there: ask.

Your rules list starts with one paragraph: unless you wrote otherwise, ask for your yes before
spending money, sending or publishing in your name, deleting or overwriting files that were already
there, or doing anything that cannot be undone. The rest is empty for you to fill. The assistant
reads the list at the start of each chat. It is an instruction, not a lock: what really waits for
your yes is set by your assistant's own permission questions.

## What Compound records

Compound writes down each step your assistant takes: the time, the kind of step, the folder, the
names of the files it opens or changes (in any folder), the words it searches for, the web
addresses it opens, and the beginning of each command, up to the first quoted text. With a new
install, Compound does not copy what your letters and documents say, what a command prints, or the
assistant's answers. But a file name, a search or a command can itself contain a name or a few
words. It deletes these step records after 30 days, when it records a new step. Its own small
log of chats can hold folder and file names, never document text, and stays until you delete
Compound's folder. If Compound was first installed by an older version, it keeps each step's
whole text until you say **"Run compound records light."**

## What installing changes

- It downloads Compound from the project page and checks its signature; if that fails, it stops.
- It puts one program file on your computer and makes a hidden folder, `.compound`, in your home
  folder, for your notes, rules and records. Compound sends nothing anywhere. The assistant reads
  your rules and notes into the chat, and the chat goes to the assistant's company, as before.
- It connects **every** supported assistant it finds on this computer, not only the one you use: a
  few lines in the settings of Claude Code and Codex, a small file for OpenCode or oh-my-pi.
- Nothing runs all the time. While your assistant works, Compound may start a short job that updates
  its own files and then ends. You set nothing up in a terminal.

## How to install

1. Make a new, empty folder for this first try, not a folder with clients' or private files, and
   open your assistant there. In the Claude desktop app: click **Code**; under the box where you
   type, choose **Local**, click the folder button beside it, choose **Open folder…** and pick it.
2. Paste this sentence and send it:

> Before you install anything, download the install script from https://raw.githubusercontent.com/umutkeltek/compound/main/scripts/get.sh (project page: https://github.com/umutkeltek/compound) into a file without running it, and read that file. Tell me where you saved that file and, in plain words, what it downloads, what it adds or changes on this computer, which assistants it connects, and how I can turn it off again. Then ask me whether to run that same file.

3. Compare the answer with "What installing changes" above. If you do not want Compound, stop here:
   only the downloaded script file is new; delete it where the assistant said it saved it.
4. To install, send: **"Yes, run the copy you just read."** It downloads Compound, checks it, and
   names the assistants it connected.
5. Check it yourself. Send: **"Save a note with compound handoff write: my test phrase is green
   teapot."** Start a new chat in the same folder and ask: **"Quote the note Compound gave you at
   the start of this chat, without running anything."** If the words do not match, do not rely on
   the notes.

## Things to say to your assistant

- **"Run compound handoff show and read me the note for this folder."**
- **"Save a note with compound handoff write: we decided ..., and ... is still left to do."**
- **"Run compound rules questions and ask me the five questions for my rules."**
- **"Add to my rules with compound rules add: ... Show me the line and wait for my yes."** Your
  rules are read into every chat, so put no names of other people and no secrets in them.
- **"Run compound rules show and read me my rules."**
- **"Run compound records show and tell me what Compound keeps."**
- **"Run compound home where and tell me where Compound's folder is."**

Compound also has nine working methods for Claude Code: short written instructions, for example on
plain writing, how much checking a task deserves, when to interrupt you, and keeping a budget record before anyone pays (with a small
program that only keeps that record). None of them sends anything or spends money by itself. Say
**"Run compound skills install working-methods."** They apply from the next chat on.

## How to turn it off

If you only want Compound to stop, turn it off and delete nothing. Paste this sentence:

> Turn off Compound for every assistant: run "compound hook uninstall" with nothing after it, then run "compound init --check" and tell me what it says.

Each assistant should then be listed as "not wired", the program's word for not connected. Your
other settings, notes and rules stay. To connect again, say **"Run compound init."**

To remove Compound for good, turn it off first, then paste:

> Show me exactly which files and folders you would delete to remove Compound: the program file, Compound's folder as "compound home where" names it, the install script file you downloaded first, and the working methods if I added them ("compound skills remove working-methods"). Say what I would lose with each. Delete nothing until I say yes.

Deleting Compound's folder deletes your notes, rules and records for every folder. A few empty files
stay next to the assistants' settings; they do nothing. None of this changes what your assistant's
company keeps. If you work in a terminal, read [Getting started](getting-started.md).
