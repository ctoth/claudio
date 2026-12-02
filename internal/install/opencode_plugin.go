package install

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"claudio.click/internal/safeio"
	"github.com/spf13/afero"
)

// openCodePluginMarker is the first line of every plugin claudio writes, so
// uninstall only ever deletes its own file.
const openCodePluginMarker = "// claudio OpenCode plugin: written by `claudio install`, removed by `claudio uninstall`."

// openCodePluginTemplate forwards OpenCode plugin events to claudio as
// Claude Code shaped hook payloads. OpenCode 1 calls server() on its default
// export and OpenCode 2 calls setup(). __CLAUDIO__ becomes a JS string literal.
const openCodePluginTemplate = openCodePluginMarker + `
import { spawn } from "node:child_process"
import { createHash } from "node:crypto"
import { readFileSync, realpathSync } from "node:fs"
import { dirname, join } from "node:path"
import { fileURLToPath } from "node:url"

const CLAUDIO = __CLAUDIO__

function send(payload) {
  try {
    const child = spawn(CLAUDIO, [], { stdio: ["pipe", "ignore", "ignore"], windowsHide: true })
    child.on("error", () => {})
    child.stdin.on("error", () => {})
    child.stdin.end(JSON.stringify(payload))
    child.unref()
  } catch {}
}

function plays(directory, worktree) {
  // Global and project installs (possibly nested) all load for the same
  // directory. The claudio copy nearest to the directory plays and every
  // other copy stands down. Paths are compared after resolving symlinks,
  // because import.meta.url is already resolved. This is decided on every
  // load, so project reloads and extra directories keep playing instead of
  // being silenced by a stale process-wide guard.
  const self = realpathSync(fileURLToPath(import.meta.url))
  for (let dir = directory; dir; dir = dirname(dir)) {
    const projectPlugin = join(dir, ".opencode", "plugins", "claudio.js")
    try {
      if (readFileSync(projectPlugin, "utf8").startsWith(__MARKER__)) {
        return realpathSync(projectPlugin) === self
      }
    } catch {}
    if (dir === worktree || dirname(dir) === dir) break
  }
  return true
}

const hookFor = (directory) => (event, sessionID, extra = {}) =>
  send({ hook_event_name: event, session_id: sessionID || "opencode", cwd: directory, ...extra })

// A todo update carries the whole list without ids, so new and newly
// completed todos are found by comparing counts per session.
function todoTracker(hook) {
  const counts = new Map()
  return {
    update(sessionID, list) {
      const todos = Array.isArray(list) ? list : []
      const now = { total: todos.length, done: todos.filter((t) => t.status === "completed").length }
      const before = counts.get(sessionID) ?? { total: 0, done: 0 }
      counts.set(sessionID, now)
      if (now.total > before.total) hook("TodoCreated", sessionID)
      if (now.done > before.done) hook("TodoCompleted", sessionID)
    },
    forget: (sessionID) => counts.delete(sessionID),
  }
}

const exitText = (exit) => (typeof exit === "number" ? "Exit code: " + exit : "")

async function server({ directory, worktree }) {
  if (!plays(directory, worktree)) return {}
  const subagents = new Set()
  const hook = hookFor(directory)
  const todos = todoTracker(hook)

  return {
    "chat.message": async (input) => {
      if (!subagents.has(input.sessionID)) hook("UserPromptSubmit", input.sessionID)
    },
    "command.execute.before": async (input) =>
      hook("UserPromptExpansion", input.sessionID, { command_name: input.command, command_args: input.arguments }),
    "experimental.session.compacting": async (input) => hook("PreCompact", input.sessionID),
    "tool.execute.before": async (input, output) =>
      hook("PreToolUse", input.sessionID, { tool_name: input.tool, tool_input: output?.args ?? {} }),
    "tool.execute.after": async (input, output) =>
      hook("PostToolUse", input.sessionID, {
        tool_name: input.tool,
        tool_input: input.args ?? {},
        tool_response: exitText(output?.metadata?.exit),
      }),
    event: async ({ event }) => {
      const p = event.properties ?? {}
      switch (event.type) {
        case "session.created":
          if (p.info?.parentID) {
            subagents.add(p.info.id)
            hook("SubagentStart", p.info.id)
          } else hook("SessionStart", p.info?.id)
          break
        case "session.idle":
          hook(subagents.has(p.sessionID) ? "SubagentStop" : "Stop", p.sessionID)
          break
        case "session.error":
          // Esc interrupts surface as MessageAbortedError; only real
          // failures should play the error sound.
          if (p.error?.name !== "MessageAbortedError") hook("StopFailure", p.sessionID)
          break
        case "session.compacted":
          hook("PostCompact", p.sessionID)
          break
        case "permission.asked":
        case "permission.updated":
          hook("PermissionRequest", p.sessionID)
          break
        case "permission.replied":
          if (p.reply === "reject") hook("PermissionDenied", p.sessionID)
          break
        case "session.deleted":
          subagents.delete(p.sessionID)
          todos.forget(p.sessionID)
          hook("SessionDelete", p.sessionID)
          break
        case "todo.updated":
          todos.update(p.sessionID, p.todos)
          break
      }
    },
  }
}

async function setup(ctx) {
  const { directory, project } = ctx.location
  if (!plays(directory, project?.directory)) return
  const hook = hookFor(directory)
  const todos = todoTracker(hook)

  // Session id to a promise of whether it is a subagent. A session's first
  // prompt and its session.created event arrive in either order, and the
  // event is missed when the session is what loaded this plugin.
  const sessions = new Map()
  const start = (sessionID, parentID) => {
    if (!sessions.has(sessionID)) {
      sessions.set(sessionID, Promise.resolve(parentID()).catch(() => {}).then((parent) => {
        hook(parent ? "SubagentStart" : "SessionStart", sessionID)
        return Boolean(parent)
      }))
    }
    return sessions.get(sessionID)
  }

  await ctx.session.hook("prompt", ({ sessionID }) => {
    // Not awaited: a sound must not hold up the prompt.
    start(sessionID, async () => (await ctx.session.get({ sessionID })).parentID)
      .then((subagent) => subagent || hook("UserPromptSubmit", sessionID))
  })
  await ctx.tool.hook("execute.before", (event) =>
    hook("PreToolUse", event.sessionID, { tool_name: event.tool, tool_input: event.input ?? {} }))
  await ctx.tool.hook("execute.after", (event) => {
    const failed = event.status === "error"
    hook(failed ? "PostToolUseFailure" : "PostToolUse", event.sessionID, {
      tool_name: event.tool,
      tool_input: event.input ?? {},
      tool_response: failed ? event.error?.message ?? "" : exitText(event.result?.metadata?.exit),
    })
    if (event.tool === "todowrite" && !failed) todos.update(event.sessionID, event.input?.todos)
  })

  const onEvent = async ({ type, data, location }) => {
    const { sessionID } = data ?? {}
    // The stream carries every session on the server, and not every event
    // names its location.
    if (!sessionID || !(sessions.has(sessionID) || location?.directory === directory)) return
    switch (type) {
      case "session.created":
        await start(sessionID, () => data.parentID)
        break
      case "session.execution.succeeded":
      case "session.execution.interrupted":
        // Other interruptions are OpenCode's own, not the end of a turn.
        if (type.endsWith("interrupted") && data.reason !== "user") break
        hook((await sessions.get(sessionID)) ? "SubagentStop" : "Stop", sessionID)
        break
      case "session.execution.failed":
        hook("StopFailure", sessionID)
        break
      case "session.compaction.started":
        hook("PreCompact", sessionID)
        break
      case "session.compaction.ended":
        hook("PostCompact", sessionID)
        break
      case "permission.asked":
        hook("PermissionRequest", sessionID)
        break
      case "permission.replied":
        if (data.reply === "reject") hook("PermissionDenied", sessionID)
        break
      case "session.deleted":
        sessions.delete(sessionID)
        todos.forget(sessionID)
        hook("SessionDelete", sessionID)
        break
    }
  }
  const stop = new AbortController()
  ;(async () => {
    for await (const event of ctx.event.subscribe({ signal: stop.signal })) await onEvent(event)
  })().catch(() => {})
  return () => stop.abort()
}

// OpenCode 2 refuses two plugins with one id, and a global and a project copy
// may both load.
const id = "claudio-" + createHash("sha256").update(import.meta.url).digest("hex").slice(0, 8)

export default { id, server, setup }
`

