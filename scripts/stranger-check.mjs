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
  'what is left': 'add the summary', words: 'notes', number: '3',
};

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

export function strangerCheck(binary, root) {
  assert(path.isAbsolute(binary) && path.isAbsolute(root) && !fs.existsSync(root), 'absolute binary and absent check root required');
  fs.mkdirSync(root, {recursive: true, mode: 0o700});
  root = fs.realpathSync(root);
  const userHome = path.join(root, 'home'), bin = path.join(userHome, '.local', 'bin'), project = path.join(root, 'new-project');
  for (const dir of [path.join(userHome, '.claude'), bin, project]) fs.mkdirSync(dir, {recursive: true, mode: 0o700});
  const compound = path.join(bin, 'compound');
  fs.copyFileSync(binary, compound);
  fs.chmodSync(compound, 0o755);
  const env = {HOME: userHome, PATH: `${bin}:/usr/bin:/bin:/usr/sbin:/sbin`, TERM: 'xterm', LANG: 'C'};
  const report = {schema_version: 'compound.stranger_check.v0.1', status: 'running', root, checks: [], commands: [], texts: {}};
  const check = (gate, passed, detail = '') => {
    report.checks.push({gate, passed, detail});
    assert(passed, `${gate}: ${detail}`);
  };
  const run = (name, executable, args, input = '') => {
    const result = spawnSync(executable, args, {cwd: project, env, input, encoding: 'utf8', timeout: 120000, maxBuffer: 16 * 1024 * 1024});
    report.commands.push({name, args, exit_code: result.status, stdout_bytes: (result.stdout ?? '').length, stderr: (result.stderr ?? '').slice(0, 400)});
    assert(!result.error, `${name}: ${result.error?.message}`);
    return result;
  };
  const mustRun = (name, args, input = '') => {
    const result = run(name, compound, args, input);
    assert.equal(result.status, 0, `${name} exited ${result.status}: ${result.stderr}`);
    return result;
  };
  const sessionStart = (name, id) => {
    const result = mustRun(name, ['hook', 'session-start', '--live', '--harness', 'claude_code'],
      JSON.stringify({session_id: id, cwd: project, hook_event_name: 'SessionStart', source: 'startup'}));
    const text = JSON.parse(result.stdout)?.hookSpecificOutput?.additionalContext ?? '';
    report.texts[name] = text;
    return text;
  };
  try {
    mustRun('init', ['init']);
    const first = sessionStart('first-session-start', 'stranger-first');
    check('rules_block', first.includes('## Ask me first') && first.includes('## Writing to me'), 'the session start must carry the rules file');
    check('keep_for_next_time', ['decisions record', 'memory lesson', 'handoff write'].every(w => first.includes(w)),
      'the session start must name where a decision, a lesson and a handoff go');
    check('rules_not_set', first.includes('rules questions'), 'a fresh home must offer to set the rules');
    for (const word of internalWords) {
      const line = first.split('\n').find(l => word.test(l));
      check(`no_internal_word_${word.source}`, line === undefined, line ?? '');
    }
    const named = namedCommands(first);
    check('names_commands', named.length >= 4, named.join(' | '));
    for (const command of named) {
      const [, ...args] = commandWords(command);
      const result = run(`named: ${command}`, compound, args);
      check(`named_command_works: ${command}`, result.status === 0 && result.stdout.trim() !== '',
        `exit ${result.status}, ${result.stdout.trim().length} bytes of output; ${result.stderr.trim().slice(0, 300)}`);
    }
    mustRun('handoff-write', ['handoff', 'write', '--decided', 'ship the notes on Friday', '--open', 'write the summary']);
    const transcript = path.join(root, 'transcript.jsonl');
    fs.writeFileSync(transcript, JSON.stringify({type: 'user', message: {role: 'user', content: 'hello'}}) + '\n', {mode: 0o600});
    mustRun('session-end', ['hook', 'session-end', '--live', '--harness', 'claude_code'],
      JSON.stringify({session_id: 'stranger-first', cwd: project, hook_event_name: 'SessionEnd', transcript_path: transcript, reason: 'exit'}));
    const second = sessionStart('second-session-start', 'stranger-second');
    check('second_session_shows_handoff', second.includes('Decided: ship the notes on Friday') && second.includes('Left to do: write the summary'),
      'the second session must show what the first one left');
    const lessons = mustRun('starter-lessons', ['memory', 'lesson', 'starter', 'list']).stdout;
    check('starter_lessons_listed', /: on /.test(lessons) && (lessons.match(/^- starter-/gm) ?? []).length > 0, lessons.slice(0, 200));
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
