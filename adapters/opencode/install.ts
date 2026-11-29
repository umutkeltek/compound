import {
  chmodSync, closeSync, constants, fstatSync, lstatSync, mkdirSync, mkdtempSync, openSync,
  linkSync, readFileSync, renameSync, rmdirSync, unlinkSync, writeFileSync, type BigIntStats,
} from "node:fs"
import { dirname, join } from "node:path"
import { dlopen, FFIType } from "bun:ffi"
import { fileURLToPath } from "node:url"

const adapterDir = dirname(fileURLToPath(import.meta.url))
const pluginSource = join(adapterDir, "compound.ts")
const registrationSource = join(adapterDir, "hook-registration.ts")
const pluginRegistration = "./plugins/compound.ts"
const pluginSDKPackage = "@opencode-ai/plugin"

type ImportAuthority = (binary: string, registration: string, home: string) => Promise<unknown>
type CompiledIntention = {
  intention: string
  disposition: string
  native_events?: string[]
  reason?: string
}
type CompiledPosture = {
  mutation_ready: boolean
  intentions: CompiledIntention[]
}
type CompilePosture = (binary: string, harness: string) => Promise<CompiledPosture>

export type InstallOptions = {
  home: string
  compoundBinary: string
  importAuthority?: ImportAuthority
  compilePosture?: CompilePosture
}

export type InstallReport = {
  config_path: string
  plugin_path: string
  backups: string[]
  plugin_registration: string
  posture_plan: CompiledPosture
  authority_import: unknown
}

type FileSnapshot = { bytes: Buffer; info: BigIntStats }
type InstallChange = { path: string; before: FileSnapshot | null; after: FileSnapshot }

function sameGeneration(left: BigIntStats, right: BigIntStats): boolean {
  return left.dev === right.dev && left.ino === right.ino && left.mode === right.mode &&
    left.mtimeNs === right.mtimeNs && left.ctimeNs === right.ctimeNs
}

function snapshot(path: string): FileSnapshot | null {
  const before = lstatSync(path, { bigint: true, throwIfNoEntry: false })
  if (!before) return null
  if (!before.isFile()) throw new Error(path + " must be a regular file")
  const fd = openSync(path, constants.O_RDONLY | constants.O_NOFOLLOW | constants.O_NONBLOCK)
  try {
    const bytes = readFileSync(fd)
    const opened = fstatSync(fd, { bigint: true })
    const visible = lstatSync(path, { bigint: true })
    if (!opened.isFile() || !sameGeneration(before, opened) || !sameGeneration(opened, visible)) {
      throw new Error(path + " changed while it was being read")
    }
    return { bytes, info: visible }
  } finally {
    closeSync(fd)
  }
}

function matches(path: string, expected: FileSnapshot | null): boolean {
  const current = snapshot(path)
  if (!current || !expected) return current === expected
  return sameGeneration(current.info, expected.info) && current.bytes.equals(expected.bytes)
}

function backupOnce(path: string, prior: FileSnapshot | null): string | undefined {
  if (!prior) return undefined
  const backup = path + ".bak"
  try {
    writeFileSync(backup, prior.bytes, { flag: "wx", mode: Number(prior.info.mode & 0o777n) })
  } catch (error) {
    if ((error as NodeJS.ErrnoException).code !== "EEXIST") throw error
  }
  return backup
}

function exchangeNames(left: string, right: string): void {
  const leftPath = Buffer.from(left + "\0")
  const rightPath = Buffer.from(right + "\0")
  const { i32, ptr, u32 } = FFIType
  let result: number
  if (process.platform === "darwin") {
    const lib = dlopen("/usr/lib/libSystem.B.dylib", { renamex_np: { args: [ptr, ptr, u32], returns: i32 } })
    try { result = lib.symbols.renamex_np(leftPath, rightPath, 2) } finally { lib.close() }
  } else if (process.platform === "linux") {
    const symbols = { renameat2: { args: [i32, ptr, i32, ptr, u32], returns: i32 } } as const
    const lib = (() => {
      try { return dlopen("libc.so.6", symbols) } catch { return dlopen("libc.so", symbols) }
    })()
    try { result = lib.symbols.renameat2(-100, leftPath, -100, rightPath, 2) } finally { lib.close() }
  } else {
    throw new Error("OpenCode installation requires atomic exchange on Darwin or Linux")
  }
  if (result !== 0) throw new Error("could not exchange " + left + " and " + right)
}

function movedFileMatches(path: string, expected: FileSnapshot): boolean {
  const current = snapshot(path)
  return Boolean(current && current.info.dev === expected.info.dev && current.info.ino === expected.info.ino &&
    current.info.uid === expected.info.uid && current.info.gid === expected.info.gid &&
    current.info.mode === expected.info.mode && current.info.mtimeNs === expected.info.mtimeNs &&
    current.bytes.equals(expected.bytes))
}

