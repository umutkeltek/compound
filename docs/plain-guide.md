# Compound in plain words

This page is for people who use an AI assistant for office work: letters, reports, tables, plans.
You do not type any commands yourself. You say what you want, and your assistant does the rest.

## What it does for you

When you close a chat, the assistant forgets it. Compound keeps a short note for each folder you work
in: what you decided and what is still left to do. Your assistant is asked to write that note before
a piece of work ends. The next time you open your assistant in the same folder, it starts with the
note, so you do not explain the same things again.

## What you need

- A Mac with an Apple chip (M1 or newer) and macOS 15 or newer, or a Linux computer with an Intel or
  AMD 64-bit processor. Windows is not supported yet.
- An assistant that can open files on your computer and run commands there: Claude Code, Codex,
  OpenCode or oh-my-pi. A chat in a web browser cannot do this.

Claude Code also comes inside the Claude desktop app, in its **Code** tab
([Claude's guide](https://code.claude.com/docs/en/desktop-quickstart.md)). Claude's documentation
says Claude Code calls the same outside programs at the same moments in the desktop app as in a
terminal (the text window where programmers type commands)
([details](https://code.claude.com/docs/en/hooks.md)). Compound has not been tried in
the desktop app yet.

## How to add it

Open your assistant in any folder and paste this sentence:

> Install Compound for me: run "curl -fsSL https://raw.githubusercontent.com/umutkeltek/compound/main/scripts/get.sh | sh" and then tell me in plain words what it changed.

If your assistant asks for permission to run the command, say yes. The install downloads Compound,
checks that the download is genuine, and installs nothing if that check fails. Then it connects
Compound to each assistant it finds on your computer. Start a new chat afterwards: Compound helps
from the next chat on.

## Things to say to your assistant

- **"What did we decide last time, and what is left?"** Your assistant reads you the note for this
  folder.
- **"Save a note for next time: we decided ..., and ... is still left to do."** The next chat in this
  folder starts with that note. Your assistant is also asked to save one by itself when a piece of
  work ends.
- **"What are my rules? Change the second one to ..."** Compound keeps one short list of your rules
  for assistants: what they may do alone, what waits for your yes, and how they should write to you.
  Your assistant reads the list to you and makes the change you ask for.

Compound also comes with eight short working methods for assistants: plain answers, what may
interrupt you, a second check by an assistant from another company, a spending limit, and more.
Say **"Add Compound's working methods for me"**, and your assistant can use them from the next chat on.

## Where your data is

Everything Compound keeps is in one folder on your computer, named `.compound`, in your home folder.
Its name starts with a dot, so it is hidden; on a Mac, Finder shows it when you press Command, Shift
and the full stop together. Compound has no account and needs no internet connection to do its
work; only the install downloads something. Your assistant still sends your chats to the company
that runs it, as it did before. The install also adds a few lines to your assistant's settings file,
so that your assistant calls Compound when a chat starts and ends and each time it takes a step.

## How to turn it off

Say **"Turn off Compound."** Your assistant removes Compound's lines from its settings and leaves your
other settings as they were. Your notes stay in the `.compound` folder. To turn it on again, say
**"Connect Compound again."**

To remove Compound completely, turn it off first. Then ask your assistant to delete the `.compound`
folder and the program file, `.local/bin/compound`, in your home folder. This deletes the notes too.

If you do work in a terminal, the full guide is [Getting started](getting-started.md).
