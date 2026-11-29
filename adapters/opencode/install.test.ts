import { expect, test } from "bun:test"
import { mkdir, mkdtemp, readFile, rename, rm, stat, writeFile } from "node:fs/promises"
import { tmpdir } from "node:os"
import { join } from "node:path"

import { installFileOperations, installOpenCode } from "./install.ts"

test("installer backs up and registers the local plugin without clobbering other config", async () => {
  const home = await mkdtemp(join(tmpdir(), "compound-opencode-install-"))
  const configDir = join(home, ".config", "opencode")
  const configPath = join(configDir, "opencode.jsonc")
  await mkdir(configDir, { recursive: true })
  const original =
    "{\n" +
    "  // keep the unrelated setting\n" +
    '  "theme": "fixture",\n' +
    '  "plugin": ["existing-plugin", "@opencode-ai/plugin"]\n' +
    "}\n"
  await writeFile(configPath, original)
  const imports: string[] = []
  const posturePlans: string[] = []
  const compilePosture = async (binary: string, harness: string) => {
    posturePlans.push([binary, harness].join("|"))
    return {
      mutation_ready: false,
      intentions: [
        { intention: "prepare_context", disposition: "native", native_events: ["session.context"] },
        {
          intention: "guard_mutation",
          disposition: "unsupported",
          native_events: [],
          reason: "tool.execute.before cannot deny execution",
        },
        { intention: "observe_outcome", disposition: "native", native_events: ["tool.execute.after"] },
      ],
    }
  }

  const first = await installOpenCode({
    home,
    compoundBinary: "/fixture/compound",
    compilePosture,
    importAuthority: async (binary, registration, importHome) => {
      imports.push([binary, registration, importHome].join("|"))
      return { hook_count: 3 }
    },
  })

  expect(await readFile(configPath + ".bak", "utf8")).toBe(original)
  expect(await readFile(first.plugin_path, "utf8")).toContain("export default CompoundPlugin")
  const config = Bun.JSONC.parse(await readFile(configPath, "utf8")) as {
    theme: string
    plugin: string[]
  }
  expect(config.theme).toBe("fixture")
  expect(config.plugin).toEqual(["existing-plugin", "./plugins/compound.ts"])
  expect(first.authority_import).toEqual({ hook_count: 3 })
  expect(posturePlans).toEqual(["/fixture/compound|opencode"])

  await installOpenCode({
    home,
    compoundBinary: "/fixture/compound",
    compilePosture,
    importAuthority: async () => ({ hook_count: 3 }),
  })
  const secondConfig = Bun.JSONC.parse(await readFile(configPath, "utf8")) as {
    plugin: string[]
  }
  expect(secondConfig.plugin).toEqual(["existing-plugin", "./plugins/compound.ts"])
  expect(imports).toHaveLength(1)
  expect(posturePlans).toHaveLength(2)
})

test("installer refuses adapter drift before writing config", async () => {
  const home = await mkdtemp(join(tmpdir(), "compound-opencode-posture-drift-"))
  const configPath = join(home, ".config", "opencode", "opencode.jsonc")

  await expect(
    installOpenCode({
      home,
      compoundBinary: "/fixture/compound",
      compilePosture: async () => ({
        mutation_ready: true,
        intentions: [
          { intention: "prepare_context", disposition: "native", native_events: ["session.context"] },
          {
            intention: "guard_mutation",
            disposition: "native",
            native_events: ["tool.execute.before"],
          },
          { intention: "observe_outcome", disposition: "native", native_events: ["tool.execute.after"] },
        ],
      }),
      importAuthority: async () => ({ hook_count: 3 }),
    }),
  ).rejects.toThrow("does not match the installed adapter contract")
  await expect(readFile(configPath, "utf8")).rejects.toThrow()
})

const compileInstallPosture = async () => ({
  mutation_ready: false,
  intentions: [
    { intention: "prepare_context", disposition: "native", native_events: ["session.context"] },
    { intention: "guard_mutation", disposition: "unsupported" },
    { intention: "observe_outcome", disposition: "native", native_events: ["tool.execute.after"] },
  ],
})