function replaceIfCurrent(path: string, expected: FileSnapshot | null, contents: Buffer, mode: number): FileSnapshot {
  mkdirSync(dirname(path), { recursive: true })
  const stage = mkdtempSync(join(dirname(path), ".compound-install-"))
  const temporary = join(stage, "candidate")
  let preserve = false
  try {
    writeFileSync(temporary, contents, { mode })
    chmodSync(temporary, mode)
    const prepared = snapshot(temporary)!
    if (expected) {
      exchangeNames(temporary, path)
      preserve = true
      if (!movedFileMatches(temporary, expected)) {
        if (movedFileMatches(path, prepared)) {
          exchangeNames(temporary, path)
          preserve = !movedFileMatches(temporary, prepared)
        }
        throw new Error(path + " changed at publication")
      }
      if (!movedFileMatches(path, prepared)) throw new Error(path + " changed after publication")
    } else {
      linkSync(temporary, path)
    }
    unlinkSync(temporary)
    preserve = false
    const published = snapshot(path)
    if (!published || published.info.dev !== prepared.info.dev || published.info.ino !== prepared.info.ino ||
      published.info.mode !== prepared.info.mode || !published.bytes.equals(contents)) {
      throw new Error(path + " changed during install publication")
    }
    return published
  } catch (error) {
    if (preserve) throw new Error(path + " needs reconciliation with " + temporary, { cause: error })
    throw error
  } finally {
    if (!preserve) {
      try { unlinkSync(temporary) } catch (error) {
        if ((error as NodeJS.ErrnoException).code !== "ENOENT") throw error
      }
      rmdirSync(stage)
    }
  }
}

function removeIfCurrent(path: string, expected: FileSnapshot): void {
  const stage = mkdtempSync(join(dirname(path), ".compound-install-"))
  const displaced = join(stage, "displaced")
  let preserve = false
  try {
    renameSync(path, displaced)
    preserve = true
    if (!movedFileMatches(displaced, expected)) {
      linkSync(displaced, path)
      unlinkSync(displaced)
      preserve = false
      throw new Error("preserved intervening edits to " + path)
    }
    unlinkSync(displaced)
    preserve = false
  } catch (error) {
    if (preserve) throw new Error(path + " needs reconciliation with " + displaced, { cause: error })
    throw error
  } finally {
    if (!preserve) rmdirSync(stage)
  }
}

export const installFileOperations = { snapshot, removeIfCurrent, replaceIfCurrent }

function rollbackInstall(changes: InstallChange[]): void {
  const edited = changes.filter(({ path, after }) => !matches(path, after))
  if (edited.length) throw new Error("preserved intervening edits to " + edited.map(({ path }) => path).join(", "))
  for (const { path, before, after } of changes.toReversed()) {
    if (before) {
      replaceIfCurrent(path, after, before.bytes, Number(before.info.mode & 0o777n))
    } else {
      removeIfCurrent(path, after)
    }
  }
}

async function lockInstall(directory: string): Promise<() => Promise<void>> {
  mkdirSync(directory, { recursive: true })
  const proc = Bun.spawn(["sh", "-c", [
    "umask 077",
    'if [ -L "$1" ] || { [ -e "$1" ] && [ ! -f "$1" ]; }; then exit 1; fi',
    'exec 9>>"$1" || exit 1',
    'case "$(uname -s)" in',
    '  Darwin) lockf -s -t 0 9 || exit 1 ;;',
    '  Linux) flock -n 9 || exit 1 ;;',
    '  *) exit 1 ;;',
    'esac',
    'printf "locked\\n"',
    'exec cat >/dev/null',
  ].join("\n"), "opencode-install", join(directory, ".compound-install.lock")], {
    stdin: "pipe",
    stdout: "pipe",
    stderr: "ignore",
  })
  const reader = proc.stdout.getReader()
  const result = await reader.read()
  reader.releaseLock()
  if (!result.value || new TextDecoder().decode(result.value) !== "locked\n") {
    proc.stdin.end()
    await proc.exited
    throw new Error("could not lock OpenCode install. Check for another installer and ensure flock or lockf is available.")
  }
  return async () => {
    proc.stdin.end()
    await proc.exited
  }
}

function parseConfig(raw: string, path: string): Record<string, unknown> {
  if (!raw.trim()) return {}
  const parsed = Bun.JSONC.parse(raw) as unknown
  if (!parsed || Array.isArray(parsed) || typeof parsed !== "object") {
    throw new Error(path + " must contain a JSON object")
  }
  return parsed as Record<string, unknown>
}

export const runAuthorityImport: ImportAuthority = async (binary, registration, home) => {
  const proc = Bun.spawn(
    [binary, "contract", "import-hooks", "--hook-registration-ts", registration],
    {
      env: { ...process.env, HOME: home },
      stdout: "pipe",
      stderr: "pipe",
    },
  )
  const [exitCode, stdout, stderr] = await Promise.all([
    proc.exited,
    new Response(proc.stdout).text(),
    new Response(proc.stderr).text(),
  ])
  if (exitCode !== 0) {
    throw new Error(
      "installed-hooks import failed (" +
        exitCode +
        "): " +
        stderr.replace(/\s+/g, " ").trim(),
    )
  }
  return JSON.parse(stdout) as unknown
}

