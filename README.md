# ctx

Raise-or-launch for per-context apps on a Wayland desktop. Each context
(home, work, a client) gets its own terminal, browser profile and file
manager windows, tagged with app_id `<app>@<context>` so they can be found,
cycled and coloured.

```
ctx open <app> [@ctx] [args...]   raise the next window of app (cycling), else launch
ctx new  <app> [@ctx] [args...]   always launch
ctx pick [app]                    choose a context (fuzzel), then open app
ctx current                       context of the focused window, else last used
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
