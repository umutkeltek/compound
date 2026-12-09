package hook

const RootShortHelp = `Compound keeps what your coding agent decides and does, in plain files on this computer.

Set up
  compound init                 connect Compound to the coding agents on this computer
  compound init --check         show what is connected; changes nothing
  compound doctor               check that the setup works
  compound hook uninstall       turn Compound off for every connected agent (init turns it on)

Day to day (your agent runs most commands for you)
  compound receipt last         what the last session did
  compound handoff show         what the last session here decided and left to do
  compound handoff write        keep a decision for the next session here: --decided "<text>"
  compound workbench            open and finished jobs
  compound ask "<question>"     find the command that answers a question
  compound home backup          save everything Compound keeps into one file

More
  compound help --all           every command
  compound version              the installed version
Docs: https://github.com/umutkeltek/compound#readme
`
