# ctx

Raise-or-launch for per-context apps on a Wayland desktop. Each context
(home, work, a client) gets its own terminal, browser profile and file
manager windows, tagged with app_id `<app>@<context>` so they can be found,
cycled and coloured.

```
ctx open <app> [@ctx] [args...]   raise the next window of app (cycling), else launch
ctx new  <app> [@ctx] [args...]   always launch
ctx pick [app]                    choose a context (fuzzel), then open app
ctx sessions [@ctx | --all]       pick a Claude session (fzf): focus if live, else resume
ctx current [ctx]                 context of the active window, else last used;
                                  with ctx, record it as last used
ctx which [dir]                   context a directory belongs to
ctx list [--json]                 contexts: name, dir, colour
ctx gen umbriel                   umbriel window rules for the context rings
ctx upgrade [--check]             install the latest release
```

No `@ctx` means the current context. Typical keybinds:

```toml
"Mod+Return"       = "spawn ctx open term"
"Mod+Shift+Return" = "spawn ctx new term"
"Mod+B"            = "spawn ctx open firefox"
```

## Config

`~/.config/ctx/contexts.toml` defines contexts and apps. Start from
[contexts.example.toml](contexts.example.toml). App `exec` is an argv
template: `{app_id}`, `{dir}`, `{name}`, plus any key you put on a context.
Every app is expanded against every context at load, so a missing key fails
immediately rather than at the keypress.

Apps with `find = "claude"` are raised by locating live Claude Code sessions
(`claude agents --json`) whose working directory is in the context.

## Sessions

`ctx sessions` lists the Claude Code sessions that started in a context,
newest first, from the transcripts under `~/.claude/projects`. Live ones are
marked (yellow while busy). Enter focuses a live session's window, attaches
to a background one, or runs `claude --resume` in the session's own
directory through the context's claude app. Headless `claude -p` sessions are
left out.

From a keybind (no terminal) it reopens itself in a floating kitty with
app_id `ctx-sessions`; `ctx gen umbriel` emits the window rule for it.

The transcript format is internal to Claude Code, so only a few fields are
read and unreadable lines are skipped. Summaries are cached in
`~/.cache/ctx/sessions.json` and only changed files are reread.

## Compositor

Window listing and focus go through [umbriel](https://docs.noctalia.dev/umbriel/)
today. The compositor sits behind a two-method interface
(`internal/core.WM`), so other compositors can be added.

## Install

```sh
go install github.com/simonm/ctx/cmd/ctx@latest
```

or download a release and put `ctx` on your PATH; `ctx upgrade` keeps it
current.
