import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import {spawnSync} from 'node:child_process';
import {fileURLToPath} from 'node:url';

export const internalWords = [/habitat/i, /custody/i, /envelope/i, /ContextPack/, /MISSING/];

const samples = {
  task: 'tidy the project notes', question: 'where were we', 'short-name': 'stranger-check-plain-words',
  'the decision': 'Answer in plain words, the result first', 'what went wrong': 'a test run looked green but had failed',
  'what to do instead': 'read the exit code of the test command itself', 'what was decided': 'keep the notes in one file',
  'what is left': 'add the summary', words: 'notes', number: '3', 'one line': 'Reply in short sentences.',
  'supported-name': 'oh_my_pi',
};

const pathSentence = /Run Compound by its full path, `([^`]+)`; the bare name `compound` (is not on the search path here|runs another copy here)\./;

export function namedCommands(text) {
  return [...text.matchAll(/`([^`\n]+)`/g)].map(m => m[1]).filter(c => /^(\S*\/)?compound\s/.test(c) || /^'[^']*\/compound'\s/.test(c));
}

export function commandWords(command) {
  const filled = command.replace(/<([^<>]+)>/g, (_, key) => samples[key] ?? 'sample');
  const words = [];
  let word = null, quote = '';
  for (const ch of filled) {
    if (quote) {
      if (ch === quote) quote = ''; else word += ch;
    } else if (ch === '"' || ch === "'") {
      quote = ch; word ??= '';
    } else if (/\s/.test(ch)) {
      if (word !== null) words.push(word); word = null;
    } else {
      word = (word ?? '') + ch;
    }
  }
  assert.equal(quote, '', `unbalanced quote in ${command}`);
  if (word !== null) words.push(word);
  return words;
}