for (const havePriorFiles of [false, true]) {
  test("authority import failure restores the prior config and plugin (existing=" + havePriorFiles + ")", async () => {
    const home = await mkdtemp(join(tmpdir(), "compound-opencode-recovery-"))
    const directory = join(home, ".config", "opencode")
    const config = join(directory, "opencode.jsonc")
    const plugin = join(directory, "plugins", "compound.ts")
    try {
      if (havePriorFiles) {
        await mkdir(join(directory, "plugins"), { recursive: true })
        await writeFile(config, '// fixture comment\n{"theme":"custom"}\n', { mode: 0o640 })
        await writeFile(plugin, "fixture previous plugin", { mode: 0o600 })
      }
      await expect(installOpenCode({
        home,
        compoundBinary: "/fixture/compound",
        compilePosture: compileInstallPosture,
        importAuthority: async () => {
          expect(await readFile(plugin, "utf8")).toContain("export default CompoundPlugin")
          expect(await readFile(config, "utf8")).toContain("./plugins/compound.ts")
          throw new Error("fixture authority failure")
        },
      })).rejects.toThrow("fixture authority failure")
      if (havePriorFiles) {
        expect(await readFile(config, "utf8")).toBe('// fixture comment\n{"theme":"custom"}\n')
        expect((await stat(config)).mode & 0o777).toBe(0o640)
        expect(await readFile(plugin, "utf8")).toBe("fixture previous plugin")
        expect((await stat(plugin)).mode & 0o777).toBe(0o600)
      } else {
        await expect(stat(config)).rejects.toThrow("ENOENT")
        await expect(stat(plugin)).rejects.toThrow("ENOENT")
      }
    } finally {
      await rm(home, { recursive: true, force: true })
    }
  })
}

test("a failed import preserves an intervening replacement file and the matching plugin", async () => {
  const home = await mkdtemp(join(tmpdir(), "compound-opencode-edited-recovery-"))
  const directory = join(home, ".config", "opencode")
  const config = join(directory, "opencode.jsonc")
  const plugin = join(directory, "plugins", "compound.ts")
  const edited = '{"theme":"intervening operator edit","plugin":["./plugins/compound.ts"]}'
  try {
    await expect(installOpenCode({
      home,
      compoundBinary: "/fixture/compound",
      compilePosture: compileInstallPosture,
      importAuthority: async () => {
        await writeFile(config + ".editor", edited)
        await rename(config + ".editor", config)
        throw new Error("fixture authority failure")
      },
    })).rejects.toThrow("preserved intervening edits")
    expect(await readFile(config, "utf8")).toBe(edited)
    expect(await readFile(plugin, "utf8")).toContain("export default CompoundPlugin")
  } finally {
    await rm(home, { recursive: true, force: true })
  }
})

test("a second development installer refuses while the first publishes authority", async () => {
  const home = await mkdtemp(join(tmpdir(), "compound-opencode-install-exclusion-"))
  const options = { home, compoundBinary: "/fixture/compound", compilePosture: compileInstallPosture }
  let releaseImport!: () => void
  let announceImport!: () => void
  const started = new Promise<void>((resolve) => { announceImport = resolve })
  const held = new Promise<void>((resolve) => { releaseImport = resolve })
  const first = installOpenCode({
    ...options,
    importAuthority: async () => {
      announceImport()
      await held
      return { hook_count: 3 }
    },
  })
  try {
    await Promise.race([started, first])
    await expect(installOpenCode({ ...options, importAuthority: async () => {
      throw new Error("second installer escaped exclusion")
    } })).rejects.toThrow("could not lock OpenCode install")
  } finally {
    releaseImport()
    try {
      await first
    } finally {
      await rm(home, { recursive: true, force: true })
    }
  }
})

test("publication and removal preserve a file replaced after inspection", async () => {
  const directory = await mkdtemp(join(tmpdir(), "compound-opencode-generation-"))
  const path = join(directory, "settings")
  try {
    await writeFile(path, "reviewed")
    const reviewed = installFileOperations.snapshot(path)!
    await writeFile(join(directory, "replacement"), "intervening")
    await rename(join(directory, "replacement"), path)
    expect(() => installFileOperations.replaceIfCurrent(path, reviewed, Buffer.from("candidate"), 0o600)).toThrow()
    expect(await readFile(path, "utf8")).toBe("intervening")
    expect(() => installFileOperations.removeIfCurrent(path, reviewed)).toThrow()
    expect(await readFile(path, "utf8")).toBe("intervening")
    expect(() => installFileOperations.replaceIfCurrent(path, null, Buffer.from("candidate"), 0o600)).toThrow()
    expect(await readFile(path, "utf8")).toBe("intervening")
  } finally {
    await rm(directory, { recursive: true, force: true })
  }
})
