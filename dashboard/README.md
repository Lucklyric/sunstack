# sunstack-dashboard

The Sunstack dashboard: every session on this host and the hosts of its org, in one tree by host, folder and role. Pick a session to read its pane, its conversation, its board and its tasks; go to its pane, type into it, reopen it, attach to a background session or start a new one beside it.

`sunstack` (in a terminal), `sunstack tui` and `sunstack tmux popup` (prefix F) start it. It is a TypeScript program on the [tui](https://www.npmjs.com/package/tui) library, compiled to one native executable with [scriptc](https://www.npmjs.com/package/scriptc). Releases ship it beside `sunstack`.

## Run

Node 24 or newer and yarn:

```sh
cd dashboard
yarn install --frozen-lockfile
node app.ts                      # this host, from sunstack org --json
node app.ts --file sample.json   # the invented sample data
```

Options:

- `--pane %id` selects the originating tmux pane (default `$TMUX_PANE`). Sunstack uses that pane and matching project windows to place new sessions.
- `--dir folder`: the current folder, when there is no pane
- `--order file` stores folder order, pins, widths, hidden rows and settings (default `dashboard.json` in `$SUNSTACK_HOME`, else `~/.sunstack`). Saves replace the complete file atomically. If two dashboards are open, the last successful save wins.
- `--popup`: going to a pane, the tmux prefix then F, or Esc with nothing open ends the app, so the tmux popup closes
- `--rows file`: start on Activity, with the rows the connector keeps in this file. `sunstack tmux popup` names it. Without a running connector the rows come from `sunstack tmux activity`, and the questions always from `sunstack tmux activity --asks <host>`. Tab opens the whole dashboard and backspace goes back
- `--file saved.json`: read this data in place of `sunstack org --json`
- `--no-motion`: no spinners; `--icons`: Nerd Font icons in the badges and on Activity
- `--version`

## Build

```sh
scripts/build-dashboard.sh [output]   # default dashboard/sunstack-dashboard
```

It builds for the platform it runs on (scriptc does not cross-compile it) and takes the version from `plugins/sunstack/.claude-plugin/plugin.json`. A source checkout of `sunstack` finds the build through `SUNSTACK_DASHBOARD=/path/to/sunstack-dashboard`, or beside its own executable.

## Check

```sh
node check.ts        # headless: draws the app, drives it, prints each screen
node live-check.ts   # live typing into a pane, on a private tmux server (needs tmux and python3)
node popup-check.ts  # the tmux popup at 100x30 and 60x25, on a private tmux server (needs tmux, Go and the native build)
```

`check.ts` runs the app against `sample.json` with stand-in `tmux`, `sunstack` and `ps` commands and its own folders in `.check/`, so it never reaches a real pane, session or `~/.claude`. With tmux on the machine and the native build present, it also drives `sunstack-dashboard` on a private tmux server. It exits non-zero on the first failed check.