export const runPostureCompile: CompilePosture = async (binary, harness) => {
  const proc = Bun.spawn(
    [binary, "harness", "posture-plan", "--harness", harness, "--json"],
    { stdout: "pipe", stderr: "pipe" },
  )
  const [exitCode, stdout, stderr] = await Promise.all([
    proc.exited,
    new Response(proc.stdout).text(),
    new Response(proc.stderr).text(),
  ])
  if (exitCode !== 0) {
    throw new Error(
      `harness posture-plan exited ${exitCode}: ${stderr.replace(/\s+/g, " ").trim()}`,
    )
  }
  return JSON.parse(stdout) as CompiledPosture
}

function intention(plan: CompiledPosture, name: string): CompiledIntention {
  const found = plan.intentions.find((item) => item.intention === name)
  if (!found) throw new Error(`compiled posture missing ${name}`)
  return found
}

export function validateOpenCodePosture(plan: CompiledPosture): void {
  const prepare = intention(plan, "prepare_context")
  const guard = intention(plan, "guard_mutation")
  const observe = intention(plan, "observe_outcome")
  if (
    plan.mutation_ready ||
    prepare.disposition !== "native" ||
    !prepare.native_events?.includes("session.context") ||
    guard.disposition !== "unsupported" ||
    guard.native_events?.includes("tool.execute.before") ||
    observe.disposition !== "native" ||
    !observe.native_events?.includes("tool.execute.after")
  ) {
    throw new Error("compiled OpenCode posture does not match the installed adapter contract")
  }
}

export async function installOpenCode(options: InstallOptions): Promise<InstallReport> {
  const configDir = join(options.home, ".config", "opencode")
  const configPath = join(configDir, "opencode.jsonc")
  const pluginPath = join(configDir, "plugins", "compound.ts")
  const posturePlan = await (options.compilePosture ?? runPostureCompile)(
    options.compoundBinary,
    "opencode",
  )
  validateOpenCodePosture(posturePlan)
  const release = await lockInstall(configDir)
  try {
    const priorConfig = snapshot(configPath)
    const priorPlugin = snapshot(pluginPath)
    const raw = priorConfig?.bytes.toString("utf8") ?? "{}"
    const config = parseConfig(raw, configPath)
    // The SDK is a package dependency for authoring plugins, not a runtime plugin factory.
    // Older host configuration registered it in both places; subtract that invalid runtime entry.
    const plugins = Array.isArray(config.plugin)
      ? config.plugin.filter((plugin) => plugin !== pluginSDKPackage)
      : []
    if (!plugins.includes(pluginRegistration)) plugins.push(pluginRegistration)
    config.plugin = plugins

    const serialized = JSON.stringify(config, null, 2) + "\n"
    JSON.parse(serialized)
    const plugin = snapshot(pluginSource)
    if (!plugin) throw new Error("OpenCode plugin source is missing")
    const backups = [backupOnce(configPath, priorConfig), backupOnce(pluginPath, priorPlugin)]
      .filter((path): path is string => Boolean(path))
    const changes: InstallChange[] = []
    let authorityImport: unknown
    try {
      for (const [path, before, bytes, mode] of [
        [pluginPath, priorPlugin, plugin.bytes, Number((priorPlugin ?? plugin).info.mode & 0o777n)],
        [configPath, priorConfig, Buffer.from(serialized), priorConfig ? Number(priorConfig.info.mode & 0o777n) : 0o600],
      ] as const) {
        const after = replaceIfCurrent(path, before, bytes, mode)
        changes.push({ path, before, after })
      }
      authorityImport = await (options.importAuthority ?? runAuthorityImport)(
        options.compoundBinary,
        registrationSource,
        options.home,
      )
      if (changes.some(({ path, after }) => !matches(path, after))) {
        throw new Error("OpenCode files changed during authority import")
      }
    } catch (error) {
      try {
        rollbackInstall(changes)
      } catch (rollbackError) {
        const describe = (value: unknown) => value instanceof Error ? value.message : String(value)
        throw new Error(describe(error) + " (" + describe(rollbackError) + ")", { cause: error })
      }
      throw error
    }

    return {
      config_path: configPath,
      plugin_path: pluginPath,
      backups,
      plugin_registration: pluginRegistration,
      posture_plan: posturePlan,
      authority_import: authorityImport,
    }
  } finally {
    await release()
  }
}

function valueFlag(args: string[], name: string): string | undefined {
  const index = args.indexOf(name)
  return index >= 0 ? args[index + 1] : undefined
}

if (import.meta.main) {
  const args = Bun.argv.slice(2)
  const home = valueFlag(args, "--home") ?? process.env.HOME
  const compoundBinary =
    valueFlag(args, "--compound") ?? process.env.COMPOUND_BIN ?? Bun.which("compound")
  if (!home || !compoundBinary) {
    console.error("usage: bun adapters/opencode/install.ts [--home PATH] [--compound PATH]")
    process.exit(2)
  }
  try {
    console.log(JSON.stringify(await installOpenCode({ home, compoundBinary }), null, 2))
  } catch (error) {
    console.error(error instanceof Error ? error.message : String(error))
    process.exit(1)
  }
}
