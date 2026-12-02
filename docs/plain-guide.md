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
- **Cost.** Compound is free and open source. Your assistant needs its own plan: Claude Code needs
  a paid Claude plan ([Claude's guide](https://code.claude.com/docs/en/desktop-quickstart.md)).

Compound has been tested with Claude Code and Codex started from a terminal (the text window where
programmers type commands), not yet in the Claude desktop app. Claude's documentation says the Code
tab calls outside programs at the same moments ([details](https://code.claude.com/docs/en/hooks.md)).

## What it does for you

When you close a chat, the assistant forgets it. With Compound, each new chat starts with a short
text: your list of rules, and the newest note saved for the folder you work in, when there is room.
A note says what you decided and what is still left to do. The assistant saves one when you ask;
it is also asked to save one when a piece of work ends. Do not count on a note being there: ask.

Your rules list starts with examples: what may be done without asking, what must wait for your yes,
how to write to you. The assistant reads it at the start of each chat. It is an instruction, not a
lock: what really waits for your yes is set by your assistant's own permission questions.

## What Compound records

While it is connected, Compound keeps a record of each step your assistant takes: the time, the
folder, the kind of step, the names of the files it opens or writes, and the exact request, such as
a command's text or **the full text the assistant writes into a file**. It does not copy what a file
says when the assistant only reads it, what a command prints, or the assistant's answers to you. The
chat stays where your assistant keeps it; Compound notes only where that is. If you write
confidential letters, their text can be in this record until you delete it (see the end).

## What installing changes

- It downloads Compound from the project page and checks that it is genuine; if not, it stops.
- It puts one program file on your computer and makes a hidden folder, `.compound`, in your home
  folder, where your notes, rules and records stay. Compound works without the internet and has no
  account to send them to. Your assistant still sends your chats to its company, as before.
- It connects **every** supported assistant it finds on this computer, not only the one you use: a
  few lines in the settings of Claude Code and Codex, a small file for OpenCode or oh-my-pi.
- Nothing runs in the background. Compound runs only when a connected assistant calls it.

## How to install

1. In the Claude desktop app, click **Code**. Under the box where you type, choose **Local**, click
   the folder button beside it, choose **Open folder…** and pick a folder you work in. Another
   assistant: open it in a folder you work in.
2. Paste this sentence and send it:

> Before you install anything, read the install script at https://raw.githubusercontent.com/umutkeltek/compound/main/scripts/get.sh (project page: https://github.com/umutkeltek/compound) without running it. Tell me in plain words what it downloads, what it adds or changes on this computer, which assistants it connects, and how I can turn it off again. Then ask me whether to run it.

3. Compare the answer with the list above. If you do not want Compound, stop: nothing has changed.
4. To install, send: **"Yes, install it."** The assistant runs the install and tells you which
   assistants it connected.
5. Start a new chat in the same folder and ask: **"Did Compound give you a starting text in this
   chat?"** If the answer is no, turn Compound off (below).

## Things to say to your assistant

- **"Is there a saved note for this folder? Run compound handoff show and read it to me."**
- **"Save a note for next time: we decided ..., and ... is still left to do."**
- **"Ask me the questions that set my rules."** Each answer is saved on your yes. **"Show my rules."**

Compound also has eight working methods for Claude Code: short written instructions, for example on
plain writing, when to interrupt you, and keeping a budget record before anyone pays (with a small
program that only keeps that record). None of them sends anything or spends money by itself. Say
**"Add Compound's working methods for me."** They apply from the next chat on.

## How to turn it off

Paste this sentence. It turns Compound off for every connected assistant at once:

> Turn off Compound for every assistant: run "compound hook uninstall" with nothing after it, then run "compound init --check" and tell me what it says.

Each assistant should then be listed as "not wired", the program's word for not connected. Your
other settings, notes and rules stay as they were. To connect again, say **"Run compound init."**

To remove Compound completely: if you added the working methods, first say **"Run compound skills
remove working-methods."** Then turn Compound off as above. Then ask your assistant to delete the
program file `.local/bin/compound` and the `.compound` folder in your home folder, unless someone
set up other places for you. Deleting the folder deletes your notes, rules and records. A few empty
files stay next to the assistants' settings; they do nothing. None of this touches what your
assistant's company keeps. If you work in a terminal, read [Getting started](getting-started.md).