// OpenCodePluginSource returns the plugin source that runs executablePath.
func OpenCodePluginSource(executablePath string) string {
	literal, _ := json.Marshal(executablePath) // a string always marshals
	marker, _ := json.Marshal(openCodePluginMarker)
	source := strings.Replace(openCodePluginTemplate, "__CLAUDIO__", string(literal), 1)
	return strings.Replace(source, "__MARKER__", string(marker), 1)
}

// WriteOpenCodePlugin writes (or rewrites) the claudio plugin at path. It
// refuses to overwrite a claudio.js that claudio did not write, so install
// never silently replaces the user's own plugin (which a later uninstall
// would then delete).
func WriteOpenCodePlugin(path, executablePath string) error {
	if _, err := os.Stat(path); err == nil && !HasOpenCodePlugin(path) {
		return fmt.Errorf("refusing to overwrite %s: not written by claudio", path)
	}
	source := OpenCodePluginSource(executablePath)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("failed to create plugin directory: %w", err)
	}
	return safeio.WriteFileAtomic(afero.NewOsFs(), path, []byte(source), 0o644, "claudio-*.js.tmp")
}

// HasOpenCodePlugin reports whether path holds a claudio-written plugin.
func HasOpenCodePlugin(path string) bool {
	data, err := os.ReadFile(path)
	return err == nil && bytes.HasPrefix(data, []byte(openCodePluginMarker))
}

// RemoveOpenCodePlugin deletes the plugin at path when claudio wrote it. A
// missing file, or one claudio did not write, is left alone.
func RemoveOpenCodePlugin(path string) error {
	if !HasOpenCodePlugin(path) {
		return nil
	}
	return os.Remove(path)
}