const shellQuote = value => /^[A-Za-z0-9_./:=@%+-]+$/.test(value) ? value : `'${value.replaceAll("'", `'\\''`)}'`;

export function asAssistant(command, fullPath, extra = {}) {
  const filled = command.replace(/<([^<>]+)>/g, (match, key, offset) => {
    const value = extra[key] ?? samples[key] ?? 'sample';
    const before = command[offset - 1];
    return before === '"' || before === "'" ? value : shellQuote(value);
  });
  return fullPath ? filled.replace(/^compound(?=\s)/, fullPath) : filled;
}

function strangerRun(binary, root, name, onPath, report) {
  const base = path.join(root, name);
  const userHome = path.join(base, 'home'), bin = path.join(userHome, '.local', 'bin'), project = path.join(base, 'new-project');
  for (const dir of [path.join(userHome, '.claude'), path.join(userHome, '.omp'), bin, project]) fs.mkdirSync(dir, {recursive: true, mode: 0o700});
  const compound = path.join(bin, 'compound');
  fs.copyFileSync(binary, compound);
  fs.chmodSync(compound, 0o755);
  const systemPath = '/usr/bin:/bin:/usr/sbin:/sbin';
  const env = {HOME: userHome, COMPOUND_HOME: path.join(userHome, '.compound'), PATH: onPath ? `${bin}:${systemPath}` : systemPath, TERM: 'xterm', LANG: 'C'};
  const check = (gate, passed, detail = '') => {
    report.checks.push({gate: `${name}: ${gate}`, passed, detail});
    assert(passed, `${name}: ${gate}: ${detail}`);
  };
  const shell = (label, command, input = '') => {
    const result = spawnSync('/bin/sh', ['-c', command], {cwd: project, env, input, encoding: 'utf8', timeout: 120000, maxBuffer: 16 * 1024 * 1024});
    report.commands.push({run: name, name: label, command, exit_code: result.status, stdout_bytes: (result.stdout ?? '').length, stderr: (result.stderr ?? '').slice(0, 400)});
    assert(!result.error, `${name}: ${label}: ${result.error?.message}`);
    return result;
  };
  const mustShell = (label, command, input = '') => {
    const result = shell(label, command, input);
    assert.equal(result.status, 0, `${name}: ${label} exited ${result.status}: ${result.stderr}`);
    return result;
  };
  const settingsFile = path.join(userHome, '.claude', 'settings.json');
  const hookCommand = event => {
    const settings = JSON.parse(fs.readFileSync(settingsFile, 'utf8'));
    const command = settings.hooks?.[event]?.[0]?.hooks?.[0]?.command ?? '';
    check(`hook_from_settings_${event}`, command.includes(' hook '), command || `no ${event} hook in ${settingsFile}`);
    return command;
  };
  const sessionStart = (label, id) => {
    const out = mustShell(label, hookCommand('SessionStart'), JSON.stringify({session_id: id, cwd: project, hook_event_name: 'SessionStart', source: 'startup'}));
    const text = JSON.parse(out.stdout)?.hookSpecificOutput?.additionalContext ?? '';
    report.texts[`${name}: ${label}`] = text;
    return text;
  };
  const fullPathOf = (label, text) => {
    const match = text.match(pathSentence);
    if (onPath) {
      check(`${label}_no_path_sentence`, match === null, match?.[0] ?? '');
      return '';
    }
    check(`${label}_says_how_to_call_compound`, match !== null && text.split('\n').slice(0, 2).some(l => pathSentence.test(l)),
      'without compound on PATH the start text must name the full path near the top');
    mustShell(`${label}: the full path runs`, `${match[1]} help`);
    return match[1];
  };
  const runNamed = (label, text, fullPath) => {
    const named = namedCommands(text);
    check(`${label}_names_commands`, named.length >= 4, named.join(' | '));
    for (const command of named) {
      const typed = asAssistant(command, fullPath, {repository: project});
      const result = shell(`${label} named: ${command}`, typed);
      check(`${label}_named_command_works: ${command}`, result.status === 0 && result.stdout.trim() !== '',
        `typed ${typed}; exit ${result.status}, ${result.stdout.trim().length} bytes of output; ${result.stderr.trim().slice(0, 300)}`);
    }
  };
  const askAndRun = (question, fullPath) => {
    const answer = mustShell(`ask: ${question}`, asAssistant(`compound ask ${shellQuote(question)} --run=false`, fullPath)).stdout;
    const line = answer.match(/^command: (compound .+)$/m)?.[1] ?? '';
    check(`ask_names_a_command: ${question}`, line !== '', answer.slice(0, 300));
    return mustShell(`ask then run: ${question}`, asAssistant(line, fullPath));
  };

  const init = mustShell('init', `${shellQuote(compound)} init`).stdout;
  check('init_connects_claude_and_oh_my_pi', /Claude Code: wired/.test(init) && /oh-my-pi: wired/.test(init), init.slice(0, 400));
  if (!onPath) check('init_path_line_is_plain', init.includes('Your coding agent does not need it'), init.slice(-500));

  const first = sessionStart('first-session-start', `stranger-${name}-first`);
  const fullPath = fullPathOf('minimal', first);
  check('rules_block', first.includes('## Ask me first') && first.includes('## Writing to me') && first.includes('ask for my yes before'),
    'the session start must carry the rules file with its protective paragraph');
  check('keep_for_next_time', ['rules add', 'memory lesson', 'handoff write'].every(w => first.includes(w)),
    'the session start must name where a decision, a lesson and a handoff go');
  check('rules_not_set', first.includes('rules questions'), 'a fresh home must offer to set the rules');
  for (const word of internalWords) {
    const line = first.split('\n').find(l => word.test(l));
    check(`no_internal_word_${word.source}`, line === undefined, line ?? '');
  }
  runNamed('minimal', first, fullPath);

  const brief = mustShell('brief for "where were we"', asAssistant(`compound orient --harness claude_code --cwd ${shellQuote(project)} --task 'where were we' --brief`, fullPath)).stdout;
  report.texts[`${name}: brief-where-were-we`] = brief;
  check('brief_where_were_we_has_text', brief.trim() !== '', 'the brief must print something');
  for (const word of [/names no task/i, /recent-asks/i, /\bhis\b/i, /\bhim\b/i]) {
    const line = brief.split('\n').find(l => word.test(l));
    check(`brief_where_were_we_no_${word.source}`, line === undefined, line ?? '');
  }

  const questions = mustShell('rules questions', asAssistant('compound rules questions', fullPath)).stdout;
  const addLine = questions.match(/^\s*(compound rules add --section <number> "<one line>")/m)?.[1] ?? '';
  check('questions_name_rules_add', addLine !== '', questions.slice(0, 400));
  mustShell('rules add, as the questions say', asAssistant(addLine, fullPath));
  check('rules_add_saved', mustShell('rules show', asAssistant('compound rules show', fullPath)).stdout.includes('- Reply in short sentences.'), 'the added line must be in the rules file');

  const lesson = mustShell('pre-tool-use from settings', hookCommand('PreToolUse'),
    JSON.stringify({session_id: `stranger-${name}-first`, cwd: project, hook_event_name: 'PreToolUse', tool_name: 'Bash', tool_input: {command: 'git push --force origin main'}})).stdout;
  check('starter_lesson_served', lesson.includes('starter-force-push'), lesson.slice(0, 300));

  const transcript = path.join(base, 'transcript.jsonl');
  fs.writeFileSync(transcript, JSON.stringify({type: 'user', message: {role: 'user', content: 'hello'}}) + '\n', {mode: 0o600});
  mustShell('session-end from settings', hookCommand('SessionEnd'),
    JSON.stringify({session_id: `stranger-${name}-first`, cwd: project, hook_event_name: 'SessionEnd', transcript_path: transcript, reason: 'exit'}));
  const second = sessionStart('second-session-start', `stranger-${name}-second`);
  check('second_session_shows_handoff', second.includes('Decided: keep the notes in one file') && second.includes('Left to do: add the summary'),
    'the second session must show the handoff the first one saved');

  const shim = path.join(userHome, '.omp', 'agent', 'hooks', 'pre', 'compound.ts');
  const shimText = fs.existsSync(shim) ? fs.readFileSync(shim, 'utf8') : '';
  const shimBinary = /^const INSTALLED_COMPOUND_BIN = ("(?:[^"\\]|\\.)*");$/m.exec(shimText);
  const shimProgram = shimBinary ? JSON.parse(shimBinary[1]) : '';
  check('oh_my_pi_shim_calls_this_program', shimProgram !== '' && fs.existsSync(shimProgram) && fs.realpathSync(shimProgram) === fs.realpathSync(compound) && shimText.includes('const HARNESS = "oh_my_pi";'), shim);
  const full = JSON.parse(mustShell('full-shape session start (oh-my-pi shim call)', `${shellQuote(compound)} hook session-start --live --harness oh_my_pi`,
    JSON.stringify({session_id: `stranger-${name}-omp`, cwd: project})).stdout)?.hookSpecificOutput?.additionalContext ?? '';
  report.texts[`${name}: full-shape-session-start`] = full;
  const fullShapePath = fullPathOf('full', full);
  check('full_rules_block', full.includes('## Ask me first') && full.includes('rules add'), 'the full shape must carry the rules and the keep part');
  runNamed('full', full, fullShapePath);
  report.full_shape_internal_words = (report.full_shape_internal_words ?? []).concat(
    [/Context pack: ctx_/, /operator-authorized/, /ContextPack/, /envelope/i, /\*\*product\*\* repo/].filter(w => w.test(full)).map(w => `${name}: ${w.source}`));

  askAndRun('turn off compound', fullPath);
  check('turned_off', !fs.readFileSync(settingsFile, 'utf8').includes(' hook ') && !fs.existsSync(shim), 'the hooks must be gone after the turn-off command');
  askAndRun('turn compound on again', fullPath);
  check('turned_on_again', fs.readFileSync(settingsFile, 'utf8').includes(' hook session-start ') && fs.existsSync(shim), 'init must connect them again');

  const launcher = path.join(path.dirname(fileURLToPath(import.meta.url)), '..', 'plugins', 'compound', 'scripts', 'compound-hook.sh');
  const pluginEnv = `CLAUDE_PLUGIN_ROOT=${shellQuote(path.dirname(path.dirname(launcher)))} CLAUDE_PLUGIN_DATA=${shellQuote(path.join(userHome, '.claude', 'plugins', 'data', 'compound-compound'))}`;
  const recordLines = () => ['events/hook-events.ndjson', 'events/segments/receipt', 'observed/hook-spool'].map(rel => {
    const at = path.join(env.COMPOUND_HOME, rel);
    if (!fs.existsSync(at)) return 0;
    const files = fs.statSync(at).isDirectory() ? fs.readdirSync(at).map(f => path.join(at, f)) : [at];
    return files.reduce((sum, f) => sum + fs.readFileSync(f, 'utf8').split('\n').filter(Boolean).length, 0);
  }).join(',');
  const before = recordLines();
  const bothId = `stranger-${name}-both`;
  for (const [verb, input, extra] of [
    ['session-start', {session_id: bothId, cwd: project, hook_event_name: 'SessionStart', source: 'startup'}, ''],
    ['pre-tool-use', {session_id: bothId, cwd: project, hook_event_name: 'PreToolUse', tool_name: 'Bash', tool_input: {command: 'ls'}}, ' --spool'],
    ['post-tool-use', {session_id: bothId, cwd: project, hook_event_name: 'PostToolUse', tool_name: 'Bash', tool_input: {command: 'ls'}, tool_response: {stdout: 'a'}}, ''],
    ['session-end-adapter', {session_id: bothId, cwd: project, hook_event_name: 'SessionEnd', transcript_path: transcript, reason: 'exit'}, ''],
  ]) {
    const result = mustShell(`both connections: plugin ${verb}`, `${pluginEnv} sh ${shellQuote(launcher)} ${verb}${extra}`, JSON.stringify(input));
    check(`both_connections_plugin_${verb}_quiet`, result.stdout === '' && result.stderr === '', `stdout ${result.stdout.slice(0, 200)} stderr ${result.stderr.slice(0, 200)}`);
  }
  check('both_connections_record_nothing_twice', recordLines() === before, `record lines before ${before}, after ${recordLines()}`);
  const bothCheck = mustShell('both connections: init --check', asAssistant('compound init --check', fullPath)).stdout;
  check('both_connections_init_check_names_both', /Claude Code: wired/.test(bothCheck) && bothCheck.includes('The Compound plugin is also there'), bothCheck.slice(0, 600));
  const direct = sessionStart('both connections: direct session start', bothId);
  check('both_connections_direct_still_speaks', direct.includes('## Ask me first'), 'the direct connection keeps giving the start text');
}

export function strangerCheck(binary, root) {
  assert(path.isAbsolute(binary) && path.isAbsolute(root) && !fs.existsSync(root), 'absolute binary and absent check root required');
  fs.mkdirSync(root, {recursive: true, mode: 0o700});
  root = fs.realpathSync(root);
  const report = {schema_version: 'compound.stranger_check.v0.2', status: 'running', root, checks: [], commands: [], texts: {}};
  try {
    strangerRun(binary, root, 'on-path', true, report);
    strangerRun(binary, root, 'off-path', false, report);
    report.status = 'passed';
  } catch (error) {
    report.status = 'failed';
    report.error = error.message;
  }
  fs.writeFileSync(path.join(root, 'stranger-check.json'), JSON.stringify(report, null, 2) + '\n', {flag: 'wx', mode: 0o600});
  return report;
}

if (process.argv[1] && fs.existsSync(process.argv[1]) && fs.realpathSync(process.argv[1]) === fs.realpathSync(fileURLToPath(import.meta.url))) {
  if (process.argv.length !== 4) {
    console.error('usage: node scripts/stranger-check.mjs COMPOUND_BINARY ABSENT_CHECK_ROOT');
    process.exitCode = 2;
  } else {
    const report = strangerCheck(path.resolve(process.argv[2]), path.resolve(process.argv[3]));
    console.log(JSON.stringify({status: report.status, report: path.join(report.root, 'stranger-check.json'), error: report.error}));
    if (report.status !== 'passed') process.exitCode = 1;
  }
}
