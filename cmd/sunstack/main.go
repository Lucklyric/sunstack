// Command sunstack does Sunstack's deterministic work: claims, snapshots and
// commits, and installing the plugin into Claude Code and Codex (design §6, §10).
package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Lucklyric/sunstack/internal/core"
	"github.com/Lucklyric/sunstack/internal/hub"
	"github.com/Lucklyric/sunstack/internal/setup"
	"golang.org/x/term"
)

// version is set at release time with -ldflags "-X main.version=...".
var version = "dev"

// shortUsage lists the commands people run; usage (help all) lists every
// one, including those the plugin's skills run.
const shortUsage = `sunstack — agent-team layer for Claude Code and Codex
Ask in plain words with /sunstack:ask <need> in Claude Code or $sunstack:ask <need> in Codex.
  sunstack next [--team] [--host] [--all]  what to do now: this session's own work, then its team's; --host: plus this host's own items
  sunstack pickup                       where this folder's work stands: done, in progress, next (works without a team)
  sunstack                              dashboard (also sunstack tui)
  sunstack org [--attention]            every team and session on this host and the org; --attention: what waits on you
  sunstack board [id]                   objectives, key results and directives
  sunstack team [--sessions]            who is on the team; --sessions: its agents' live sessions
  sunstack send <to> "<text>"           message an agent, a session or another host
  sunstack check [--session]            your inbox: messages waiting for this agent or session
  sunstack spawn <id|title>             start a session as that agent
  sunstack clean [--yes --plan <code>]  close idle, released and exited sessions, stale claims (lists first)
  sunstack attach <session>             go to a session's tmux pane
  sunstack sessions | tmux tree         every Claude Code and Codex session by folder | every tmux pane by window
  sunstack tmux popup|install           what waits for you, in a tmux popup (prefix F)
  sunstack tmux save|restore <file>     resume sessions with tmux-resurrect
  sunstack peek <session> [--lines N]   the end of a session's pane, read only
  sunstack drive <session> "<prompt>"    give a session with no agent a prompt, wait, print its reply
  sunstack direct "<text>"              add a directive for the team
  sunstack answer <id> Q<n> "<answer>"  answer an agent's ask
  sunstack hire <title> <name>          add an agent (sunstack library lists the titles)
  sunstack init                         set up a team in this folder
  sunstack health                       check the install and versions. For local statistics: sunstack usage
  sunstack issues                       what went wrong on this host (sunstack issue "<text>" adds a note)
  sunstack update                       update this binary and the plugin

Skills have the command's name: /sunstack:<name> in Claude Code, $sunstack:<name> in Codex
(as, board, check, clean, direct, drive, fire, health, hire, hr, issues, next, org, pickup, release, send, spawn;
ask, save, wrap, verify, formal-verify and no-shortcuts are skills only). Every command and flag: sunstack help all
`

const usage = `sunstack — agent-team layer for Claude Code and Codex

Each skill has the name of the command it runs: sunstack <name>, /sunstack:<name> in Claude Code,
$sunstack:<name> in Codex; ask, save, wrap, verify, formal-verify and no-shortcuts are skills only.

Agent identity (used by the plugin's skills):
  sunstack as <id|title> [--task LABEL] [--join] [--token T] [--takeover --expect CLAIM] [--tool claude|codex] [--root DIR]
                                                  several sessions may work as one agent: --join adds this one;
                                                  --task (up to 20 characters) names it <id>_<task>
  sunstack snapshot <id> <context.md|board.md|threads/<topic>.md|archive/<YYYY-MM>.md> --token T [--root DIR]
  sunstack snapshot <id> <pillars.md|role.md> [--root DIR]      rule files, no token needed
  sunstack snapshot --team [BOARD.md] [--root DIR]                team PILLARS.md (default) or BOARD.md
  sunstack commit <id> <target> <candidate> <checksum> --token T [--root DIR]
  sunstack commit <id> <target> --delete <checksum> --token T [--root DIR]
  sunstack release <id> --token T [--root DIR]
  sunstack release <id|id_task> --stale           drop sessions whose tmux pane is confirmed closed (no token needed)

Self-improvement and objectives (the user approves every call; both CLIs prompt for it):
  sunstack amend <id> <pillars.md|role.md> <candidate> <checksum> --summary "..." [--root DIR]
  sunstack amend --team [BOARD.md] <candidate> <checksum> --summary "..." [--root DIR]

Boards:
  sunstack board [id]                             objectives, key results by objective, directives, asks, and how
                                                  many things need attention (sunstack next --team --all lists them)
  sunstack direct "<text>" [--to ID,TITLE,...]    add a dated directive from the user to BOARD.md (default: all)
  sunstack answer <id> Q<n> "<answer>" [--root DIR]  answer an agent's ask (its board's Asks); the agent records it
  sunstack next [--team] [--host] [--all] [--json] [--root DIR]
                                                  what to do now, ranked: broken, waiting on you, blocked, drift,
                                                  then this session's own next step; each with the command to run.
                                                  Inside a session: its own items first, then its team's. --team
                                                  (or --root): the whole team, as outside a session. Outside a team:
                                                  this session's inbox and open tasks only. --host adds this host's
                                                  own items (install, issue log, updates, mail held on the hub).
                                                  A last "This session:" line names the session: sunstack name <label>
                                                  when Sunstack has no name for it (outside tmux or in the Codex sandbox
                                                  /rename <project>/<label>), /rename when its CLI title differs,
                                                  else its name, for the next skill to check against the work
  sunstack pickup [--root DIR]                where this folder's work stands, with or without a team: the last
                                                  wrap note, git in this folder and its submodules (commits since the
                                                  note, uncommitted files), the team's Now and Done entries, next, and this
                                                  session's messages
  sunstack pickup --save <file>               store <file> as this session's wrap note for this folder
                                                  (~/.sunstack/wrap/), stamped with the time and each repo's commit
  sunstack tasks [--all] [--from ID] [--type task|question] [--root DIR] [--days N] [--json]
                                                  open tasks and questions (open until a done reply), with replies;
                                                  with no team in this folder: what this host sent to other hosts
                                                  and its state (queued, at the hub, delivered, refused), newest
                                                  first, the last 7 days (--days N), with a count of the older ones
  sunstack halt "<reason>" | --off                pause the whole team: work in progress saves, nothing new starts
  sunstack tidy <id> | --team | --all [--root DIR]  archive old finished entries by month; creates a missing board

Sessions and messages:
  sunstack team --sessions [--json]               the sessions that hold an agent of this team: name, tool, host, tmux place,
                                                  last contact, resume command. Free sessions are not in it (sunstack sessions)
  sunstack send <id|title|id_task|team/id|pane-id|session-id> "<text>"|--file F [--type task|question|handoff|fyi|done|shutdown]
                [--reply-to MSG] [--from ID --token T] [--nudge|--no-nudge|--wait [--timeout S]] [--op ID] [--follows TASK] [--replaces TASK] [--root DIR] [--json] [--grant ID]
                                                  a task carries a brief: Goal, Scope, Done when, Verify, Report
                                                  (Context, Timebox, Not optional); a brief missing one is refused;
                                                  --follows quotes an earlier task and its replies into the new one
                                                  --replaces names an open task of yours to the same agent that this one replaces
                                                  write a message to the agent's inbox, then type a one-line nudge
                                                  into a live Claude Code or Codex pane of that agent (tmux);
                                                  the result says how the message arrives (delivery, also in --json):
                                                  now (the check line was typed into its pane), next_prompt (stored;
                                                  it shows when someone next types in that session), no_session (it
                                                  waits in the inbox: no session of that agent runs), stored (it
                                                  waits for the recipient's next check); to another host: queued,
                                                  at_hub, and sunstack tasks follows it. A session that does not run
                                                  is refused not_found. From a Claude Code or Codex session, a recipient
                                                  outside its own team and folder that it did not start (another team's
                                                  agent, a session elsewhere, another host) needs --grant <id> that
                                                  covers send (sunstack grant)
  sunstack send <session id> "<text>"|--file F --resume [--near SESSION | --place here|window|team] [--wait | --temp] [--json] [--grant ID]
                                                  for a session that does not run (reach resume): start it again in a
                                                  tmux pane and give it the message, in one step. It says first that
                                                  this starts a paid model session. Place: as reopen places it, or
                                                  --place, or --near (that session's own pane is split, never another
                                                  place). A session with no agent gets the text as drive types a prompt;
                                                  an agent session keeps its identity and gets the message in its
                                                  inbox and the check line. --wait prints the reply; --temp also closes
                                                  the pane it opened once the reply is in and the box is empty (not for
                                                  an agent session), and says closed or why it stays. delivery:
                                                  after_resume, with the pane. Refused unconfirmed when the session
                                                  did not start in the pane (the refusal says what the pane shows):
                                                  the text was not delivered and no message is stored, so send it
                                                  again once the session runs. Refused running when it runs; a session
                                                  that still runs outside tmux is never given a second process. From a
                                                  Claude Code or Codex session it needs a grant that covers resume.
                                                  <host>:<session id> --resume asks another host to do the same in the
                                                  session's folder home there (no --wait, --near or --place:
                                                  sunstack session <host>:<id> --chat reads the reply). With --temp
                                                  that host closes the pane it opened once the reply is in and the
                                                  box is empty (temp: true in --json; a host before it leaves the
                                                  pane and the command says so). Refused unconfirmed: the session
                                                  did not start in the pane that host opened; the refusal says what
                                                  the pane shows (a first screen such as Codex's hook review, else
                                                  the pane's size and that no known screen shows), that the text was
                                                  not delivered, and prints the kill command that closes the pane,
                                                  or with --temp that the pane was closed. It travels as a
                                                  spawn request, so that host accepts it only after its user ran
                                                  sunstack org trust for this host (untrusted, restricted, each with
                                                  the fix; old_version for a host before it)
                                                  --wait (this host, an agent session or a session without an agent
                                                  in a pane): type the check command as drive types a prompt,
                                                  wait for that turn to end and print its reply (600 s by default);
                                                  exit 5 blocked: the session waits at a prompt, answer it there, then
                                                  sunstack drive <session> --resume; exit 5 not_reached: no live pane
  sunstack check <id> --token T [--root DIR]      messages this session may handle (pending, and taken by it)
  sunstack take <id> <msg> --token T              take a message so no other session works on it
  sunstack ack <id> <msg> --token T               archive a handled message
  sunstack check|take|ack --session [<msg>]       the same for a session that works as no agent (its host inbox)
  sunstack whoami [--root DIR]
  sunstack spawn <id|title> [--json] [--tool claude|codex] [--task LABEL] [--note "..."] [--brief FILE] [--place team|here|window|session:NAME [--window-name W] | --near SESSION [--yes]] [--over-cap] [--root DIR]
        [--launcher NAME] [--model M] [--effort LEVEL]  the launcher (limited to the agent's launchers: in role.md, if any); --model and
                                                  --effort go to the CLI through it (no --model when the launcher runs its own model)
                                                  try this pane, its window, then a matching project window before a new one.
                                                  With an unknown caller pane, use a new window in its verified session or the home.
                                                  --near SESSION splits that session's own pane instead (a label, a name or a
                                                  session ID), for agent and free sessions, to the right when the pane is
                                                  wide enough, else below. Exit 1 not_found or no_pane: no such session,
                                                  or it has no live pane; other_server: it runs on another tmux server;
                                                  no_room: its pane is too small to split or its window is zoomed.
                                                  Nothing opens then.
                                                  --place session:NAME opens a new window in the tmux session NAME on
                                                  the server this command runs in, and makes that session when there is
                                                  none; --window-name names the window. For agent and free sessions.
                                                  Refusals: usage (a name other than letters, digits, - and _), reserved
                                                  (ss-...), caller_unknown (not run from a pane inside tmux), other_server
                                                  (a free session off the default server). Nothing opens then.
                                                  Both spawn forms report session:window.pane (--json: where, reason caller_unknown on fallback).
                                                  A different project prefers its own window. Use window and team only for a requested
                                                  place (window: always a new window; team: the team's tmux session
                                                  ss-<team>-<id>, out of sight, also used outside tmux; from an agent session
                                                  they need --yes, which says the user asked for it);
                                                  --brief puts a task in its inbox; refused at max_sessions (sunstack/TEAM, default 6)
                                                  and while the team is halted; the tool defaults to tool: in role.md
  sunstack dismiss <id|id_task>                   ask a session to finish (a shutdown message)
  sunstack kill <id_task|id> [--yes] [--expect SID] close one pane, optionally checking the session ID first
  sunstack kill <session id|name|pane> [--yes] [--grant ID]
                                                  close the pane of any session of this host that works as no agent,
                                                  also one sunstack did not start, and the pane a resume left
                                                  unconfirmed (by session ID). A team's own sessions and free sessions
                                                  win when a name fits both, and --root keeps it inside that team.
                                                  The checks are those of a close for another host (an agent session
                                                  of another team is refused agent_session); a Claude Code or Codex
                                                  session needs a grant that covers resume for the session
  sunstack kill <host>:<session id> --yes [--json] [--grant ID]
                                                  ask another host of the org to close that one session's pane, as
                                                  kill closes one here: at once, whatever it is doing, so unsaved
                                                  work in it is lost. That host runs the checks and answers closed
                                                  with the pane, or closes nothing: not_running, no_pane (in no tmux
                                                  pane it knows), changed (the pane no longer runs that session),
                                                  not_found, agent_session (an agent session ends on its own host:
                                                  sunstack dismiss), each with what changes it. A session that does
                                                  not run: the pane a resume from another host opened for it and could
                                                  not confirm is closed, when there is one. The record stays, so
                                                  it can be resumed again. It travels as a spawn request: untrusted
                                                  or restricted with the fix, old_version for a host before it.
                                                  From a Claude Code or Codex session it needs a grant that covers
                                                  resume for that host. That host logs each close with the asking
                                                  host and session in ~/.sunstack/log/reads.jsonl
  sunstack clean --json                          preview only: the list and the code needed to confirm it
  sunstack clean [--yes --plan <code>]            close agent and free sessions at their prompt over 24h with nothing taken
                                                  or staged, panes sunstack opened whose CLI exited, spawned sessions that
                                                  released their agent, and claims whose pane is closed (one confirmation
                                                  for the list; next shows them); --plan is the code the list printed, and
                                                  refuses if the list changed since; also sunstack kill --idle.
                                                  A session whose command still runs in the background is left
                                                  alone and named, since closing it would end the command
                                                  Outside a team: this folder's free sessions, idle or exited
  sunstack hr                                     staffing facts: load, idle agents, uncovered objectives, gaps,
                                                  unused templates, what the project is made of

Team (run these yourself):
  sunstack init [--refresh]                       create sunstack/ here, the AGENTS.md block and .gitignore line;
                                                  --refresh also updates PROTOCOL.md and README.md to this version
  sunstack hire <title> <name> [--file DRAFT | --from ID]
                                                  add agent <title>.<name> from a template, an approved draft,
                                                  or a colleague's role (used when no template exists)
  sunstack rename <id> <title>.<name>             rename an agent nobody holds, keeping its context
  sunstack fire <id> [--discard]                  delete an agent nobody holds
  sunstack library                                list templates (personal, then built-in)
  sunstack library show <title>                   print a template's role.md
  sunstack library save <id> [--as TITLE] [--force]  save an agent's role.md as a personal template
  sunstack team [--root DIR]                      who is on the team, who holds whom, where
  sunstack ssh                                    shared SSH connections: which aliases share one, open or closed, last check
  sunstack ssh scan | map <host> <alias> | check <alias|host>   read ~/.ssh/config, name an org host's alias, try a login (yours only)
  sunstack ssh start | stop <alias|host> [--yes]  open or close the shared connection (yours only; stop asks first)
  sunstack ssh setup <host> [--os macos|linux] [--user U] [--address A] [--alias N] [--key FILE]
                                                  print the steps to reach a host over SSH (changes nothing)
  sunstack teams [--scan DIR] [--prune] [--json]  teams indexed on this host (~/.sunstack/teams.json)
  sunstack migrate [--host | --scan DIR] [--apply safe|all] [--json]
                                                  what this team (or every indexed team) needs from an older
                                                  version; safe steps run on update and as, the rest on --apply all

Org (every team and Claude Code or Codex session on this host):
  sunstack sessions [--state S[,S]] [--since DATE|--days N] [--folder DIR [--folder-only]] [--tool claude|codex|agy]
                    [--origin cli|app|exec] [--team NAME|--no-team] [--match TEXT] [--host NAME] [--limit N] [--archived]
                    [--reach] [--detail] [--fields A,B] [--group KEY[,KEY] [--all]] [--fresh] [--json]
                                                  every Claude Code and Codex session the CLIs' own records hold on this
                                                  host, running or not, with or without a tmux pane or a team, read only.
                                                  A row is id, tool, host, folder, state, last_active (the record's last
                                                  write, UTC) and name when there is one. --detail adds to each shown
                                                  row, when known: origin, team, agent, pane, title, last_prompt and
                                                  last_reply (one line each, tokens masked), so a question about state
                                                  is answered by one read, with no message and no team; a host before
                                                  it is named under hosts with missing: detail. --reach (also part of
                                                  --detail, and always in sunstack session) says how a message gets to
                                                  each session now: now (a tmux pane Sunstack may type into),
                                                  next_prompt (it runs with no such pane: reach_reason no_pane,
                                                  pane_not_proven, two_panes, background, or hook_not_proven for a
                                                  session started from an app), resume (it does not run) or none
                                                  (archived, no_record, held_no_window, ambiguous_thread), with
                                                  reach_fix: what changes it. --folder DIR keeps the folder and every
                                                  folder below it; --folder-only the exact folder. --match TEXT keeps
                                                  the sessions with the text in their folder, name, team or title
                                                  (plain text, letter case ignored; no prompt is read), and matched
                                                  names the first of those fields that holds it; the caller chooses
                                                  among the hits. --fields picks the fields of a row, from id, name,
                                                  folder, host, tool, origin, state, last_active, reach, team, agent,
                                                  pane, title, last_prompt, last_reply (state brings reason, reach
                                                  brings reach_reason and reach_fix; matched, source_reason and as_of
                                                  stay); in text, one line per row in that order.
                                                  --group KEY[,KEY] answers with one row per group in place of the
                                                  sessions, after the filters: the key values (folder, host, team, tool,
                                                  origin, state, day: the UTC day of last_active), sessions, states
                                                  (the count of each) and last_active. A group by folder also carries
                                                  its host: equal paths on two hosts are two groups; other keys merge
                                                  across hosts. Groups with a pending or active session first, then
                                                  newest activity; only groups active in the last 7 days, with
                                                  older_groups counting the rest: --all shows every group, and --since
                                                  or --days filters the sessions before they are counted. --limit cuts
                                                  the groups. In text a folder stands under the listed folder above it.
                                                  Not with --fields, --detail or --reach. Grouped by working folder,
                                                  newest activity first, 50 rows unless --limit says otherwise (0: all);
                                                  the last line says how many rows the limit cut. --json: a flat list
                                                  with total (before the filters), matched and cut. Subagent threads are
                                                  no rows. Archived Codex threads are left out and counted in the last
                                                  line; --archived lists them (marked archived, with no folder: they are
                                                  stored compressed). The record walk comes first, and the processes of a
                                                  tool are looked at only when the answer can hold one of its sessions,
                                                  so --tool and filters that leave one tool are faster. States, one rule
                                                  each:
                                                    pending      its CLI runs and waits on the user
                                                    active       its CLI runs and is in a turn (a Codex session with no
                                                                 tmux pane also shows active while it waits on an approval)
                                                    idle         its CLI runs and waits at its prompt, also while a
                                                                 command it started still runs in the background
                                                    not_running  its record is on this host and no running CLI holds it
                                                    unknown      it cannot be told; reason is held_no_window (a running Codex
                                                                 process holds the thread's record and no window is proven
                                                                 for it: it may run outside tmux or in the app, or its
                                                                 window closed), ambiguous_thread (the same, and a Codex
                                                                 window in its folder has no proven thread), no_scan,
                                                                 scan_failed or cli_state
                                                  --host NAME lists another host of the org with the same flags and rows,
                                                  --host all every host; host tells the rows apart. The other host answers
                                                  through the hub, to the user and to a Claude or Codex session alike:
                                                  joining the org is the permission, unless its user took peek back
                                                  from this host. When it does not answer, its running sessions come
                                                  from its last snapshot: each row has source_reason (restricted,
                                                  no_answer, old_version) and as_of, and hosts says how many more do
                                                  not run there, or counts_reason when that is unknown (no_counts,
                                                  folder_not_named, match_not_counted). --match and --group run on the
                                                  other host, before its reply is cut to 300 rows or groups. A host
                                                  before one of the newer options is named under hosts with missing:
                                                  below (its rows are of the exact folder only), match (this host
                                                  searched the rows it sent, in the fields they carry) or group (this
                                                  host counted the rows it sent, at most its newest 300).
                                                  Speed: while a connector runs (sunstack hub connect), sessions and
                                                  session take the states from its last look at the processes in place
                                                  of a look of their own, and say so: live_as_of in --json (under hosts
                                                  for another host's answer) and a line in text. The look is used only
                                                  when it began at most 15 seconds ago and after Sunstack last typed
                                                  into, opened or closed a pane, by a connector that still runs on this
                                                  version; --fresh always looks. Only these reads use it: send, drive,
                                                  reopen, resume, spawn, kill and the grant check always look themselves.
                                                  What a record file gave (folder, name, title, last lines, model,
                                                  prompt count) is kept by its path and read again only when the file's
                                                  size or modification time changed. Both are in ~/.sunstack/cache, for
                                                  this user only; a file that cannot be used is ignored and rebuilt
  sunstack events [--host NAME] [--json]          one line per state change of a session on this host and the org's others,
                                                  until stopped: appeared, turn_started, turn_ended (the turn is over,
                                                  which does not say its work succeeded), needs_user, answered, at_prompt
                                                  (pending to idle), gone, unclear (with the reason) and clear; and for a
                                                  host host_lost and host_back, with the reason (no_contact, no_connector,
                                                  no_snapshot, scan_failed_<tool>). A line has the session, tool, host,
                                                  folder, state, the state before (from) and the times of the looks on
                                                  either side of the change (after, at). label is a name Sunstack gave;
                                                  no prompt, reply or title is in it. For every tmux pane, with or without
                                                  a session: pane_opened, pane_closed and pane_moved, with the pane, its
                                                  place (where) and command. While this host's connector runs, what changes
                                                  in tmux shows within a second, whoever changed it, and within two on
                                                  another host: panes, and the state of a session that was typed into or
                                                  closed. Else the sessions are looked at every 10
                                                  seconds (15 with no connector on this host), so a turn or a session that
                                                  starts and ends between two looks is not reported. A Codex session has
                                                  an ID, and so appears, from its first prompt on. Runs of claude -p,
                                                  such as a plugin's helpers, are left out. A change on any host usually
                                                  shows within 15 seconds, and within about 30 on a busy one; a host that
                                                  went away shows after 30 seconds without contact
  sunstack session <id> [--prompts] [--fresh] [--json]
                                                  one session's facts, on request: its row, origin (cli, app, exec), team,
                                                  agent, tmux pane with how it is proven, or pane_reason (not_running,
                                                  no_pane, ambiguous_thread), launcher, model, title, resume command,
                                                  record file with its size, and its subagent threads. --prompts adds the
                                                  prompt count, which reads the whole record. --fresh looks at the
                                                  processes itself (see sessions: live_as_of). <id> is a session ID, the
                                                  start of one (8 characters or more) or a session's name; refused
                                                  not_found, or ambiguous with the sessions that fit as rows (candidates). Read only. <host>:<id> reads a session on another
                                                  host of the org (also with --chat and --transcript), through the hub.
                                                  A Claude or Codex session may ask too; that host records every such
                                                  call, with no text, in ~/.sunstack/log/reads.jsonl. Refused
                                                  restricted when its user took peek back, with the command that
                                                  changes it, who runs it and where (spawn and update on another host:
                                                  untrusted until its user ran sunstack org trust for this host)
  sunstack pair <pane> <thread id> [--json]        state that the Codex window in <pane> shows that thread, for a window
                                                  tmux tree lists as unlisted (ambiguous_thread). Checked: the pane runs
                                                  Codex, the thread is of the pane's folder, and no pane is proven to hold
                                                  it (refused no_cli, other_folder, held, not_found, or proven when the
                                                  pane's thread is already proven). The pairing is shown
                                                  as stated, not verified (pane_proof), names who stated it, and is dropped
                                                  when that CLI exits or a pane's screen contradicts it
  sunstack pair <pane> --clear                    remove the pairing stated for that pane
  sunstack session <id> --chat [--turns N] [--json]
                                                  its last N prompts (10) with their replies, as peek --chat reads them
  sunstack session <id> --transcript [--from N] [--to M] [--json]
                                                  the prompt and reply texts numbered N to M of the whole record (1 is
                                                  the first; the last 200 by default, 200 a call at most), with total.
                                                  Tokens the pane redaction covers are masked in both
  sunstack org [--by team|agent|host] [--attention] [--json] [--refresh] [--closed-days N] [--closed-max N]
                                                  how many things need you, then work by team; --attention:
                                                  what waits on you in every team and host, ranked like next,
                                                  then this host's live grants with the command that ends each
                                                  (--json: tier grant). They are not counted as needing you,
                                                  except one that is not in the log;
                                                  --by agent: people,
                                                  --by host: every session including free ones; other hosts
                                                  of the org follow (--refresh fetches them from the hub first),
                                                  each with what this caller can do with it and what it can do
                                                  here (sessions, session, chat, peek, send, spawn, close, terminal, tmux, update),
                                                  and for each no its reason (restricted, untrusted, no_control, old_version,
                                                  user_only, no_answer, read_only, key_changed, managed) and the command
                                                  that changes it, who runs it and where; --json: hosts, with
                                                  can, cannot (kind, reason, fix), here and understands;
                                                  --closed-days (1-90, default 7) and --closed-max (1-200,
                                                  default 20): how far back and how many rows --json lists as closed
                                                  --json includes project and window_name when known (last window for closed sessions)
  sunstack peek <id_task|label|pane-id> [--lines N]  the end of a session's tmux pane: an agent session, a free session's label, or %12 (read only).
                                                  With --lines, up to 2000, also what scrolled off the screen
  sunstack peek <session> --chat [--turns N] [--json]
                                                  a session's recent prompts and replies from its transcript, open or closed,
                                                  with or without a pane: Claude Code or Codex, by session ID, name or label;
                                                  a turn is a prompt and its replies (default 10)
  sunstack peek <host>:<team>/<agent>[_task]|<host>:<session-id> [--lines N]
                                                  the same on another host that allows it (org allow), at most 50 lines. <host>:%12
                                                  is any pane there; it and a session ID take up to 2000 lines. An
                                                  answer has at most about 150 KB, and says when it left lines out
  sunstack peek <session>|<host>:<session> --follow
                                                  a live view of any pane (a session, or %12), here or on another host that
                                                  allows peek, with its colors; it types nothing and attaches nothing to
                                                  tmux. q or Ctrl-C ends it. For the user in a terminal, never an agent
  sunstack spawn <host>:<team>/<agent> [--tool T] [--task L] [--note "..."] [--brief FILE] [--yes]
  sunstack spawn --free --team <host>:<team> [--dir SUBDIR] | --beside <host>:<session-id> [--tool T] [--name L] [--yes]
                                                  start a session on another host that allows it (org allow), in its team's
                                                  tmux session; it asks first (or --yes), since it starts a paid session
  sunstack launch [list] [--json]                 this host's launchers (how it starts Claude Code or Codex: a command,
                                                  env and options), its defaults, and which one a session started here
                                                  would use and why; names this project uses that this host lacks
                                                  versions of plain CLIs and launchers, when safe to probe
  sunstack launch set NAME --tool claude|codex|agy [--cmd "WORDS"] [--args "WORDS"] [--env "K=V ..."] [--model M | --models "M1,M2"]
                                                  define a launcher on this host (words split on spaces; quote one with spaces); never put secrets in it;
                                                  --model: the model its own command already runs (sessions get no --model);
                                                  --models: the models it runs when given --model; neither: any model
  sunstack launch unset NAME | default claude|codex|agy NAME | use NAME --project
                                                  remove one; make one this host's default (claude/codex: the plain CLI);
                                                  name one in this project's sunstack.json (an agent: launcher: in role.md)
  sunstack grant <session id> --task "<label>" --to <target>[,<target>] --kinds send,drive,resume,layout,run [--for 8h]
                                                  the user's yes to one running session for one task, given in a terminal
                                                  (user-only): inside it that session sends to and drives sessions outside
                                                  its own team and folder, and resumes sessions, without asking again. layout is
                                                  for windows and panes there, run for a command in a new pane. It
                                                  names the grant on each use (--grant <id>). Targets: a session ID, a
                                                  folder (and below), team:<name>, host:<name>, all-hosts. It lasts 8 hours
                                                  (--for, 24h at most) and ends on /clear in that session, when that
                                                  session's process ends, or with grant end; a compaction keeps it, and a
                                                  fork has none. Another host still decides what it accepts. Rule changes,
                                                  org allow, deny, trust and update are in no grant. Closing a session
                                                  has no kind of its own: a grant that covers resume for that session
                                                  covers the close, and the user still confirms it.
                                                  Refusals of a use: no_grant, out_of_scope, expired, each with the line
                                                  that fixes it. The user in a terminal needs no grant
  sunstack grant --ask --task ... --to ... --kinds ...   for the asking session: grants nothing. It records the request
                                                  for 10 minutes and prints the two ways the user says yes: a message
                                                  that is exactly "grant <code>" (any letter case), in that conversation
                                                  or in any other Claude Code or Codex conversation of the user on this
                                                  host (the prompt hook there sees it and makes the grant for the session
                                                  that asked, marked chat, with the session the reply was typed in; its
                                                  answer names the asking session, the scope, the kinds and the end
                                                  time, and the asking session is told at its next prompt), or the
                                                  terminal line above (marked terminal). "grant no" there, or
                                                  "grant no <code>" in any conversation, drops the request. Sunstack
                                                  never types such a reply (drive and send --resume refuse it,
                                                  grant_reply), and a reply that it did enter, in any pane of this host,
                                                  counts for nothing. A wrong or unknown code, an old request, a record
                                                  of entered lines that cannot be read, a prompt a model gave its subagent, and
                                                  a hook call made by the session that asked give no grant.
                                                  Where a question can be asked, it also prints one, with the options
                                                  "Allow (Recommended)" and "Decline", as the exact input of the CLI's
                                                  question tool (Codex: request_user_input_async, only with sunstack
                                                  prompts --codex-picks on; Claude Code: AskUserQuestion, only with
                                                  --claude-picks on; both are off by default). The
                                                  pick of the first option gives the grant (marked pick); Decline drops
                                                  the request. Only the exact question and option count, in the session
                                                  that asked, within 10 minutes: other text, an answer filled in before
                                                  the user saw it, a note added to the pick, Esc, no answer and a
                                                  timeout give none. A scope too long for one question (512 bytes) has
                                                  only the reply and the terminal line.
                                                  A grant guides sessions that follow the rules. It is not a security
                                                  boundary: a process with your account can give a session a grant you
                                                  never gave. It can run sunstack hook by hand with made-up input,
                                                  enter a prompt without Sunstack (tmux send-keys, codex exec resume),
                                                  run the terminal line with the CLI's variables removed, or write a
                                                  grant record by hand. sunstack org --attention lists every live grant
                                                  of this host, and marks one that is not in the log
  sunstack grant [--all] [--json]                 the live grants: session, task, targets, kinds, since, until, uses
                                                  (--all: also the ones that ended in the last 7 days, with why).
                                                  "not in the log": no line in the log gives this grant with this
                                                  session and scope; end it if you did not give it. "the log does not
                                                  go back to its start" and "the log cannot be read" say that
                                                  Sunstack cannot tell. --json: log (logged, not_in_log,
                                                  log_starts_later, log_unreadable)
  sunstack grant end <id>                         end one: the user, or the session that holds it. Every giving, use,
                                                  refusal and ending is a line in ~/.sunstack/log/grants.jsonl, with no text
  sunstack alerts [on|off] [--json]               a notification when a session begins to wait on the user (an approval
                                                  prompt, a menu or a question), once each time, by this host's
                                                  connector, for the sessions of every host of the org. Off by default;
                                                  only the user turns it on or off, in a terminal. It names the session
                                                  (its sunstack name, else its folder's name) and the host, never any text
                                                  of it. None for a pane the user looks at (tmux focus-events on). macOS;
                                                  Linux with notify-send. With no argument: the setting and who waits. on
                                                  prints the two lines for the user's tmux config: it changes no file there
  sunstack alerts count                           for the tmux status line: how many sessions wait, on every host; nothing
                                                  for none, and "?" when no connector has looked for a minute
  sunstack alerts next [--client NAME]            go to the session on this host that has waited longest; from there, to
                                                  the next one. For a session on another host it says which and where
  sunstack web on [--login LOGIN[,LOGIN]] [--port N] [--read-only] [--serve] | on --also LOGIN | off | [--json]
                                                  the web app, for a phone or a browser: what waits on the user on every host of
                                                  the org, each host's tmux windows, a pane's live screen and a session's
                                                  conversation. The user also answers questions, writes to sessions, types into
                                                  a pane where it is shown (no size and no active pane changes for it, and
                                                  that host needs v0.33.0), changes windows, and starts, resumes and ends
                                                  sessions there, unless on with --read-only. This host's connector serves it, on this machine's
                                                  Tailscale addresses only (port 7732). on prints the address to open, whose end is
                                                  a secret. Tailscale says who asks, and only the account that this machine is
                                                  signed in with gets in, or the logins given here (--also adds one); they can
                                                  read everything the app shows and do all of this. With --serve it listens on
                                                  127.0.0.1 instead, for HTTPS through Tailscale Serve, and prints the command for
                                                  that: you run it, once. On another host that needs its control (org trust --control).
                                                  Off by default; only the user turns it on or off, in a terminal. What a
                                                  browser opens is in ~/.sunstack/log/reads.jsonl and what is done there in
                                                  ops.jsonl,
                                                  with the login and no text.
                                                  With no argument: the setting, the address, what keeps it from being served,
                                                  and when it was last asked
  sunstack review [--days N] [--host NAME|all] [--json]
                                                  what does not fit in this host's grant log and operation log, over the
                                                  last 7 days (or N). It reads only, states facts and blocks nothing; exit 0
                                                  with findings too. Every send, spawn, resume, close and terminal that one
                                                  host asks another for is in ~/.sunstack/log/ops.jsonl on both, under one ID: who
                                                  asked (user, agent with its CLI and session, or agent:unknown), the
                                                  target, why it was allowed (user, grant:<id> or reply) and the result,
                                                  never a text. One that cannot be logged is not done (op_log). Rules:
                                                    no_grant       an agent's operation with no grant in the log behind it
                                                    outside_grant  its grant was given to another session, or does not cover
                                                                   that kind or target
                                                    after_end      asked after its grant had ended, by this host's clock
                                                    one_sided      one host has it as done and the other has no line of it;
                                                                   only with --host, which reads the other host's log
                                                    refused_often  5 or more refusals of one caller within an hour
                                                    burst          information: over 20 operations, or over 5 targets, of
                                                                   one caller within a minute; a team's normal work does this
                                                    direct_tmux    information: a tmux command that was not Sunstack's
                                                                   typed into or closed a session's pane: how often,
                                                                   never what. tmux does not say whose it was
                                                  "not checked" (limits in --json) says what a log could not show:
                                                  log_starts_later, not_comparable, or a host that gave no log. The logs
                                                  guide, as the grants do: a process with your account can change them
  sunstack prompts [--codex-hooks on|off|ask] [--claude-folders on|off|ask] [--claude-picks on|off] [--codex-picks on|off]
                                                  whether Codex's hook review is answered, in any tmux pane (on: only
                                                  Sunstack's own hooks are trusted, as trust-own does; other hooks are
                                                  left and "Trust all" is never picked; a resume gets the answer before
                                                  the wait for the session), and Claude Code's folder trust check in a
                                                  team folder, at spawn or reopen;
                                                  ask (the default) leaves them for you and says which pane; you set it.
                                                  --claude-picks, --codex-picks: whether a pick in Claude Code's or
                                                  Codex's question may give a grant (off by default)
  sunstack prompts trust-own <pane> [--json]      at Codex's hook review in that one tmux pane: open "Review hooks", trust
                                                  only the hooks whose source is the Sunstack plugin and whose command is
                                                  Sunstack's own hook command, leave every other hook untrusted, close the
                                                  review, and print each hook as trusted or left with the reason. It never
                                                  presses "trust all". Refused not_hook_review when the pane does not show
                                                  the review, not_codex, changed (the screen was not the expected one:
                                                  nothing more is pressed). It changes no setting. For the case where the
                                                  user asked for it for that pane
  sunstack prompts sweep                          answer Codex's hook review in every tmux pane that shows it now, whoever
                                                  started the session (only with --codex-hooks on; else it lists the panes);
                                                  the hub connector does this every few seconds
  sunstack spawn --free [--json] [--tool claude|codex|agy] [--name LABEL] [--title T] [--note "..."] [--dir DIR | --beside SESSION] [--place P | --near SESSION] [--over-cap]
        [--read-only | --full-auto] [--model M] [--effort low|medium|high|xhigh|max|ultra] [--launcher NAME]
                                                  start a plain session that holds no agent, placed as spawn is, working in the team
                                                  root, in DIR, or in the folder of another session; sunstack kill LABEL closes it.
                                                  --beside takes only the folder of that session; --near places the pane.
                                                  --read-only passes -s read-only to Codex without enabling network access.
                                                  To Claude Code, which has no read-only sandbox, it passes only the tools
                                                  that read (--tools "Read,Glob,Grep,WebFetch,WebSearch" --strict-mcp-config):
                                                  no edit, no write, no shell and no MCP server, so it cannot run commands.
                                                  --full-auto passes -s workspace-write -c sandbox_workspace_write.network_access=true
                                                  to Codex, or acceptEdits to Claude Code. Codex inherits the approval policy.
                                                  agy (Antigravity CLI) takes --full-auto (it accepts edits) and refuses
                                                  --read-only (not_supported): its plan mode can be left. It is started,
                                                  driven, stopped, closed and resumed as the others are, but shows no Sunstack
                                                  messages and works as no agent yet: send and spawn <id> refuse it.
                                                  --model selects the model. Support for --effort depends on the model.
                                                  The pane title is <project>/<label> or --title. Codex /rename is best effort.
  sunstack doing <id> "<line>" --token T [--root DIR]  one line on what this session is doing now ("" clears)
  sunstack name [<session>] <name> [--title T] [--retitle]
                                                  give this session, or another one in a tmux pane, a new name: the task
                                                  label of an agent session (<id>_<name>, titled <project>/<id>:<name>), else a
                                                  label (titled <project>/<name>, or --title as given); the pane title follows.
                                                  --retitle, for this session, once the user picked the name: after this
                                                  turn it also types /rename <title> in this session's own pane, once, only
                                                  with the pane proven and its input box empty, for at most 2 minutes
  sunstack drive <session> "<prompt>" | --file F [--grant ID]
                                                  (--grant: from a Claude Code or Codex session, a target outside its own
                                                  team and folder that it did not start needs a grant that covers drive)
                                                  give a session that works as no agent a prompt, wait for its turn to end and
                                                  print the reply (from its transcript); --file - reads the prompt from stdin
      [--no-wait] [--timeout SECONDS] [--json]    --no-wait returns once the session took the prompt; the wait is 600 s by default
  sunstack drive <session> --wait|--reply|--cancel  wait for the running turn and print its reply; print the last reply again;
                                                  stop the running turn. Exit 5: the turn has not ended (timeout, blocked at a
                                                  menu, interrupted); exit 4: the session is in a turn, or holds a draft
                                                  --cancel presses Esc (twice in an input box with vim keys, which it
                                                  leaves in insert mode). When the CLI puts the stopped turn's prompt back
                                                  into the box and it reads back exactly the line drive entered, with
                                                  nothing in the box before, drive takes it out; any other text stays
                                                  After not_accepted, retry the same prompt or use --resume to submit only an exact match.
  sunstack drive <session> --command "/<line>"    type one built-in slash command line (such as /rename demo) as it is and
                                                  press Enter once; no reply is waited for. Prints sent once the line left
                                                  the input box, and whether the command started a turn within 3 seconds
                                                  (turn: started or none in --json): a turn it started is waited for with
                                                  --wait and stopped with --cancel, and a prompt during it is refused busy,
                                                  as for a typed prompt; exit 5 blocked "the command was sent", with the screen's
                                                  last lines and status blocked in --json, when a menu or dialog shows
                                                  afterwards (blocked "nothing was sent": a block was in the way before
                                                  Enter); exit 4 not_exact when the completion menu would run another
                                                  command: Enter is not pressed and drive takes its own line out of the
                                                  box again ("nothing was left in the input box"; else the message says
                                                  the line stays or the removal is unconfirmed, and --resume tries the
                                                  removal again; other commands report that line as held_prompt). After a command other than /rename, a Codex pane's
                                                  thread recorded by a prompt is dropped
  sunstack drive <session> --resume [--timeout S]  after exit 5 blocked: wait (300 s by default) until the user has answered,
                                                  then send the held prompt, press Enter on it, or follow its turn, and print
                                                  the reply; exit 5 still_blocked when it still waits, so remind the user
  sunstack wait <session> [--timeout S]           wait until a session (an agent session too) no longer waits at a menu,
                                                  approval prompt or trust screen. Sends no work prompt. Honors prior trust settings.
  sunstack wait <session>... --for S[,S] [--any|--all] [--timeout S] [--json]
                                                  wait until all the sessions (--any: one of them) are in one of the
                                                  states pending, active, idle, not_running (see sessions). A session is
                                                  an ID, an agent session's name, a label, a pane, or <host>:<session>. It
                                                  returns at once when they already are. idle says the turn ended or none
                                                  ran, not that work succeeded. Exit 0 reached; exit 5 with the reason
                                                  when the wait ended without it: timeout (300 s, at most 86400),
                                                  not_running (a session stopped), unknown (its state cannot be told) or
                                                  host_lost (its host cannot be seen; the states are the last known).
                                                  --json: result, and per session state, reached, changed (during the
                                                  wait), its last event and at, the time of the look the state is from.
                                                  It reads only: it types nothing and answers no screen
  sunstack reopen --lost [--yes]                 preview lost agent sessions on this server, or resume them with --yes
  sunstack reopen <session-id> [--place P | --pane %N | --near SESSION] [--launcher NAME] [--json] [--grant ID]
                                                  resume at its recorded tmux location when possible (else near this pane;
                                                  outside tmux its team's tmux session), so messages wake it at once (exit it where it ran first);
                                                  --pane: in that pane of this host's tmux, when it is at its shell with nothing else running;
                                                  with the launcher spawn would pick (its agent's, the project's, the host default), or NAME;
                                                  --near: split that session's own pane, as spawn --near does. It starts a paid
                                                  model session and says so; from a Claude Code or Codex session it needs a
                                                  grant that covers resume (--grant), the user in a terminal needs none
  sunstack attach <session>                       go to a session's tmux pane: an agent session's name, any session's ID or label,
                                                  or a pane (%12)
  sunstack attach <host>:<session> [--via stream|ssh] [--here]
                                                  that host's own tmux in this terminal, at that session's pane, whatever
                                                  runs in it: windows, splits, copy mode, mouse and every key work as there.
                                                  Detach (prefix d) leaves; what runs there goes on. For the user in a
                                                  terminal, never an agent, and only when that host's user gave control:
                                                  sunstack org trust <this host> --control, there. Inside tmux it opens a
                                                  window of its own (--here: in this pane), where the prefix key goes to the
                                                  outer tmux first, so press it twice for the inner one.
                                                  It goes through the hub, encrypted from host to host. SSH takes over only
                                                  when that cannot open: an old version there or on the hub, no connector
                                                  there, the hub unreachable, or a managed host. It then needs an alias
                                                  (sunstack ssh map). Never after a refusal. The way (path) and why are shown
                                                  when it opens and closes; --via picks one. A connection that is lost is
                                                  noticed within 30 seconds and tried again for 60, at the same pane; keys
                                                  typed meanwhile are dropped. Someone who is attached there keeps their
                                                  window size. Else the windows take yours, and get theirs back when the last
                                                  remote viewer has left. Two viewers of one tmux session see the same
                                                  window. Each terminal is in log/ops.jsonl on both hosts (over SSH: on this
                                                  one), with its time and how many bytes were typed, never what
  sunstack tmux tree [--sessions | --by project] [--host HOST] [--json]
                                                  every pane by tmux session and window, with the session in it; --sessions: only
                                                  those with a session; --by project: the sessions by project. Sessions without a
                                                  pane are listed separately. A pane that is closed or hidden is under Hidden panes

                                                  Any pane, with or without a session, here and with <host>: on another host of the
                                                  org that gave this one control (there: sunstack org trust <this host> --control).
                                                  A pane is %12 or a session; a window is session:index, a unique name, @ID or a
                                                  pane in it. Each acts at once and has --json. With the same name, a host comes
                                                  before a tmux session. An agent is free where every pane it changes is in its
                                                  team, in its folder or made by it. Elsewhere it needs --grant with the kind
                                                  layout (run: run), on another host always. It closes only panes it made
  sunstack tmux new-session <name> [--dir DIR] [--name WINDOW]
  sunstack tmux new-window <tmux session> [--dir DIR] [--name NAME] [--focus]
  sunstack tmux split <pane> [--right|--left|--above|--below] [--size N|N%] [--dir DIR] [--focus]
  sunstack tmux resize <pane> [--width N|N%] [--height N|N%]
  sunstack tmux zoom <pane> [--on|--off]
                                                  without a switch: the other one
  sunstack tmux swap <pane> <pane>
  sunstack tmux rename-session <tmux session> <name>
  sunstack tmux close <pane|window> [--for 10m] [--now [--yes]]
                                                  out of sight at once; its program goes on until the time is over (10 minutes, 24h
                                                  at most), and undo brings it back to its place. --now ends it with no undo, and asks
  sunstack tmux hide <pane|window>
                                                  the same with no time limit
  sunstack tmux undo [<pane>]
                                                  brings back a closed or hidden pane; without a pane, the last one closed
  sunstack tmux hidden [--host HOST] [--json]
                                                  what is closed or hidden, by whom and until when
  sunstack run [--on PANE] [--right|--left|--above|--below|--new-window] [--size N] [--name N] [--dir DIR] [--wait [--timeout S] [--close]] [--lines N] [--json] -- <command>
                                                  a command in a new pane, beside this one or --on. Several words run as typed, one
                                                  quoted word is a line for your shell. The pane stays when it ends. --wait: prints its
                                                  last lines (20, or --lines) and ends with its exit code; still running after --timeout:
                                                  exit 5; no exit code to be had: exit 1 exit_unknown. --close closes the pane after
                                                  exit code 0. The command is in no log
  sunstack run --result <pane> [--lines N] [--json]
                                                  the last lines and the exit code of a command that was started before

                                                  These preview first and ask, or take --yes:
  sunstack tmux goto <session|pane>              focus it; on another host: make it the current one there
  sunstack tmux rename-window <window> <name>     rename a window, disabling automatic-rename there
  sunstack tmux layout <window> --layout tiled|rows|columns|main-left|main-right|main-top|main-bottom
                                                  apply a layout, with personal terminal approval for mixed windows
  sunstack tmux move <session|pane> --to <window>|--new-window
                                                  move the live pane without restarting it
  sunstack tmux gather <project> --into window|session [--new-window]
                                                  already shared windows stay together, including mixed ones
                                                  --new-window explicitly separates workers with --into window
  sunstack tmux open <project> [--agent ID] [--tool TOOL] [--launcher NAME] | --resume SESSION_ID
                                                  focus an open workspace, resume a session or start one
  sunstack tmux restore-session <session>         resume a lost claim in its remembered window
                                                  All seven actions accept --json, --plan ID and --yes. Preview first.
                                                  The first four also take --grant, and <host>: for another host
  sunstack tmux popup [--icons]                   Activity in a floating window, as in the web app: the sessions that wait for you
                                                  with their questions, then all others by host, project and tmux window
                                                  enter opens a session in the popup, to read and to type: ctrl+] goes back.
                                                  Nothing opens or moves in your own tmux. . opens the actions, tab the
                                                  whole dashboard, esc closes. --icons: Nerd Font signs. When the last reply of an
                                                  idle session here ends with options, the actions have them: one is written
                                                  into its input box, and you press enter there
  sunstack tmux install [--recover] [--icons] [--yes]
                                                  bind prefix F to the popup, optionally recover claimed sessions on first attach. Writes
                                                  ~/.config/sunstack/sunstack.tmux and sources it from your tmux config
  sunstack tmux save <file>                       redact claim tokens and save session IDs beside a tmux-resurrect layout, without
                                                  the closed and hidden panes
  sunstack tmux restore <file>                    resume those IDs at their saved positions in idle shells in the same folders
                                                  Add both lines to your tmux config to enable these hooks:
                                                  set -g @resurrect-hook-post-save-layout 'sunstack tmux save'
                                                  set -g @resurrect-hook-post-restore-all 'sunstack tmux restore "$(last_resurrect_file)"'
  sunstack log [--id ID] [--follow]               the event log
  sunstack inbox <id>                             pending messages, read only
  sunstack pillar <id> | --team                   effective pillars with their source
  sunstack health                                 project, install, tmux and per-launcher version checks
  sunstack usage [--since 7d|DATE] [--sessions] [--json]
                                                  local totals in UTC, with automatic reviews counted separately
                                                  --sessions adds work session names and context. JSON keeps exact counts
  sunstack issue "<text>" [--code C]              note what went wrong in this host's issue log (no bodies or secrets)
  sunstack issues [--since 7d|DATE|triaged] [--code C] [--json] | --triaged [--upto AT]
                                                  this host's issue log grouped by code: count, last time, commands, last message;
                                                  --triaged marks it read up to AT, the newest entry read (the issues skill)
  sunstack tui                                    dashboard: every session on this host and its org, by host, folder and role
                                                  (also: bare sunstack); runs sunstack-dashboard, installed beside sunstack

Hosts (an org: several hosts connected through one hub, over Tailscale):
  sunstack org join <hub> --code CODE             join the org whose hub is there (a Tailscale name or address)
  sunstack org leave                              leave it; join, leave and trust are user-only
  sunstack org keys                               this host's key fingerprint and the ones it trusts
  sunstack org trust <host>                       accept a host for spawn and update here, once per host that joined
                                                  after this one (compare fingerprints first: sunstack org keys); also
                                                  accepts a host's changed key
  sunstack org trust <host> --control|--no-control  let that host's user open a terminal here (sunstack attach
                                                  <this host>:<session> there), or take it back, which ends an open one. It
                                                  is a permission of its own, off for every host until you give it, also for
                                                  hosts trusted before. It allows everything you can do at this host's
                                                  tmux: see and type in every pane, start and end programs and answer any
                                                  prompt. Never for an agent, and no grant covers it. A changed key ends it
  sunstack org allow [<host> peek|spawn|update…]   joining the org is the permission: every host of it may peek on the
                                                  others with nothing set (a pane's end, the session list, a session's
                                                  facts, prompts and replies), and send messages. spawn and update are
                                                  accepted from a host after one sunstack org trust <host> here (hosts
                                                  known before this version are trusted). allow adds a kind for one
                                                  host. No host: what holds here, and the hosts set apart
  sunstack org deny <host> peek|spawn|update…      take a kind back from one host. Its entry stays and holds exactly
                                                  what is left; allow adds to it
  sunstack org deny <host> spawn|peek --agents    remove a stored agent grant listed by org allow. Agent grants are inactive.
                                                  Only the user can change host or agent grants.
  sunstack org update <host>|--all [--yes]        update sunstack on another host that allows it (org allow), or on every
                                                  host that is behind; it restarts the host's connector
  sunstack send <host>:<team>/<agent>[_task]|<host>:<session-id> "<text>"
                                                  a message to another host, through the hub
  sunstack hub init <org name>                    make this host the hub of a new org
  sunstack hub invite [--read-only]               a one-time join code for another host (10 minutes)
  sunstack hub revoke <name>                      remove a host; its connections end; init, invite, revoke are user-only
  sunstack hub manage <name> --ssh <alias>        add a managed host the hub pulls over SSH (user only)
  sunstack hub held [--release ID|--drop ID]      mail held from managed hosts (user only)
  sunstack org managed --org ID --org-name NAME --hub ID --hub-key KEY
                                                  make this host a managed host (the line hub manage prints)
  sunstack hub hosts [--json]                     the hosts of the org, on the hub
  sunstack hub connect [--install|--uninstall]    keep one connection to the hub open (--install: as a service)

Setup:
  sunstack install [--claude] [--codex] [--yes]   install the plugin (both CLIs found on PATH by default)
  sunstack update [--claude] [--codex]            update this binary and the plugin
  sunstack uninstall [--claude] [--codex] [--yes] remove the plugin and the permission rule
  sunstack version                                print CLI and protocol versions

Exit codes: 0 ok, 1 error, 2 usage or missing_arguments, 3 snapshot mismatch, 4 claim problem,
5 waiting, blocked, interrupted or unconfirmed. Check the reason before retrying. Never resend an unconfirmed prompt.
`

func main() {
	hub.Version = version
	core.IssueVersion = version
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

// args splits positional arguments from --flags. valued lists flags that take
// a value; any other known flag is a switch.
type args struct {
	pos   []string
	flags map[string]string
}

func parse(in []string, valued, switches string) (*args, error) {
	a := &args{flags: map[string]string{}}
	isIn := func(list, name string) bool {
		for _, x := range strings.Fields(list) {
			if x == name {
				return true
			}
		}
		return false
	}
	for i := 0; i < len(in); i++ {
		s := in[i]
		if s == "--" { // everything after it is text, whatever it starts with
			a.pos = append(a.pos, in[i+1:]...)
			break
		}
		// Only --name and --name=value are options: a text that starts
		// with dashes (a separator line, a quoted list) stays text.
		if !flagRe.MatchString(s) {
			a.pos = append(a.pos, s)
			continue
		}
		name, val, eq := strings.Cut(strings.TrimPrefix(s, "--"), "=")
		switch {
		case isIn(valued, name):
			if !eq {
				// The next word is the value, unless it is another option
				// of this command: then the value was left out.
				if i+1 >= len(in) || isFlagOf(in[i+1], valued+" "+switches, isIn) {
					return nil, &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "--" + name + " needs a value"}
				}
				val = in[i+1]
				i++
			}
			a.flags[name] = val
		case isIn(switches, name):
			if eq {
				return nil, &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "--" + name + " takes no value"}
			}
			a.flags[name] = "1"
		default:
			return nil, &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "unknown option: --" + name + " (text that starts with -- goes after a lone --)"}
		}
	}
	return a, nil
}

var flagRe = regexp.MustCompile(`^--[A-Za-z][A-Za-z0-9_-]*(=.*)?$`)

func isFlagOf(s, known string, isIn func(list, name string) bool) bool {
	return flagRe.MatchString(s) && !strings.Contains(s, "=") && isIn(known, strings.TrimPrefix(s, "--"))
}

func (a *args) has(name string) bool { _, ok := a.flags[name]; return ok }

// atMost rejects surplus positional arguments, so a mistyped command never
// silently does less than asked.
func (a *args) atMost(n int, cmd string) error {
	if len(a.pos) > n {
		return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: fmt.Sprintf("too many arguments for %s: %s%s (see sunstack help)", cmd, strings.Join(a.pos[n:], " "), quoteHint[cmd])}
	}
	return nil
}

// quoteHint is the likely cause of a surplus argument, per command.
var quoteHint = map[string]string{
	"send":   "; quote the text as one argument, or pass it with --file",
	"doing":  "; quote the line as one argument",
	"direct": "; quote the text as one argument",
	"answer": "; quote the answer as one argument",
	"issue":  "; quote the note as one argument",
	"tasks":  "; another agent's tasks: --from ID",
}

var askKeyRe = regexp.MustCompile(`^Q[0-9]+$`)

// readBody reads a message body or brief from a file.
func readBody(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", &core.Error{Code: core.ExitFail, Reason: "not_found", Msg: fmt.Sprintf("cannot read %s: %v", path, err)}
	}
	return string(b), nil
}

// tmuxSocket is the server socket from $TMUX ("socket,pid,session").
func tmuxSocket() string {
	if t := os.Getenv("TMUX"); t != "" {
		return strings.SplitN(t, ",", 2)[0]
	}
	return core.CallerByProcess().Socket
}

// tmuxPane is the caller's pane: $TMUX_PANE, or for a Codex session whose
// shell drops the tmux variables, the pane its terminal is in.
func tmuxPane() string {
	if p := os.Getenv("TMUX_PANE"); p != "" {
		return p
	}
	return core.CallerByProcess().Pane
}

// tmuxServer is the tmux server's process ID, the second field of $TMUX. It
// tells a restarted server (whose pane IDs start over) from the one a claim
// was made on.
func tmuxServer() string {
	if f := strings.Split(os.Getenv("TMUX"), ","); len(f) >= 2 {
		return f[1]
	}
	return core.CallerByProcess().Server
}

// skillOnly names the plugin's skills that have no command of their own.
var skillOnly = map[string]bool{"ask": true, "save": true, "wrap": true, "verify": true, "formal-verify": true, "no-shortcuts": true}

func missing(what string) error {
	return &core.Error{Code: core.ExitUsage, Reason: "missing_arguments", Msg: "missing " + what, Stdout: "missing_arguments: " + what + "\n"}
}

// teamFile picks the team target: PILLARS.md by default, or BOARD.md.
func teamFile(pos []string) string {
	if len(pos) > 0 {
		return pos[0]
	}
	return "PILLARS.md"
}

// detectTool names the calling CLI and its session, for the commands that
// work with that session: a CLI Sunstack supports.
func detectTool() (tool, session string) {
	if c := core.CallerCLI(); core.CLISupported(c.Tool) {
		return c.Tool, c.Session
	}
	return "", ""
}

func run(argv []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(argv) == 0 {
		// A bare `sunstack` in a terminal opens the dashboard.
		if setup.IsTerminal(os.Stdout) {
			if err := dashboard(false); err != nil {
				core.RecordIssue(core.IssueEntry{Source: "cli", Cmd: "tui", Code: "error", Exit: core.ExitFail})
				fmt.Fprintf(stderr, "sunstack: error: %v\n", err)
				return core.ExitFail
			}
			return 0
		}
	}
	if len(argv) == 0 || argv[0] == "help" || argv[0] == "--help" || argv[0] == "-h" {
		if len(argv) > 1 && argv[1] == "all" {
			fmt.Fprint(stdout, usage)
		} else if h := ""; len(argv) > 1 && argv[0] == "help" {
			if h = cmdUsage(argv[1]); h == "" {
				h = shortUsage
			}
			fmt.Fprint(stdout, h)
		} else {
			fmt.Fprint(stdout, shortUsage)
		}
		return 0
	}
	if len(argv) > 1 && (argv[1] == "--help" || argv[1] == "-h") {
		if h := cmdUsage(argv[0]); h != "" {
			fmt.Fprint(stdout, h)
		} else {
			fmt.Fprint(stdout, shortUsage)
		}
		return 0
	}
	err := dispatch(argv[0], argv[1:], stdin, stdout, stderr)
	if err == nil {
		return 0
	}
	// Code, exit, command and the message cleaned of tokens and paths:
	// error messages quote arguments, tokens and file names (§26.1).
	is := core.IssueEntry{Source: "cli", Cmd: argv[0], Code: "error", Exit: core.ExitFail}
	var ce *core.Error
	if errors.As(err, &ce) {
		is.Code, is.Exit, is.Msg = ce.Reason, ce.Code, core.IssueText(ce.Msg, argv[1:])
		if strings.HasPrefix(ce.Msg, "unknown command: ") {
			is.Cmd = "" // whatever was typed there
		}
	}
	root := ""
	for i, a := range argv[:len(argv)-1] {
		if a == "--root" {
			root = argv[i+1] // the team the command was aimed at
		}
	}
	if p, perr := core.FindProject(root); perr == nil {
		is.Team = filepath.Base(p.Root)
	}
	// A bare as or hire answers with the list to choose from: that is how
	// the skills ask for it, not a mistake to count.
	// A turn that has not ended yet is no failure of sunstack (§47).
	if (ce == nil || ce.Reason != "missing_arguments" || strings.Count(ce.Stdout, "\n") < 2) && (ce == nil || ce.Code != core.ExitWait && ce.Reason != "exit_code") {
		core.RecordIssue(is)
	}
	if ce != nil {
		fmt.Fprint(stdout, ce.Stdout)
		fmt.Fprintf(stderr, "sunstack: %s: %s\n", ce.Reason, ce.Msg)
		// The syntax with every usage error, so a caller need not guess (§29).
		if ce.Reason == "usage" || ce.Reason == "missing_arguments" {
			if h := cmdUsage(argv[0]); h != "" && !strings.Contains(ce.Msg, h) {
				fmt.Fprint(stderr, "usage:\n"+h)
			}
		}
		return ce.Code
	}
	fmt.Fprintf(stderr, "sunstack: error: %v\n", err)
	return core.ExitFail
}

// cmdUsage is cmd's entries in help all: each line naming it (alone or in a
// check|take|ack list), with its indented continuation lines. hub has its own.
func cmdUsage(cmd string) string {
	if cmd == "hub" {
		return hubUsage
	}
	var b strings.Builder
	in := false
	for _, l := range strings.Split(usage, "\n") {
		if strings.HasPrefix(l, "  sunstack ") {
			in = false
			if f := strings.Fields(l); len(f) > 1 {
				for _, c := range strings.Split(f[1], "|") {
					in = in || c == cmd
				}
			}
		} else if !strings.HasPrefix(l, "   ") {
			in = false
		}
		if in {
			b.WriteString(l + "\n")
		}
	}
	return b.String()
}

func dispatch(cmd string, rest []string, stdin io.Reader, stdout, stderr io.Writer) error {
	switch cmd {
	case "version", "--version":
		fmt.Fprintf(stdout, "sunstack %s\nprotocol: %d\n", version, core.ProtocolVersion)
		return nil

	case "as":
		a, err := parse(rest, "root token expect tool task", "takeover join")
		if err == nil {
			err = a.atMost(1, "as")
		}
		if err != nil {
			return err
		}
		p, err := core.FindProject(a.flags["root"])
		if err != nil {
			return err
		}
		tool, session := detectTool()
		if a.has("tool") {
			tool = a.flags["tool"]
		}
		arg := ""
		if len(a.pos) > 0 {
			arg = a.pos[0]
		}
		r, err := p.As(core.AsOptions{
			Arg: arg, Tool: tool, Token: a.flags["token"], Takeover: a.has("takeover"),
			Expect: a.flags["expect"], Pane: tmuxPane(), Socket: tmuxSocket(), Server: tmuxServer(), Session: session,
			Join: a.has("join"), Task: a.flags["task"],
		})
		if err != nil {
			return err
		}
		if h := p.HaltLine(); h != "" {
			fmt.Fprintf(stdout, "===== %s =====\n", h)
		}
		fmt.Fprint(stdout, p.Bundle(r))
		// Only the user can retitle the CLI session: say how, when its
		// title is not the one Sunstack gives it.
		if text, do, ok := renameStep(tool, session, core.Title(p.Slug(), r.ID, r.Task)); ok {
			fmt.Fprintf(stdout, "\n===== rename =====\n%s\nthe user renames it: %s\n", text, do)
		}
		fmt.Fprint(stdout, migrateNote(p))
		return nil

	case "snapshot":
		a, err := parse(rest, "root token", "team")
		if err != nil {
			return err
		}
		if a.has("team") {
			if err := a.atMost(1, "snapshot --team"); err != nil {
				return err
			}
			a.pos = []string{core.TeamID, teamFile(a.pos)}
		}
		if err := a.atMost(2, "snapshot"); err != nil {
			return err
		}
		if len(a.pos) < 2 {
			return missing("id target")
		}
		p, err := core.FindProject(a.flags["root"])
		if err != nil {
			return err
		}
		out, err := p.Snapshot(a.pos[0], a.pos[1], a.flags["token"])
		if err != nil {
			return err
		}
		fmt.Fprint(stdout, out)
		// On stderr, so the snapshot's format stays as skills read it.
		if a.pos[1] == "board.md" || (a.pos[0] == core.TeamID && a.pos[1] == "BOARD.md") {
			if k := p.NextKeys(a.pos[0]); k != "" {
				fmt.Fprintf(stderr, "next keys: %s\n", k)
			}
		}
		return nil

	case "commit":
		a, err := parse(rest, "root token", "delete")
		if err != nil {
			return err
		}
		o := core.CommitOptions{Token: a.flags["token"], Delete: a.has("delete")}
		need := 4
		if o.Delete {
			need = 3
		}
		if err := a.atMost(need, "commit"); err != nil {
			return err
		}
		if len(a.pos) < need {
			if o.Delete {
				return missing("id target checksum")
			}
			return missing("id target candidate checksum")
		}
		o.ID, o.Rel = a.pos[0], a.pos[1]
		if o.Delete {
			o.Sum = a.pos[2]
		} else {
			o.Candidate, o.Sum = a.pos[2], a.pos[3]
		}
		p, err := core.FindProject(a.flags["root"])
		if err != nil {
			return err
		}
		if err := p.Commit(o); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "sunstack: committed %s/%s\n", o.ID, o.Rel)
		return nil

	case "amend":
		a, err := parse(rest, "root summary", "team")
		if err != nil {
			return err
		}
		if a.has("team") {
			// amend --team [BOARD.md|PILLARS.md] <candidate> <checksum>
			file := "PILLARS.md"
			if len(a.pos) == 3 {
				file, a.pos = a.pos[0], a.pos[1:]
			}
			a.pos = append([]string{core.TeamID, file}, a.pos...)
		}
		if err := a.atMost(4, "amend"); err != nil {
			return err
		}
		if len(a.pos) < 4 {
			return missing("target candidate checksum")
		}
		p, err := core.FindProject(a.flags["root"])
		if err != nil {
			return err
		}
		o := core.AmendOptions{ID: a.pos[0], Rel: a.pos[1], Candidate: a.pos[2], Sum: a.pos[3], Summary: a.flags["summary"]}
		if err := p.Amend(o); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "sunstack: amended %s\n", strings.TrimPrefix(o.ID+"/"+o.Rel, core.TeamID+"/"))
		return nil

	case "release":
		a, err := parse(rest, "root token", "stale")
		if err == nil {
			err = a.atMost(1, "release")
		}
		if err != nil {
			return err
		}
		if len(a.pos) < 1 {
			return missing("id")
		}
		p, err := core.FindProject(a.flags["root"])
		if err != nil {
			return err
		}
		if a.has("stale") {
			dropped, err := p.ReleaseStale(a.pos[0])
			if err != nil {
				return err
			}
			if len(dropped) == 0 {
				fmt.Fprintln(stdout, "sunstack: no session with a confirmed closed pane")
			}
			for _, d := range dropped {
				fmt.Fprintf(stdout, "sunstack: released %s (its pane is closed)\n", d)
			}
			return nil
		}
		_, session := detectTool()
		if err := p.ReleaseSession(a.pos[0], a.flags["token"], session); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "sunstack: released %s\n", a.pos[0])
		return nil

	case "init":
		a, err := parse(rest, "", "refresh")
		if err == nil {
			err = a.atMost(1, "init")
		}
		if err != nil {
			return err
		}
		dir := "."
		if len(a.pos) > 0 {
			dir = a.pos[0]
		}
		done, err := core.Init(dir, a.has("refresh"))
		if err != nil {
			return err
		}
		if p, err := core.FindProject(dir); err == nil {
			_ = p.Register()
		}
		if len(done) == 0 {
			done = []string{"already initialized; nothing to change"}
		}
		for _, d := range done {
			fmt.Fprintln(stdout, d)
		}
		return nil

	case "hire":
		a, err := parse(rest, "root file from", "")
		if err == nil {
			err = a.atMost(2, "hire")
		}
		if err != nil {
			return err
		}
		p, err := core.FindProject(a.flags["root"])
		if err != nil {
			return err
		}
		o := core.HireOptions{File: a.flags["file"], From: a.flags["from"]}
		if len(a.pos) > 0 {
			o.Title = a.pos[0]
		}
		if len(a.pos) > 1 {
			o.Name = a.pos[1]
		}
		id, err := p.Hire(o)
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "sunstack: hired %s (sunstack/%s/)\n", id, id)
		if cli := core.CLIName(id); cli != "" {
			fmt.Fprintf(stdout, "note: %s is named after the %s CLI, but any agent can run in Claude Code or Codex; a name for its role or work reads better (sunstack rename %s <title>.<name>)\n", id, cli, id)
		}
		return nil

	case "fire":
		a, err := parse(rest, "root", "discard")
		if err == nil {
			err = a.atMost(1, "fire")
		}
		if err != nil {
			return err
		}
		if len(a.pos) < 1 {
			return missing("id")
		}
		p, err := core.FindProject(a.flags["root"])
		if err != nil {
			return err
		}
		if err := p.Fire(a.pos[0], a.has("discard")); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "sunstack: fired %s\n", a.pos[0])
		return nil

	case "rename":
		a, err := parse(rest, "root", "")
		if err == nil {
			err = a.atMost(2, "rename")
		}
		if err != nil {
			return err
		}
		if len(a.pos) < 2 {
			return missing("id and new id")
		}
		p, err := core.FindProject(a.flags["root"])
		if err != nil {
			return err
		}
		if err := p.Rename(a.pos[0], a.pos[1]); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "sunstack: renamed %s to %s (commit the move under sunstack/)\n", a.pos[0], a.pos[1])
		return nil

	case "library":
		a, err := parse(rest, "root as", "force")
		if err == nil {
			err = a.atMost(2, "library")
		}
		if err != nil {
			return err
		}
		if len(a.pos) == 0 {
			for _, e := range core.Library() {
				fmt.Fprintf(stdout, "%-20s %-9s %s\n", e.Title, e.Source, e.Summary)
			}
			return nil
		}
		if a.pos[0] == "show" {
			if len(a.pos) < 2 {
				return missing("title")
			}
			b, src, ok := core.Template(a.pos[1])
			if !ok {
				return &core.Error{Code: core.ExitFail, Reason: "not_found", Msg: "no template " + a.pos[1]}
			}
			fmt.Fprintf(stdout, "source: %s\n----- role.md -----\n%s", src, b)
			return nil
		}
		if a.pos[0] != "save" {
			return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "sunstack library [show <title> | save <id> [--as TITLE]]"}
		}
		if len(a.pos) < 2 {
			return missing("id")
		}
		p, err := core.FindProject(a.flags["root"])
		if err != nil {
			return err
		}
		dest, err := p.LibrarySave(a.pos[1], a.flags["as"], a.has("force"))
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "sunstack: saved %s\n", dest)
		return nil

	case "team", "log", "inbox", "pillar":
		if cmd == "team" && slices.Contains(rest, "--sessions") {
			return dispatch("team --sessions", slices.DeleteFunc(slices.Clone(rest), func(s string) bool { return s == "--sessions" }), stdin, stdout, stderr)
		}
		a, err := parse(rest, "root id", "follow team")
		if err != nil {
			return err
		}
		if cmd == "team" || cmd == "log" {
			err = a.atMost(0, cmd)
		} else if cmd == "inbox" {
			err = a.atMost(1, cmd)
		}
		if err != nil {
			return err
		}
		p, err := core.FindProject(a.flags["root"])
		if err != nil {
			return err
		}
		switch cmd {
		case "team":
			fmt.Fprint(stdout, p.TeamText())
		case "log":
			return followLog(p, a.flags["id"], a.has("follow"), stdout)
		case "inbox":
			if len(a.pos) < 1 {
				return missing("id")
			}
			if !p.HasAgent(a.pos[0]) {
				return &core.Error{Code: core.ExitFail, Reason: "not_found", Msg: "no agent " + a.pos[0]}
			}
			entries := p.Inbox(a.pos[0])
			if len(entries) == 0 {
				fmt.Fprintf(stdout, "%s has no pending messages\n", a.pos[0])
			}
			for _, e := range entries {
				fmt.Fprintf(stdout, "%s  %-8s from %-16s %s  %s\n", e.At, e.Type, e.From, e.File, e.State)
			}
		case "pillar":
			if n := len(a.pos); n > 1 || (a.has("team") && n > 0) {
				return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "pillar only shows pillars; a change is proposed to the user and written with sunstack amend (see the save skill)"}
			}
			id := core.TeamID
			if !a.has("team") {
				if len(a.pos) < 1 {
					return missing("id")
				}
				id = a.pos[0]
			}
			out, err := p.Pillars(id)
			if err != nil {
				return err
			}
			fmt.Fprint(stdout, out)
		}
		return nil

	case "board":
		a, err := parse(rest, "root", "")
		if err == nil {
			err = a.atMost(1, "board")
		}
		if err != nil {
			return err
		}
		p, err := core.FindProject(a.flags["root"])
		if err != nil {
			return err
		}
		id := ""
		if len(a.pos) > 0 {
			id = a.pos[0]
		}
		out, err := p.BoardText(id)
		if err != nil {
			return err
		}
		fmt.Fprint(stdout, out)
		return nil

	case "next":
		// One ranked list of what to do now (§17.1).
		a, err := parse(rest, "root", "all json team host")
		if err == nil {
			err = a.atMost(0, "next")
		}
		if err != nil {
			return err
		}
		// By default this session and its team only; --host adds this host's
		// own items, and sunstack org --attention lists every team and host.
		return nextCommand(a, false, stdout)

	case "pickup", "checkpoint": // checkpoint: the v0.19.9 name, kept as an alias
		// Where this folder's work stands, and the wrap note (§52).
		a, err := parse(rest, "root save", "")
		if err == nil {
			err = a.atMost(0, "pickup")
		}
		if err != nil {
			return err
		}
		return pickupCommand(a, stdout)

	case "tasks":
		// The delegation ledger (§17.2), derived from messages.
		a, err := parse(rest, "root from type days", "all json")
		if err == nil {
			err = a.atMost(0, "tasks")
		}
		days := 7
		if err != nil {
			return err
		}
		if v, ok := a.flags["days"]; ok {
			if days, err = strconv.Atoi(v); err != nil || days < 1 || days > 3650 {
				err = &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "--days takes a number of days from 1 (the sends of a folder with no team: 7 by default)"}
			}
		}
		if err != nil {
			return err
		}
		if typ := a.flags["type"]; typ != "" && typ != "task" && typ != "question" {
			return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "--type takes task or question"}
		}
		p, err := core.FindProject(a.flags["root"])
		if e, ok := err.(*core.Error); ok && e.Reason == "no_root" && !a.has("root") {
			// No team here: the messages this host sent to other hosts are
			// still its own to follow.
			p, err = nil, nil
		}
		if err != nil {
			return err
		}
		if a.has("json") {
			var tasks []core.TaskRow
			if p != nil {
				tasks = p.TaskRows(a.has("all"), a.flags["from"], a.flags["type"])
			}
			sent := sentRows(a.has("all"), a.flags["type"])
			older := 0
			if p == nil {
				sent, older = sentRecent(sent, days)
			}
			if tasks == nil {
				tasks = []core.TaskRow{}
			}
			if sent == nil {
				sent = []sentRow{}
			}
			out := map[string]any{"schema": 1, "tasks": tasks, "sent": sent}
			if p == nil {
				out["sent_days"], out["sent_older"] = days, older
			}
			b, _ := json.MarshalIndent(out, "", "  ")
			fmt.Fprintln(stdout, string(b))
			return nil
		}
		sent := sentText(a.has("all"), a.flags["type"])
		if p == nil {
			// Newest first, the last days only: the list grows without end.
			rows, older := sentRecent(sentRows(a.has("all"), a.flags["type"]), days)
			fmt.Fprintln(stdout, "no team in this folder: only what this host sent to other hosts is listed (--root <team folder> for a team's tasks)")
			if sent = sentLines(rows); sent == "" {
				sent = fmt.Sprintf("nothing sent to another host in the last %d days is open\n", days)
			}
			if older > 0 {
				sent += fmt.Sprintf("%d older not shown (--days N goes further back)\n", older)
			}
		} else {
			fmt.Fprint(stdout, p.TasksText(a.has("all"), a.flags["from"], a.flags["type"]))
		}
		fmt.Fprint(stdout, sent)
		return nil

	case "launch":
		return launchCommand(rest, stdout)

	case "grant":
		return grantCommand(rest, stdout)

	case "prompts":
		// Trust screens a started session may stop at (§37): the user's
		// one-time choice, shown with no options and set only by the user.
		a, err := parse(rest, "codex-hooks claude-folders claude-picks codex-picks", "json")
		if err == nil && (len(a.pos) == 0 || a.pos[0] != "trust-own") {
			if a.has("json") {
				err = &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "--json goes with sunstack prompts trust-own <pane>"}
			} else {
				err = a.atMost(1, "prompts")
			}
		}
		if err != nil {
			return err
		}
		if len(a.pos) > 0 && a.pos[0] == "trust-own" {
			return trustOwn(a, stdout)
		}
		if len(a.pos) == 1 {
			// Every Codex pane at the hook review, answered if the user chose on (§46.4).
			if a.pos[0] != "sweep" || len(a.flags) > 0 {
				return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "usage: sunstack prompts [sweep] | trust-own <pane> | [--codex-hooks on|off|ask] [--claude-folders on|off|ask] [--claude-picks on|off] [--codex-picks on|off]"}
			}
			lines := core.SweepHookReviews()
			if len(lines) == 0 {
				fmt.Fprintln(stdout, "sunstack: no Codex session waits at the hook review")
			}
			for _, l := range lines {
				fmt.Fprintln(stdout, l)
			}
			return nil
		}
		pr := core.LoadPrompts()
		set := false
		for flag, field := range map[string]*string{"codex-hooks": &pr.CodexHooks, "claude-folders": &pr.ClaudeFolders, "claude-picks": &pr.ClaudePicks, "codex-picks": &pr.CodexPicks} {
			v := a.flags[flag]
			if v == "" {
				continue
			}
			if strings.HasSuffix(flag, "-picks") && v == "ask" {
				return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "--" + flag + " takes on or off"}
			}
			if v != "on" && v != "off" && v != "ask" {
				return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "--" + flag + " takes on, off or ask"}
			}
			*field, set = v, true
		}
		if set {
			if err := core.UserOnly("sunstack prompts"); err != nil {
				return err
			}
			if err := core.SavePrompts(pr); err != nil {
				return err
			}
		}
		fmt.Fprintf(stdout, "codex hooks: %s (Codex's hook review; on goes through \"Review hooks\" in every Codex pane in tmux and trusts only Sunstack's own hooks; every other hook is left untrusted and \"Trust all\" is never picked)\nclaude folders: %s (Claude Code's folder trust check in a team folder; on answers \"Yes, I trust this folder\")\nclaude picks: %s (on: picking \"Allow\" in Claude Code's question for a grant gives that grant; off: only the typed reply or the terminal line does)\ncodex picks: %s (the same for Codex's question)\n", pr.CodexHooks, pr.ClaudeFolders, pr.ClaudePicks, pr.CodexPicks)
		return nil

	case "halt":
		// Pause the whole team (§17.3); only the user runs it.
		a, err := parse(rest, "root", "off")
		if err == nil {
			err = a.atMost(1, "halt")
		}
		if err != nil {
			return err
		}
		reason := ""
		if len(a.pos) == 1 {
			reason = a.pos[0]
		}
		if a.has("off") == (strings.TrimSpace(reason) != "") {
			return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "sunstack halt \"<reason>\", or sunstack halt --off"}
		}
		p, err := core.FindProject(a.flags["root"])
		if err != nil {
			return err
		}
		if err := p.Halt(reason); err != nil {
			return err
		}
		if reason == "" {
			fmt.Fprintln(stdout, "sunstack: the team is no longer halted")
		} else {
			fmt.Fprintln(stdout, "sunstack: the team is halted; work in progress finishes and saves, nothing new starts (sunstack halt --off ends it)")
		}
		return nil

	case "answer":
		// The user answers an agent's ask (§16.4). The agent writes its own
		// board, so this only sends it the answer.
		a, err := parse(rest, "root", "no-nudge")
		if err == nil {
			err = a.atMost(3, "answer")
		}
		if err != nil {
			return err
		}
		if len(a.pos) < 3 {
			return missing("id, ask key (Q<n>) and answer")
		}
		if !askKeyRe.MatchString(a.pos[1]) {
			return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "the ask key looks like Q1 (see the Asks on sunstack board)"}
		}
		p, err := core.FindProject(a.flags["root"])
		if err != nil {
			return err
		}
		ask, ok := p.OpenAsk(a.pos[0], a.pos[1])
		if !ok {
			return &core.Error{Code: core.ExitFail, Reason: "not_found", Msg: fmt.Sprintf("%s has no open ask %s", a.pos[0], a.pos[1])}
		}
		tool, session := detectTool()
		body := fmt.Sprintf("%s: %s\n\nThe ask was: %s\n", ask.Key, a.pos[2], ask.Text)
		r, err := p.Send(core.SendOptions{To: a.pos[0], Body: body, Type: "answer", FromAnswer: true, NoNudge: a.has("no-nudge"), FromSession: session,
			Via: p.CallerLabel(tool, session, tmuxPane(), tmuxSocket())})
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "sunstack: sent %s to %s\n", r.ID, r.To)
		if r.Nudged != "" {
			fmt.Fprintf(stdout, "nudged session %s\n", r.Nudged)
		} else {
			fmt.Fprintf(stdout, "%s\n", r.Note)
		}
		return nil

	case "direct":
		a, err := parse(rest, "root to", "")
		if err == nil {
			err = a.atMost(1, "direct")
		}
		if err != nil {
			return err
		}
		if len(a.pos) < 1 {
			return missing("directive text")
		}
		p, err := core.FindProject(a.flags["root"])
		if err != nil {
			return err
		}
		var to []string
		for _, t := range strings.Split(a.flags["to"], ",") {
			if t = strings.TrimSpace(t); t != "" {
				to = append(to, t)
			}
		}
		tool, session := detectTool()
		key, err := p.Direct(a.pos[0], to, p.CallerLabel(tool, session, tmuxPane(), tmuxSocket()))
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "sunstack: added %s to BOARD.md; agents align with it at their next as or save\n", key)
		return nil

	case "tidy":
		a, err := parse(rest, "root", "all team")
		if err == nil {
			err = a.atMost(1, "tidy")
		}
		if err != nil {
			return err
		}
		p, err := core.FindProject(a.flags["root"])
		if err != nil {
			return err
		}
		var owners []string
		switch {
		case a.has("all"):
			owners = append([]string{core.TeamID}, p.Agents()...)
		case a.has("team"):
			owners = []string{core.TeamID}
		case len(a.pos) == 1:
			owners = a.pos
		default:
			return missing("id, --team or --all")
		}
		for _, o := range owners {
			n, err := p.Tidy(o)
			if err != nil {
				return err
			}
			name := o
			if o == core.TeamID {
				name = "team"
			}
			fmt.Fprintf(stdout, "sunstack: tidied %s, %d entr(ies) archived\n", name, n)
			if o != core.TeamID {
				for _, over := range []string{p.OverBudget(o), p.BoardOver(o)} {
					if over != "" {
						fmt.Fprintf(stdout, "sunstack: %s\n", over)
					}
				}
			}
		}
		return nil

	case "team --sessions": // reached from team --sessions only
		a, err := parse(rest, "root", "json")
		if err == nil {
			err = a.atMost(0, "sessions")
		}
		if err != nil {
			return err
		}
		p, err := core.FindProject(a.flags["root"])
		if err != nil {
			return err
		}
		ss := p.Sessions()
		if a.has("json") {
			b, _ := json.MarshalIndent(ss, "", "  ")
			fmt.Fprintln(stdout, string(b))
			return nil
		}
		if len(ss) == 0 {
			fmt.Fprintln(stdout, "no live sessions")
		}
		for _, s := range ss {
			where := s.Where
			if where == "" {
				where = "not in tmux"
			}
			fmt.Fprintf(stdout, "%-28s %-7s %-16s %-24s last contact %s\n", s.Name, s.Tool, s.Host, where, s.LastContact)
			if s.Resume != "" {
				fmt.Fprintf(stdout, "%-28s resume: %s\n", "", s.Resume)
			}
		}
		return nil

	case "send":
		a, err := parse(rest, "root type reply-to from token op file follows replaces timeout grant near place", "no-nudge nudge wait json resume temp")
		if err == nil {
			err = a.atMost(2, "send")
		}
		if err == nil && a.has("wait") && a.has("no-nudge") {
			err = &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "--wait hands the message to the session; it cannot go with --no-nudge"}
		}
		var waitFor time.Duration
		if err != nil {
			return err
		}
		if v, ok := a.flags["timeout"]; ok {
			n, cerr := strconv.Atoi(v)
			if cerr != nil || n < 1 || n > 86400 || !a.has("wait") {
				err = &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "--timeout goes with --wait and is 1 to 86400 seconds"}
			}
			waitFor = time.Duration(n) * time.Second
		}
		if err == nil && a.has("nudge") && a.has("no-nudge") {
			err = &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "give --nudge or --no-nudge, not both"}
		}
		if err != nil {
			return err
		}
		if !a.has("resume") && (a.has("temp") || a.has("near") || a.has("place")) {
			return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "--temp, --near and --place go with --resume"}
		}
		var body string
		if a.has("file") {
			// The body from a file, so a long brief needs no shell quoting.
			if len(a.pos) > 1 {
				return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "give the message text or --file, not both"}
			}
			if body, err = readBody(a.flags["file"]); err != nil {
				return err
			}
		} else if len(a.pos) == 2 {
			body = a.pos[1]
		}
		if len(a.pos) < 1 || (len(a.pos) < 2 && !a.has("file")) {
			return missing("recipient and message text")
		}
		if a.has("resume") {
			// Before a paid session starts for a text that is never typed.
			if err := core.RefuseGrantReply(body); err != nil {
				return err
			}
		}
		tool, session := detectTool()
		opts := core.SendOptions{To: a.pos[0], Body: body, Type: a.flags["type"], ReplyTo: a.flags["reply-to"],
			From: a.flags["from"], Token: a.flags["token"], NoNudge: a.has("no-nudge"), Nudge: a.has("nudge"), Op: a.flags["op"], FromSession: session, Follows: a.flags["follows"], Replaces: a.flags["replaces"]}
		p, perr := core.FindProject(a.flags["root"])
		if p != nil {
			opts.Via = p.CallerLabel(tool, session, tmuxPane(), tmuxSocket())
		} else if tool != "" {
			opts.Via = tool + " session"
		}
		to := opts.To
		if _, _, ok := hub.SplitAddress(to); ok && !strings.HasPrefix(to, "%") {
			if opts.Replaces != "" {
				return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "--replaces works within this host"}
			}
			if opts.Nudge || a.has("wait") {
				return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "--nudge and --wait work within this host; a reply from another host comes as a message"}
			}
			if a.has("resume") {
				return resumeRemote(a, to, opts.Body, stdout, stderr)
			}
			who, _ := asker()
			basis := core.OpBasis(who, a.flags["grant"])
			if who != "" && core.IsReply(who, p, opts.From, opts.ReplyTo, to) {
				basis = "reply"
			} else if who != "" {
				// Another host is never the asking session's own ground. An
				// answer to what it sent this session needs no grant.
				h, addr, _ := hub.SplitAddress(to)
				t := core.GrantTarget{Host: h}
				if core.IsSessionID(addr) {
					t.Session = addr
				}
				if err := core.UseGrant(who, a.flags["grant"], "send", t); err != nil {
					return err
				}
			}
			return sendRemote(p, opts, basis, a.has("json"), stdout)
		}
		who, whoDir := asker()
		if core.IsReply(who, p, opts.From, opts.ReplyTo, to) {
			who = "" // an answer to a message this session received
		}
		// outside checks a session of this host against the caller's own
		// ground, and its grant when it is outside.
		outside := func(s *core.HostSession) error {
			if who == "" || core.InsideOwn(p, whoDir, who, s.Cwd, s.TeamRoot, s.SessionID, tmuxSocket(), s.Pane) {
				return nil
			}
			return core.UseGrant(who, a.flags["grant"], "send", core.LocalTarget(s.SessionID, s.Cwd))
		}
		opts.Sender = sessionLink()
		external := strings.HasPrefix(to, "%") || core.IsSessionID(to) || strings.Contains(to, "/")
		if external && opts.From != "" {
			// Sending as an agent beyond its team: check the claim here, then
			// name the sender <team>/<id> to the recipient.
			if p == nil {
				return perr
			}
			if err := p.VerifySender(opts.From, opts.Token); err != nil {
				return err
			}
			opts.FromLabel = p.TeamLabel(opts.From)
		}
		if a.has("wait") {
			opts.NoNudge = true // the session gets the check command below, as a drive does
		}
		var r *core.SendResult
		var err2 error
		var dstTeam *core.Project  // the team whose agent got it, for --wait
		var free *core.HostSession // the session without an agent that got it
		switch {
		case strings.HasPrefix(to, "%") || core.IsSessionID(to):
			s, err := core.FindSession(to, tmuxSocket())
			if e, ok := err.(*core.Error); ok && e.Reason == "not_found" && core.IsSessionID(to) {
				// It does not run. With --resume it is started in a pane and
				// given the message; without, the refusal says so.
				if a.has("resume") {
					return resumeSend(a, to, opts, who, waitFor, stdout, stderr)
				}
				e.Msg += fmt.Sprintf("; when it has a record, sunstack send %s \"<text>\" --resume starts it in a tmux pane and gives it the message (a paid session; from a Claude Code or Codex session under a grant that covers resume)", to)
				return e
			}
			if err != nil {
				return err
			}
			if a.has("resume") {
				return &core.Error{Code: core.ExitFail, Reason: "running", Msg: fmt.Sprintf("session %s runs: send without --resume (sunstack session %s says how it is reached)", to, to)}
			}
			if err := outside(s); err != nil {
				return err
			}
			if s.Agent != "" {
				// It works as an agent: deliver to that agent's session inbox.
				dst, err := core.FindProject(s.TeamRoot)
				if err != nil {
					return err
				}
				opts.To = strings.SplitN(s.Label, "@", 2)[0]
				if p != nil && dst.Root == p.Root {
					opts.FromLabel = "" // same team: the sender is named as usual
				} else {
					opts.From = ""
				}
				r, err2 = dst.Send(opts)
				dstTeam = dst
			} else {
				r, err2 = core.SendToSession(s, opts)
				free = s
			}
		case strings.Contains(to, "/"):
			team, agent, _ := strings.Cut(to, "/")
			dst, err := core.ResolveTeam(team)
			if err != nil {
				return err
			}
			if who != "" && (p == nil || dst.Root != p.Root) && !core.InsideOwn(p, whoDir, who, dst.Root, dst.Root, "", "", "") {
				if err := core.UseGrant(who, a.flags["grant"], "send", core.GrantTarget{Team: dst.Slug(), Folder: dst.Root, Host: core.LocalHostName()}); err != nil {
					return err
				}
			}
			opts.To, opts.From = agent, ""
			r, err2 = dst.Send(opts)
			dstTeam = dst
		default:
			if p == nil {
				// Outside a team, a name is a free session's label.
				pane, ok := core.FreePane(to)
				if !ok {
					return perr
				}
				s, err := core.FindSession(pane, tmuxSocket())
				if err != nil {
					return err
				}
				if err := outside(s); err != nil {
					return err
				}
				r, err2 = core.SendToSession(s, opts)
				free = s
				break
			}
			r, err2 = p.Send(opts)
			dstTeam = p
		}
		if err2 != nil {
			return err2
		}
		shown := r.To
		if r.Session != "" {
			shown = r.Session
		}
		// One result for every way: what was sent, how and when it arrives,
		// and with --wait the reply.
		result := map[string]any{"schema": 1, "id": r.ID, "to": shown, "delivery": r.Delivery()}
		say := func(format string, v ...any) {
			if !a.has("json") {
				fmt.Fprintf(stdout, format, v...)
			}
		}
		finish := func() error {
			if a.has("json") {
				return json.NewEncoder(stdout).Encode(result)
			}
			fmt.Fprintf(stdout, "delivery: %s\n", result["delivery"])
			return nil
		}
		say("sunstack: sent %s to %s\n", r.ID, shown)
		if a.has("wait") {
			typ := opts.Type
			if typ == "" {
				typ = "fyi"
			}
			var dr *core.DriveResult
			var err error
			switch {
			case dstTeam != nil:
				dr, err = dstTeam.SendWait(r.To, r.Session, r.ID, typ, waitFor, r.WaitSender)
			case free != nil && free.Pane != "":
				// A session without an agent, in a pane: the check line is
				// typed as drive types a prompt, and its turn is followed.
				dr, err = core.Drive(p, core.DriveOptions{Target: free.Pane, Text: core.NudgePrompt(free.Tool, &core.Message{Type: typ}),
					Timeout: waitFor, Pane: tmuxPane(), Socket: tmuxSocket(), Driver: sessionLink()}) // the grant was checked above
			default:
				return &core.Error{Code: core.ExitWait, Reason: "not_reached", Msg: "the message is stored and shows at that session's next prompt; it runs in no tmux pane, so there is no turn to wait for (sunstack session " + shown + " says how to reach it)"}
			}
			if dr != nil && dr.Note != "" {
				fmt.Fprintf(stderr, "sunstack: %s\n", dr.Note)
			}
			if err != nil {
				return err
			}
			result["delivery"], result["pane"], result["reply"] = "now", dr.Pane, dr.Reply
			if a.has("json") {
				return finish()
			}
			if dr.Reply == "" {
				fmt.Fprintf(stderr, "sunstack: the turn in pane %s ended with no text reply\n", dr.Pane)
			} else {
				fmt.Fprintln(stdout, dr.Reply)
			}
			return nil
		}
		if r.Nudged != "" {
			result["nudged"] = r.Nudged
			say("nudged session %s\n", r.Nudged)
		} else {
			result["note"] = r.Note
			say("%s\n", r.Note)
		}
		return finish()

	case "check", "take", "ack":
		a, err := parse(rest, "root token", "session")
		if err == nil {
			err = a.atMost(map[string]int{"check": 1, "take": 2, "ack": 2}[cmd], cmd)
		}
		if err != nil {
			return err
		}
		if a.has("session") {
			// A session that works as no agent: its host inbox, found by its
			// own session ID.
			_, sid := detectTool()
			switch cmd {
			case "check":
				ms, err := core.HostCheck(sid)
				if err != nil {
					return err
				}
				printMessages(stdout, ms)
				if p, err := core.FindProject(a.flags["root"]); err == nil {
					printWaiting(stdout, p.WaitingOn("user", sid))
				}
			case "take", "ack":
				if len(a.pos) < 1 {
					return missing("message-id")
				}
				if err := core.HostMove(sid, a.pos[len(a.pos)-1], cmd == "ack"); err != nil {
					return err
				}
				fmt.Fprintf(stdout, "sunstack: %s %s\n", map[string]string{"take": "took", "ack": "acked"}[cmd], a.pos[len(a.pos)-1])
			}
			return nil
		}
		need := map[string]int{"check": 1, "take": 2, "ack": 2}[cmd]
		if len(a.pos) < need {
			return missing(map[string]string{"check": "id", "take": "id message-id", "ack": "id message-id"}[cmd])
		}
		p, err := core.FindProject(a.flags["root"])
		if err != nil {
			return err
		}
		switch cmd {
		case "check":
			ms, err := p.Check(a.pos[0], a.flags["token"])
			if err != nil {
				return err
			}
			if h := p.HaltLine(); h != "" {
				fmt.Fprintf(stdout, "===== %s Reply to each new task or handoff that the team is halted. =====\n", h)
			}
			printMessages(stdout, ms)
			printWaiting(stdout, p.WaitingOn(a.pos[0], ""))
		case "take":
			if err := p.Take(a.pos[0], a.flags["token"], a.pos[1]); err != nil {
				return err
			}
			fmt.Fprintf(stdout, "sunstack: took %s\n", a.pos[1])
		case "ack":
			if err := p.Ack(a.pos[0], a.flags["token"], a.pos[1]); err != nil {
				return err
			}
			fmt.Fprintf(stdout, "sunstack: acked %s\n", a.pos[1])
		}
		return nil

	case "spawn":
		a, err := parse(rest, "root tool task note brief place name title beside near dir team model effort launcher window-name", "window over-cap free yes read-only full-auto json")
		if err == nil {
			err = a.atMost(1, "spawn")
		}
		if err != nil {
			return err
		}
		if host, sa, ok, err := remoteSpawn(a); ok || err != nil {
			if err != nil {
				return err
			}
			if a.has("near") {
				return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "--near names a session of this host; another host places its own sessions"}
			}
			if a.has("launcher") {
				return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "--launcher names a launcher of this host; another host uses its own (the agent's or project's launcher, else its default)"}
			}
			if strings.HasPrefix(a.flags["place"], "session:") || a.has("window-name") {
				return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "--place session:<name> names a tmux session of this host; another host places its own sessions"}
			}
			return spawnOnHost(host, sa, a.has("yes"), a.has("json"), stdin, stdout)
		}
		// Beside this pane is the default. From an agent session, another
		// place needs --yes: it says the user asked for that place (§34.16).
		if place := a.flags["place"]; (place == "team" || place == "window" || strings.HasPrefix(place, "session:") || a.has("window") || a.has("near")) && !a.has("yes") && agentSession() {
			return &core.Error{Code: core.ExitUsage, Reason: "confirm", Msg: "spawn opens beside this pane by default; use --place team, window or session:<name>, or --near, only when the user asked for that place, then add --yes (spawn skill)"}
		}
		if a.has("free") {
			if len(a.pos) > 0 || a.has("task") || a.has("brief") {
				return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "spawn --free takes no agent, --task or --brief; use --name for its label"}
			}
			access := ""
			switch {
			case a.has("read-only") && a.has("full-auto"):
				return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "use --read-only or --full-auto, not both"}
			case a.has("read-only"):
				access = "read-only"
			case a.has("full-auto"):
				access = "full-auto"
			}
			place := a.flags["place"]
			if a.has("window") {
				place = "window"
			}
			if a.has("near") && place != "" {
				return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "use --near or --place, not both"}
			}
			root := ""
			if p, err := core.FindProject(a.flags["root"]); err == nil {
				root = p.Root
			}
			callerTool, _ := detectTool()
			r, err := core.SpawnFree(core.FreeOptions{Starter: sessionLink(), Tool: a.flags["tool"], DefaultTool: callerTool, Name: a.flags["name"], Title: a.flags["title"], Note: a.flags["note"],
				Beside: a.flags["beside"], Near: a.flags["near"], Dir: a.flags["dir"], Root: root, OverCap: a.has("over-cap"), Access: access, Model: a.flags["model"], Effort: a.flags["effort"],
				Place: place, WindowName: a.flags["window-name"], Socket: tmuxSocket(), Server: tmuxServer(), Caller: tmuxPane(), Launcher: a.flags["launcher"]})
			if err != nil {
				return err
			}
			if a.has("json") {
				return launchJSON(stdout, r.LaunchLocation, r.Label, r.Tool, r.Place, r.Prompt, r.Running, r.Launch)
			}
			where := spawnLocation(r.Place, r.LaunchLocation)
			fmt.Fprintf(stdout, "sunstack: started free session %s (%s), titled %s, in %s, in %s, pane %s (sunstack attach %s)\n", r.Label, r.Tool, r.Title, r.Cwd, where, r.Pane, r.Label)
			if msg := fallbackMessage(r.LaunchLocation, r.Label); msg != "" {
				fmt.Fprintln(stdout, msg)
			}
			printLaunch(stdout, r.Launch)
			printPrompt(stdout, r.Prompt)
			if !r.Running {
				fmt.Fprintf(stdout, "warning: %s is not running in pane %s yet; it may be at a login or trust prompt, or have exited; sunstack kill %s closes it\n", r.Tool, r.Pane, r.Label)
			}
			return nil
		}
		if a.has("title") {
			return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "--title is for spawn --free; an agent session is titled <project>/<id>:<task>"}
		}
		if a.has("read-only") || a.has("full-auto") {
			return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "--read-only and --full-auto are for spawn --free; an agent session starts with the user's own permission settings"}
		}
		if len(a.pos) < 1 {
			return missing("id")
		}
		brief := ""
		if a.has("brief") {
			// Checked before anything opens: a bad brief costs no session.
			if brief, err = readBody(a.flags["brief"]); err != nil {
				return err
			}
			if err := core.CheckBrief(brief); err != nil {
				return err
			}
		}
		p, err := core.FindProject(a.flags["root"])
		if err != nil {
			return err
		}
		callerTool, callerSession := detectTool()
		r, err := p.Spawn(core.SpawnOptions{Starter: sessionLink(), Arg: a.pos[0], Tool: a.flags["tool"], DefaultTool: callerTool,
			FromSession: callerSession, Via: p.CallerLabel(callerTool, callerSession, tmuxPane(), tmuxSocket()), Task: a.flags["task"], Socket: tmuxSocket(), Server: tmuxServer(), Note: a.flags["note"],
			Place: a.flags["place"], WindowName: a.flags["window-name"], Near: a.flags["near"], Window: a.has("window"), Caller: tmuxPane(), Brief: brief, OverCap: a.has("over-cap"), Launcher: a.flags["launcher"], Model: a.flags["model"], Effort: a.flags["effort"]})
		if err != nil {
			return err
		}
		_ = p.Register()
		if a.has("json") {
			return launchJSON(stdout, r.LaunchLocation, r.Name, r.Tool, r.Place, r.Prompt, r.Running, r.Launch)
		}
		where := spawnLocation(r.Place, r.LaunchLocation)
		if r.Place == "team" {
			where += " (sunstack attach " + r.Name + ")"
		}
		fmt.Fprintf(stdout, "sunstack: started %s (%s) in %s, pane %s\n", r.Name, r.Tool, where, r.Pane)
		if msg := fallbackMessage(r.LaunchLocation, r.Name); msg != "" {
			fmt.Fprintln(stdout, msg)
		}
		printLaunch(stdout, r.Launch)
		printPrompt(stdout, r.Prompt)
		if !r.Running {
			fmt.Fprintf(stdout, "warning: %s is not running in pane %s yet; it may be at a login or trust prompt, or have exited. Look at the pane (tmux select-pane -t %s); if the session is gone, run sunstack kill %s\n", r.Tool, r.Pane, r.Pane, r.Name)
		}
		return nil

	case "dismiss":
		a, err := parse(rest, "root", "")
		if err == nil {
			err = a.atMost(1, "dismiss")
		}
		if err != nil {
			return err
		}
		if len(a.pos) < 1 {
			return missing("id or session name")
		}
		p, err := core.FindProject(a.flags["root"])
		if err != nil {
			return err
		}
		msg, err := p.Dismiss(a.pos[0])
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "sunstack: %s\n", msg)
		return nil

	case "kill":
		a, err := parse(rest, "root plan expect grant", "yes idle json")
		if err == nil && a.has("expect") && (a.has("idle") || !core.IsSessionID(a.flags["expect"])) {
			return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "--expect takes the session ID of one named session"}
		}
		if err == nil {
			err = a.atMost(1, "kill")
		}
		if err != nil {
			return err
		}
		if a.has("idle") {
			if len(a.pos) > 0 {
				return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "kill --idle takes no session name"}
			}
			return killIdle(a, stdin, stdout)
		}
		if len(a.pos) < 1 {
			return missing("session name (sunstack team --sessions lists them)")
		}
		if host, sid, ok := hub.SplitAddress(a.pos[0]); ok {
			return killRemote(a, host, sid, stdin, stdout)
		}
		if a.has("json") {
			return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "--json goes with a session on another host (sunstack kill <host>:<session ID> --yes)"}
		}
		noGrant := &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "--grant goes with a session on another host (sunstack kill <host>:<session ID> --yes), or with one sunstack did not start"}
		p, perr := core.FindProject(a.flags["root"])
		if perr != nil && a.flags["root"] != "" {
			return perr // never widen a named team's kill to the whole host
		}
		scope := ""
		if perr == nil {
			scope = p.HomeScope()
		}
		// A free session (§20.2), by its label or session ID.
		if pane, sock, label, ferr := core.FindFree(a.pos[0], scope); ferr == nil {
			if a.has("grant") {
				return noGrant
			}
			if !a.has("yes") {
				plan := "close tmux pane " + pane + " running the free session " + label
				if !setup.IsTerminal(os.Stdin) {
					return &core.Error{Code: core.ExitUsage, Reason: "confirm", Msg: "this will " + plan + "; rerun with --yes once the user has confirmed"}
				}
				if !setup.Confirm(stdin, stdout, "This will "+plan+". Unsaved work in that session is lost. Continue?", false) {
					fmt.Fprintln(stdout, "sunstack: nothing closed")
					return nil
				}
			}
			if sid := a.flags["expect"]; sid != "" {
				current, server, _, err := core.FindFree(sid, scope)
				if err != nil || current != pane || server != sock {
					return &core.Error{Code: core.ExitClaim, Reason: "changed", Msg: "the free session changed; nothing closed"}
				}
			}
			msg, err := core.KillFree(pane, sock, label)
			if err != nil {
				return err
			}
			fmt.Fprintf(stdout, "sunstack: %s\n", msg)
			return nil
		}
		// The team's own sessions win. Else, unless --root named the team,
		// any session of this host with no agent, by its session ID, name
		// or pane, with the checks of a close.
		var terr error
		plan := ""
		if perr == nil {
			plan, terr = p.KillPlan(a.pos[0])
		}
		byRef := core.IsSessionID(a.pos[0]) || strings.HasPrefix(a.pos[0], "%") // never a team session's name
		if e, ok := terr.(*core.Error); perr != nil || ok && (e.Reason == "not_found" || byRef) && a.flags["root"] == "" {
			if perr == nil {
				perr = terr
			}
			sid := a.pos[0]
			if strings.HasPrefix(sid, "%") {
				if s, err := core.FindSession(sid, tmuxSocket()); err == nil {
					sid = s.SessionID
				}
			}
			d, derr := core.SessionFacts(sid, false)
			if derr != nil {
				return perr
			}
			if e := a.flags["expect"]; e != "" && e != d.ID {
				return &core.Error{Code: core.ExitClaim, Reason: "changed", Msg: "the session changed; nothing closed"}
			}
			// Sunstack did not start it: a Claude Code or Codex session
			// closes it under what would let it start it, as on another host.
			if who, _ := asker(); who != "" {
				if err := core.UseGrant(who, a.flags["grant"], "resume", core.LocalTarget(d.ID, d.Folder)); err != nil {
					if e, ok := err.(*core.Error); ok {
						e.Msg = "closing a session sunstack did not start goes under a grant that covers resume for it. " + e.Msg
					}
					return err
				}
			}
			if !a.has("yes") {
				plan := "close tmux pane " + d.Pane + " running " + d.Tool + " session " + d.ID
				if d.Pane == "" {
					plan = "close the pane a resume of session " + d.ID + " left, if there is one"
				}
				if !setup.IsTerminal(os.Stdin) {
					return &core.Error{Code: core.ExitUsage, Reason: "confirm", Msg: "this will " + plan + "; rerun with --yes once the user has confirmed"}
				}
				if !setup.Confirm(stdin, stdout, "This will "+plan+". Unsaved work in that session is lost. Continue?", false) {
					fmt.Fprintln(stdout, "sunstack: nothing closed")
					return nil
				}
			}
			c, err := core.CloseSession(d.ID)
			if err != nil {
				return err
			}
			fmt.Fprintf(stdout, "sunstack: closed %s session %s (pane %s)\n", c.Tool, c.Session, c.Pane)
			return nil
		}
		if terr != nil {
			return terr
		}
		if a.has("grant") {
			return noGrant
		}
		if !a.has("yes") {
			if !setup.IsTerminal(os.Stdin) {
				return &core.Error{Code: core.ExitUsage, Reason: "confirm", Msg: "this will " + plan + "; rerun with --yes once the user has confirmed"}
			}
			if !setup.Confirm(stdin, stdout, "This will "+plan+". Unsaved work in that session is lost. Continue?", false) {
				fmt.Fprintln(stdout, "sunstack: nothing closed")
				return nil
			}
		}
		msg, err := p.KillExpected(a.pos[0], a.flags["expect"])
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "sunstack: %s\n", msg)
		return nil

	case "clean":
		a, err := parse(rest, "root plan", "yes json")
		if err == nil && a.has("json") && (a.has("yes") || a.has("plan")) {
			return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "clean --json only previews a cleanup"}
		}
		if err == nil {
			err = a.atMost(0, "clean")
		}
		if err != nil {
			return err
		}
		return killIdle(a, stdin, stdout)

	case "hr":
		a, err := parse(rest, "root", "")
		if err == nil {
			err = a.atMost(0, "hr")
		}
		if err != nil {
			return err
		}
		p, err := core.FindProject(a.flags["root"])
		if err != nil {
			return err
		}
		fmt.Fprint(stdout, p.HR(time.Now()).Text())
		return nil

	case "whoami":
		a, err := parse(rest, "root", "")
		if err == nil {
			err = a.atMost(0, "whoami")
		}
		if err != nil {
			return err
		}
		p, err := core.FindProject(a.flags["root"])
		if err != nil {
			return err
		}
		_, session := detectTool()
		held := p.HeldBy(session, tmuxPane(), tmuxSocket())
		if len(held) == 0 {
			return &core.Error{Code: core.ExitFail, Reason: "not_found", Msg: "this session holds no Sunstack identity here; run the as skill"}
		}
		fmt.Fprint(stdout, whoamiText(p, held))
		return nil

	case "org":
		if len(rest) > 0 && (rest[0] == "join" || rest[0] == "leave" || rest[0] == "keys" || rest[0] == "trust" || rest[0] == "allow" || rest[0] == "deny" || rest[0] == "update" || rest[0] == "managed" || rest[0] == "managed-serve") {
			return orgMembership(rest, stdin, stdout)
		}
		a, err := parse(rest, "by closed-days closed-max", "attention all json refresh")
		if err == nil {
			err = a.atMost(0, "org")
		}
		if err != nil {
			return err
		}
		// How far back and how many rows the closed list goes (the dashboard's settings).
		limit := func(name string, most int) (int, error) {
			v, ok := a.flags[name]
			if !ok {
				return 0, nil
			}
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 || n > most {
				return 0, &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: fmt.Sprintf("--%s takes 1 to %d", name, most)}
			}
			return n, nil
		}
		days, err := limit("closed-days", 90)
		if err != nil {
			return err
		}
		most, err := limit("closed-max", 200)
		if err != nil {
			return err
		}
		core.SetClosedLimits(days, most)
		view := a.flags["by"]
		switch view {
		case "", "team", "agent", "host":
		default:
			return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "--by must be team, agent or host"}
		}
		if a.has("refresh") {
			if err := hub.RefuseManaged("is refreshed by the hub's pulls"); err != nil {
				return err
			}
			if err := hub.PushOnce(); err != nil {
				fmt.Fprintf(stderr, "sunstack: hub not reached: %v\n", err)
			} else if _, err := hub.RefreshOnce(); err != nil {
				fmt.Fprintf(stderr, "sunstack: hub not reached: %v\n", err)
			}
		}
		if a.has("attention") {
			// What needs you is sunstack next's job; kept as its alias.
			return nextCommand(a, true, stdout)
		}
		o := core.BuildOrg()
		// Here and not in BuildOrg: a host's grants stay out of its hub snapshot.
		for _, is := range core.GrantIssues(core.GrantViews(false)) {
			o.Attention = append(o.Attention, is.Text+" ("+is.Do+")")
		}
		if a.has("json") {
			socket := tmuxSocket()
			if socket == "" {
				socket, _ = core.DefaultSocket()
			}
			o.LocalSessions(socket)
			// Add account folders here only. The hub marshals core.Org directly.
			// And, in an org, what this caller can do with each other host
			// and each of them here.
			var hosts []hub.HostAbilities
			if v := hub.LoadView(time.Now()); v != nil {
				hosts = hub.HostsAbilities(v, core.UserOnly("") != nil)
			}
			b, _ := json.MarshalIndent(struct {
				*core.Org
				Configs  map[string]string   `json:"background_configs,omitempty"`
				Unlisted []core.ScanIssue    `json:"unlisted,omitempty"`
				Hosts    []hub.HostAbilities `json:"hosts,omitempty"`
			}{o, o.BackgroundConfigs, o.Unlisted, hosts}, "", "  ")
			fmt.Fprintln(stdout, string(b))
			return nil
		}
		fmt.Fprint(stdout, o.Text(view))
		if v := hub.LoadView(time.Now()); v != nil {
			fmt.Fprint(stdout, v.Text(view, o))
			// Once, to the user: an agent session or a pipe does not spend it.
			if core.UserOnly("") == nil && (setup.IsTerminal(os.Stdout) || os.Getenv("SUNSTACK_TEST_TTY") != "") {
				fmt.Fprint(stdout, hub.MemberNote())
			}
		}
		return nil

	case "hub":
		return hubCommand(rest, stdin, stdout, stderr)

	case "doing":
		a, err := parse(rest, "root token", "")
		if err == nil {
			err = a.atMost(2, "doing")
		}
		if err != nil {
			return err
		}
		if len(a.pos) < 2 {
			return missing("id and a one-line description (\"\" clears it)")
		}
		p, err := core.FindProject(a.flags["root"])
		if err != nil {
			return err
		}
		if err := p.SetDoing(a.pos[0], a.flags["token"], a.pos[1]); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "sunstack: doing set for %s\n", a.pos[0])
		return nil

	case "drive":
		a, err := parse(rest, "root file timeout grant", "no-wait wait reply cancel resume command json")
		if err != nil {
			return err
		}
		if len(a.pos) < 1 {
			return missing("the session (a label, a session ID or a tmux pane)")
		}
		o := core.DriveOptions{Target: a.pos[0], NoWait: a.has("no-wait"), Wait: a.has("wait"), Reply: a.has("reply"), Cancel: a.has("cancel"),
			Resume: a.has("resume"), Command: a.has("command"), Pane: tmuxPane(), Socket: tmuxSocket(), Grant: a.flags["grant"]}
		o.Asker, o.AskerDir = asker()
		usage := func(msg string) error { return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: msg} }
		o.Text = strings.Join(a.pos[1:], " ")
		if f, ok := a.flags["file"]; ok {
			if o.Command {
				return usage("--command takes the command line as text, not --file")
			}
			if o.Text != "" {
				return usage("give the prompt as text or with --file, not both")
			}
			var b []byte
			if f == "-" {
				b, err = io.ReadAll(io.LimitReader(stdin, 4<<20))
			} else {
				b, err = os.ReadFile(f)
			}
			if err != nil {
				return &core.Error{Code: core.ExitFail, Reason: "fs", Msg: err.Error()}
			}
			o.Text = string(b)
		}
		o.Text = strings.TrimSpace(o.Text)
		modes := 0
		for _, m := range []bool{o.Wait, o.Reply, o.Cancel, o.Resume} {
			if m {
				modes++
			}
		}
		switch {
		case modes > 1:
			return usage("--wait, --reply, --cancel and --resume are one at a time")
		case modes == 1 && (o.Text != "" || o.NoWait):
			return usage("--wait, --reply, --cancel and --resume take no prompt")
		case modes == 1 && o.Command:
			return usage("--command sends a line; it does not go with --wait, --reply, --cancel or --resume")
		case modes == 0 && o.Text == "" && o.Command:
			return missing("the command line, such as /rename demo")
		case modes == 0 && o.Text == "":
			return missing("the prompt (text, or --file F)")
		}
		if v, ok := a.flags["timeout"]; ok {
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 || n > 86400 {
				return usage("--timeout is 1 to 86400 seconds")
			}
			o.Timeout = time.Duration(n) * time.Second
		}
		p, _ := core.FindProject(a.flags["root"])
		if o.Text != "" || o.Resume {
			o.Driver = sessionLink()
		}
		r, err := core.Drive(p, o)
		if a.has("json") {
			result := map[string]any{"schema": 1}
			if r != nil {
				result["pane"], result["tool"], result["status"], result["reply"], result["note"] = r.Pane, r.Tool, r.Status, r.Reply, r.Note
				if r.Turn != "" {
					result["turn"] = r.Turn
				}
			}
			if err != nil {
				var ce *core.Error
				if errors.As(err, &ce) {
					result["reason"], result["message"] = ce.Reason, ce.Msg
					ce.Stdout = "" // keep diagnostics out of the JSON stream
				} else {
					result["reason"], result["message"] = "error", err.Error()
				}
			}
			if e := json.NewEncoder(stdout).Encode(result); e != nil {
				return e
			}
			return err
		}
		if r != nil && r.Note != "" {
			fmt.Fprintf(stderr, "sunstack: %s\n", r.Note)
		}
		if err != nil {
			return err
		}
		switch {
		case r.Status == "sent" && r.Command && r.Turn == "started":
			fmt.Fprintf(stdout, "sunstack: the session in pane %s took the command, and it started a turn: sunstack drive %s --wait waits for it, --cancel stops it\n", r.Pane, o.Target)
			return nil
		case r.Status == "sent" && r.Command:
			fmt.Fprintf(stdout, "sunstack: the session in pane %s took the command; it started no turn within 3 seconds: sunstack peek %s shows the pane\n", r.Pane, o.Target)
			return nil
		}
		switch r.Status {
		case "sent":
			fmt.Fprintf(stdout, "sunstack: the session in pane %s took the prompt; its reply: sunstack drive %s --wait\n", r.Pane, o.Target)
		case "cancelled":
			fmt.Fprintf(stdout, "sunstack: stopped the turn in pane %s\n", r.Pane)
		case "removed":
			fmt.Fprintf(stdout, "sunstack: nothing is left in the input box of pane %s\n", r.Pane)
		case "idle":
			if o.Cancel {
				fmt.Fprintf(stdout, "sunstack: no turn is running in pane %s\n", r.Pane)
				break
			}
			fmt.Fprintf(stderr, "sunstack: no turn is running in pane %s; its last reply:\n", r.Pane)
			fallthrough
		default:
			if r.Reply == "" {
				fmt.Fprintf(stderr, "sunstack: the turn in pane %s ended with no text reply\n", r.Pane)
			} else {
				fmt.Fprintln(stdout, r.Reply)
			}
		}
		return nil

	case "wait":
		a, err := parse(rest, "root timeout for", "any all json")
		if err == nil && a.has("for") {
			return waitForCommand(a, stdout)
		}
		if err == nil && (a.has("any") || a.has("all") || a.has("json")) {
			err = &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "--any, --all and --json go with --for"}
		}
		if err == nil {
			err = a.atMost(1, "wait")
		}
		if err != nil {
			return err
		}
		if len(a.pos) < 1 {
			return missing("the session (an agent session's name, a label, a session ID or a tmux pane)")
		}
		var d time.Duration
		if v, ok := a.flags["timeout"]; ok {
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 || n > 3600 {
				return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "--timeout is 1 to 3600 seconds"}
			}
			d = time.Duration(n) * time.Second
		}
		p, _ := core.FindProject(a.flags["root"])
		pane, err := core.WaitReady(p, a.pos[0], d, tmuxPane(), tmuxSocket())
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "sunstack: the session in pane %s is at its input box\n", pane)
		return nil

	case "name":
		a, err := parse(rest, "root title typing pane socket pid", "retitle")
		if err == nil {
			err = a.atMost(2, "name")
		}
		if err != nil {
			return err
		}
		if len(a.pos) < 1 && a.flags["typing"] == "" {
			return missing("the new name (or a session, then the new name)")
		}
		if a.flags["typing"] != "" {
			// The detached step of --retitle, with the pane that command proved.
			p, _ := core.FindProject(a.flags["root"])
			tool, sid := detectTool()
			title, pane, socket := a.flags["typing"], a.flags["pane"], a.flags["socket"]
			pid, _ := strconv.Atoi(a.flags["pid"])
			core.TypeOwnTitle(sid, pane, socket, tool, title, pid, func() bool { return sunstackTitle(p, sid, pane, socket) == title })
			return nil
		}
		pane, socket := callerPlace()
		if a.has("retitle") && len(a.pos) == 2 {
			return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "--retitle types into this session's own pane only; leave the other session out"}
		}
		o := core.NameOptions{Name: a.pos[len(a.pos)-1], Title: a.flags["title"], Pane: pane, Socket: socket}
		_, o.Session = detectTool()
		if len(a.pos) == 2 {
			o.Target = a.pos[0]
		}
		p, _ := core.FindProject(a.flags["root"])
		r, err := core.NameSession(p, o)
		if err != nil {
			var e *core.Error
			if errors.As(err, &e) && o.Target == "" && (e.Reason == "sandbox" || e.Reason == "no_pane") && core.ValidLabel(o.Name) {
				dir, _ := os.Getwd()
				e.Msg += ". The user can title the session without it, by typing " + renameLine(p, o.Session, dir, o.Name)
			}
			return err
		}
		who := "this session"
		if o.Target != "" && r.Pane != o.Pane {
			who = "the session in pane " + r.Pane
		}
		line := fmt.Sprintf("sunstack: %s is now called %s", who, r.Name)
		switch {
		case r.Old == r.Name:
			line = fmt.Sprintf("sunstack: %s is already called %s", who, r.Name)
		case r.Old != "":
			line += " (was " + r.Old + ")"
		}
		if r.Title != "" && r.Title != r.Name {
			line += ", titled " + r.Title
		}
		fmt.Fprintln(stdout, line)
		switch {
		case r.CLITitled:
			fmt.Fprintf(stdout, "sunstack: retitled it in its CLI: /rename %s\n", r.Title)
		case r.CLINote != "":
			fmt.Fprintf(stdout, "sunstack: its CLI title is unchanged (%s); /rename %s in that pane once it is idle\n", r.CLINote, r.Title)
		}
		if who == "this session" {
			// The title Claude Code or Codex shows is the user's to change (§38).
			is, ok := renameIssue(p)
			ok = ok && is.Do != ""
			if ok {
				fmt.Fprintf(stdout, "%s\n   do: %s\n", is.Text, is.Do)
			}
			if a.has("retitle") {
				tool, sid := detectTool()
				if title, known := core.SessionTitle(tool, sid); known && title == r.Title {
					return nil
				}
				if !ok {
					fmt.Fprintf(stdout, "   do: /rename %s\n", r.Title)
				}
				if err := retitleLater(p, sid, pane, socket, r.Title); err != nil {
					fmt.Fprintf(stdout, "sunstack: it cannot type that line here (%v): the user types it\n", err)
				} else {
					fmt.Fprintln(stdout, "sunstack: it types that line in this pane once this turn has ended, only at an empty input box, within 2 minutes; the user can also type it")
				}
			}
		}
		return nil

	case "peek":
		a, err := parse(rest, "root lines turns", "chat json follow")
		if err == nil {
			err = a.atMost(1, "peek")
		}
		if err != nil {
			return err
		}
		if len(a.pos) < 1 {
			return missing("session name or tmux pane (%N)")
		}
		if a.has("chat") || a.has("json") || a.flags["turns"] != "" {
			return peekChat(a, stdout)
		}
		if a.has("follow") {
			if a.has("lines") {
				return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "--follow shows as much as the terminal holds, so it takes no --lines"}
			}
			return followPane(a.pos[0], a.flags["root"], stdout)
		}
		n := 30
		if v := a.flags["lines"]; v != "" {
			if n, err = strconv.Atoi(v); err != nil || n < 1 || n > core.PaneLines {
				return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "--lines must be 1 to 2000"}
			}
		}
		if hostName, addr, ok := hub.SplitAddress(a.pos[0]); ok {
			// Another host's session (§20.5): the user's request only.
			if err := hub.CanAsk("", "peek"); err != nil {
				return err
			}
			if n > core.PeekLimit && strings.Contains(addr, "/") {
				return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "a peek on another host is 1 to 50 lines by agent; name its pane or its session ID for up to 2000"}
			}
			if n > core.PeekLimit || strings.HasPrefix(addr, "%") {
				var r core.PaneResult
				if err := hub.PaneRead(hostName, hub.PaneAsk{Read: "peek", Target: addr, Lines: n}, &r); err != nil {
					return err
				}
				cut := ""
				if r.Cut && len(r.Lines) < n {
					cut = ", older lines left out"
				}
				fmt.Fprintf(stdout, "── %s on %s, %s%s ──\n%s\n", r.Pane, hostName, time.Now().UTC().Format(time.RFC3339), cut, core.VisibleControls(strings.Join(r.Lines, "\n")))
				return nil
			}
			r, err := hub.Peek(hostName, addr, n)
			if err != nil {
				return err
			}
			fmt.Fprintf(stdout, "── %s on %s, %s ──\n%s", r.Label, hostName, r.At, r.Text)
			return nil
		}
		p, _ := core.FindProject(a.flags["root"])
		out, err := p.Peek(a.pos[0], tmuxSocket(), n, a.has("lines"))
		if err != nil {
			return err
		}
		fmt.Fprint(stdout, out)
		return nil

	case "migrate":
		a, err := parse(rest, "root scan apply", "host json")
		if err == nil {
			err = a.atMost(0, "migrate")
		}
		if err != nil {
			return err
		}
		apply := a.flags["apply"]
		if apply != "" && apply != "safe" && apply != "all" {
			return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "--apply must be safe or all"}
		}
		var teams []*core.Project
		hostWide := a.has("host") || a.flags["scan"] != ""
		if hostWide && a.flags["root"] != "" {
			return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "use --root for one team, or --host / --scan for many, not both"}
		}
		if dir := a.flags["scan"]; dir != "" {
			if _, err := core.ScanTeams(dir); err != nil {
				return &core.Error{Code: core.ExitFail, Reason: "fs", Msg: err.Error()}
			}
		}
		if hostWide {
			teams = core.IndexedProjects()
		} else {
			p, err := core.FindProject(a.flags["root"])
			if err != nil {
				return err // never widen a failed lookup to every team
			}
			teams = []*core.Project{p}
		}
		core.ThisHost()
		type row struct {
			Root  string             `json:"root"`
			Steps []core.MigrateStep `json:"steps"`
			Done  []string           `json:"done,omitempty"`
		}
		var rows []row
		for _, p := range teams {
			r := row{Root: p.Root, Steps: p.MigratePlan()}
			if r.Steps == nil {
				r.Steps = []core.MigrateStep{}
			}
			if apply != "" && len(r.Steps) > 0 {
				d, err := p.Migrate(apply == "all")
				if err != nil {
					for _, step := range d {
						fmt.Fprintf(stderr, "already done: %s\n", step)
					}
					return err
				}
				r.Done = d
			}
			rows = append(rows, r)
		}
		if a.has("json") {
			b, _ := json.MarshalIndent(map[string]any{"schema": 1, "teams": rows}, "", "  ")
			fmt.Fprintln(stdout, string(b))
			return nil
		}
		if len(rows) == 0 {
			fmt.Fprintln(stdout, "no teams found (run inside a team, or sunstack migrate --scan <dir>)")
		}
		for _, r := range rows {
			fmt.Fprintf(stdout, "%s\n", r.Root)
			if len(r.Steps) == 0 {
				fmt.Fprintln(stdout, "  up to date")
			}
			for _, s := range r.Steps {
				kind := "ask "
				if s.Safe {
					kind = "auto"
				}
				fmt.Fprintf(stdout, "  [%s] %s\n", kind, s.What)
			}
			for _, d := range r.Done {
				fmt.Fprintf(stdout, "  done: %s\n", d)
			}
		}
		if apply == "" {
			fmt.Fprintln(stdout, "\n[auto] steps only add files; --apply safe runs them. [ask] steps rewrite files agents read; --apply all runs everything after the user agrees. Commit the changed files afterwards.")
		}
		return nil

	case "reopen":
		a, err := parse(rest, "place launcher pane near grant", "window lost yes json")
		if err == nil && a.has("lost") {
			if len(a.pos) != 0 || a.has("json") || a.has("place") || a.has("pane") || a.has("launcher") || a.has("window") {
				return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "use reopen --lost [--yes] alone"}
			}
			return core.RecoverLost(tmuxSocket(), a.has("yes"), false, stdout)
		}
		if err == nil && a.has("yes") {
			return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "--yes needs --lost"}
		}
		if err == nil {
			err = a.atMost(1, "reopen")
		}
		if err == nil && a.flags["pane"] != "" && (a.flags["place"] != "" || a.has("window")) {
			err = &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "use --pane or --place, not both"}
		}
		if err != nil {
			return err
		}
		if len(a.pos) < 1 {
			return missing("session ID")
		}
		if a.flags["near"] != "" && (a.flags["pane"] != "" || a.flags["place"] != "" || a.has("window")) {
			return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "use --near, --pane or --place, not two of them"}
		}
		// A resume starts a paid model session: a Claude Code or Codex
		// session does it only under a grant that covers resume.
		if who, _ := asker(); who != "" {
			d, err := core.SessionFacts(a.pos[0], false)
			if err != nil {
				return err
			}
			if err := core.UseGrant(who, a.flags["grant"], "resume", core.LocalTarget(d.ID, d.Folder)); err != nil {
				return err
			}
		}
		if !a.has("json") {
			fmt.Fprintf(stdout, "sunstack: resuming session %s: this starts a paid model session\n", a.pos[0])
		}
		r, err := core.Reopen(core.ReopenOptions{SessionID: a.pos[0], Socket: tmuxSocket(), Server: tmuxServer(), Caller: tmuxPane(), Window: a.has("window"), Place: a.flags["place"], Launcher: a.flags["launcher"], Pane: a.flags["pane"], Near: a.flags["near"]})
		if err != nil {
			return err
		}
		if a.has("json") {
			return launchJSON(stdout, r.LaunchLocation, a.pos[0], r.Tool, "", r.Prompt, true, r.Launch)
		}
		fmt.Fprintf(stdout, "sunstack: reopened %s session %s in tmux pane %s at %s (%s)\n", r.Tool, a.pos[0], r.Pane, orDefault(r.Where, "an unverified location"), r.Cwd)
		if msg := fallbackMessage(r.LaunchLocation, a.pos[0]); msg != "" {
			fmt.Fprintln(stdout, msg)
		}
		printLaunch(stdout, r.Launch)
		printPrompt(stdout, r.Prompt)
		return nil

	case "attach":
		a, err := parse(rest, "root via", "here")
		if err == nil {
			err = a.atMost(1, "attach")
		}
		if err != nil {
			return err
		}
		if len(a.pos) < 1 {
			return missing("session name or ID")
		}
		if h, addr, ok := hub.SplitAddress(a.pos[0]); ok && h != core.LocalHostName() {
			return attachRemote(h, addr, a.flags["via"], a.has("here"), stderr)
		} else if ok {
			a.pos[0] = addr
		}
		if a.has("via") || a.has("here") {
			return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "--via and --here go with a session on another host"}
		}
		p, _ := core.FindProject(a.flags["root"])
		at, err := core.FindAttach(p, a.pos[0])
		if err != nil {
			return err
		}
		return attach(at, stdout)

	case "ssh":
		return runSSH(rest, stdin, stdout)

	case "tmux":
		return runTmux(rest, stdin, stdout, stderr)

	case "run":
		return runOnPane(rest, stdout, stderr)

	case "teams":
		a, err := parse(rest, "scan", "prune json")
		if err == nil {
			err = a.atMost(0, "teams")
		}
		if err != nil {
			return err
		}
		if dir := a.flags["scan"]; dir != "" {
			found, err := core.ScanTeams(dir)
			if err != nil {
				return &core.Error{Code: core.ExitFail, Reason: "fs", Msg: err.Error()}
			}
			fmt.Fprintf(stdout, "sunstack: found %d team(s) under %s\n", len(found), dir)
		}
		if a.has("prune") {
			gone, err := core.PruneTeams()
			if err != nil {
				return &core.Error{Code: core.ExitFail, Reason: "fs", Msg: err.Error()}
			}
			for _, g := range gone {
				fmt.Fprintf(stdout, "dropped %s (no team there any more)\n", g)
			}
		}
		list := core.Teams()
		if a.has("json") {
			b, _ := json.MarshalIndent(map[string]any{"schema": 1, "host": core.ThisHost(), "teams": list}, "", "  ")
			fmt.Fprintln(stdout, string(b))
			return nil
		}
		if len(list) == 0 {
			fmt.Fprintln(stdout, "no teams indexed on this host yet (they are added by init, as and spawn; or run sunstack teams --scan <dir>)")
		}
		for _, e := range list {
			id := e.ID
			if id == "" {
				id = "(no TEAM file; run sunstack init there)"
			}
			fmt.Fprintf(stdout, "%-20s %s  %s  last seen %s\n", e.Name, e.Root, id, e.LastSeen)
		}
		return nil

	case "hook":
		// Called by the plugin's hooks: UserPromptSubmit and SessionStart, and
		// in Claude Code also those around its question tool;
		// never fails the prompt.
		var in struct {
			SessionID string `json:"session_id"`
			Cwd       string `json:"cwd"`
			Event     string `json:"hook_event_name"`
			Source    string `json:"source"`
			Prompt    string `json:"prompt"`
			AgentID   string `json:"agent_id"`
			core.ToolCall
		}
		_ = json.NewDecoder(stdin).Decode(&in)
		// Claude Code's question tool, before and after: a pick may answer a
		// grant request (core/grantpick.go). A subagent asks no user.
		if in.Event == "PreToolUse" || in.Event == "PostToolUse" {
			if in.AgentID != "" {
				return nil
			}
			if in.Event == "PreToolUse" {
				core.QuestionShown(in.SessionID, in.ToolCall)
			} else if note := core.QuestionAnswered(in.SessionID, in.ToolCall, core.CLIAncestor()); note != "" {
				writeHookContext(stdout, in.Event, note, "")
			}
			return nil
		}
		if in.Event == "SessionStart" && in.Source == "clear" {
			// A cleared session starts another task: the grants given to the
			// conversation that ran in this CLI process end with it.
			core.EndGrantsOfProcess(core.Ancestors(), "clear")
		}
		if in.Event == "SessionStart" && in.Source == "fork" {
			// A copied conversation can contain the parent's state and even
			// run in the same pane. Do not recover its claim by pane.
			sessionStartContext(stdout, "[sunstack] This fork has no inherited claim. Ignore any copied session state and tokens. Take a new identity with sunstack as only if requested.")
			return nil
		}
		if in.Event == "SessionStart" && in.Source == "resume" {
			core.ResumeHook(tmuxSocket(), os.Getenv("TMUX_PANE"), in.SessionID)
		}
		if in.Event != "SessionStart" {
			recordRan(in.SessionID)
		}
		hint := core.PromptNudge(in.Prompt) + core.NameNudge(in.Prompt, func() string {
			p, _ := core.FindProject(in.Cwd)
			return renameLine(p, in.SessionID, in.Cwd, "<label>")
		})
		if in.Event != "SessionStart" {
			// The user's answer to a grant request, typed in this
			// conversation (core.ChatGrant decides; anything else is "").
			// A subagent's prompt is written by a model, and Codex reports it
			// under the session ID of the whole tree: never the user's word.
			tool, _ := detectTool()
			if in.AgentID != "" {
				// no answer to a grant request
			} else if note := core.ChatGrant(in.SessionID, in.Prompt, core.CLIAncestor(), tool); note != "" {
				hint = " " + note + hint
			}
			// A grant the user gave this session from another conversation.
			if note := core.GrantNotice(in.SessionID); note != "" {
				hint = " " + note + hint
			}
		}
		p, err := core.FindProject(in.Cwd)
		if err != nil {
			// Outside a team, only the host inbox can hold something,
			// and after a compaction only a wrap note (§52).
			if in.Event == "SessionStart" {
				if w := wrapHookLine(in.Cwd, in.SessionID); w != "" {
					sessionStartContext(stdout, strings.TrimSpace(w))
				}
			}
			if in.Event != "SessionStart" {
				name := sessionNameLine(nil, in.SessionID)
				if lines := hostWaitingLines(in.SessionID); len(lines) > 0 {
					hookContext(stdout, name+"[sunstack] "+strings.Join(lines, "; ")+". Use the Sunstack check skill (sunstack check --session) when it fits the current work."+hint)
				} else if name != "" || hint != "" {
					hookContext(stdout, strings.TrimSpace(name+hint))
				}
			}
			return nil
		}
		if in.Event == "SessionStart" {
			// After compaction, /clear or a resume the model has lost the
			// session state; give it back so it never has to guess.
			held := p.HeldBy(in.SessionID, tmuxPane(), tmuxSocket())
			wrap := wrapHookLine(in.Cwd, in.SessionID)
			if len(held) == 0 {
				if wrap != "" {
					sessionStartContext(stdout, strings.TrimSpace(wrap))
				}
				return nil
			}
			sessionStartContext(stdout, wrap+"[sunstack] "+haltFirst(p)+whoamiText(p, held)+rulesText(p, held)+"Before more Sunstack work, reload the identity files: run the as skill with this id and --token (it resumes the claim, no new one).")
			return nil
		}
		lines := p.PendingForSession(in.SessionID, tmuxPane(), tmuxSocket())
		if host := hostWaitingLines(in.SessionID); len(host) > 0 {
			lines = append(lines, strings.Join(host, "; ")+" (sunstack check --session)")
		}
		halt := ""
		if h := p.HaltLine(); h != "" && len(p.HeldBy(in.SessionID, tmuxPane(), tmuxSocket())) > 0 {
			halt = "[sunstack] " + h + " "
		}
		name := sessionNameLine(p, in.SessionID) // which session this is (§36)
		if len(lines) == 0 {
			hookContext(stdout, strings.TrimSpace(name+halt+hint))
			return nil
		}
		hookContext(stdout, name+halt+"[sunstack] "+strings.Join(lines, "; ")+". Use the Sunstack check skill to handle them when it fits the current work."+hint)
		return nil

	case "tui":
		// --org and --compact are the old dashboard's, which older key
		// bindings still pass: the dashboard is the host view.
		a, err := parse(rest, "", "org compact popup")
		if err == nil {
			err = a.atMost(0, "tui")
		}
		if err != nil {
			return err
		}
		return dashboard(a.has("popup"))

	case "issue":
		a, err := parse(rest, "code", "")
		if err != nil {
			return err
		}
		if len(a.pos) != 1 || strings.TrimSpace(a.pos[0]) == "" {
			return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: `usage: sunstack issue "<what went wrong>" [--code C]`}
		}
		code := a.flags["code"]
		if code == "" {
			code = "note"
		}
		is := core.IssueEntry{Source: "note", Code: code, Msg: a.pos[0]}
		if p, perr := core.FindProject(""); perr == nil {
			is.Team = filepath.Base(p.Root)
		}
		core.RecordIssue(is)
		fmt.Fprintln(stdout, "sunstack: noted")
		return nil

	case "issues":
		a, err := parse(rest, "since code upto", "json triaged")
		if err != nil {
			return err
		}
		if err := a.atMost(0, "issues"); err != nil {
			return err
		}
		if a.flags["upto"] != "" && !a.has("triaged") {
			return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "--upto goes with --triaged"}
		}
		if a.has("triaged") {
			var upto time.Time
			if v := a.flags["upto"]; v != "" {
				t, err := time.Parse(time.RFC3339, v)
				if err != nil || t.After(time.Now()) {
					return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "--upto takes the at time of the newest entry read (2026-10-26T04:14:32Z)"}
				}
				upto = t
			}
			if err := core.MarkTriaged(upto); err != nil {
				return err
			}
			fmt.Fprintln(stdout, "issue log triaged; the next triage starts after the entries read")
			return nil
		}
		return issues(a, stdout)

	case "usage":
		return usageCommand(rest, stdout)
	case "alerts":
		return alertsCommand(rest, stdout)
	case "web":
		return webCommand(rest, stdout)
	case "review":
		return reviewCommand(rest, stdout)
	case "events":
		return eventsCommand(rest, stdout, stderr)
	case "sessions":
		return sessionsCommand(rest, stdout)
	case "session":
		return sessionCommand(rest, stdout)
	case "pair":
		return pairCommand(rest, stdout)
	case "health":
		a, err := parse(rest, "root", "")
		if err != nil {
			return err
		}
		return health(a.flags["root"], stdout)

	case "install", "update", "uninstall":
		a, err := parse(rest, "", strings.Join(core.MessageCLIs(), " ")+" yes skip-binary")
		if err != nil {
			return err
		}
		// The CLIs asked for, else the ones on PATH.
		clis := slices.DeleteFunc(core.MessageCLIs(), func(name string) bool { return !a.has(name) })
		if len(clis) == 0 {
			clis = setup.OnPath()
		}
		if len(clis) == 0 {
			return &core.Error{Code: core.ExitFail, Reason: "no_cli", Msg: "neither " + strings.Join(core.MessageCLIs(), " nor ") + " found on PATH"}
		}
		return lifecycle(cmd, clis, a.has("yes"), a.has("skip-binary"), rest, stdin, stdout)
	}
	if skillOnly[cmd] {
		return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "unknown command: " + cmd + " is a skill, not a command: run /sunstack:" + cmd + " in Claude Code or $sunstack:" + cmd + " in Codex"}
	}
	return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "unknown command: " + cmd + " (see sunstack help)"}
}

// restartConnector moves this host's connector service onto the new binary
// after an update (§29.2). Not when the connector itself runs the update: it
// restarts after its reply (§20.6).
func restartConnector(out io.Writer, restart func() error) {
	if os.Getenv("SUNSTACK_SERVICE") != "" {
		return
	}
	err := restart()
	var ce *core.Error
	switch {
	case err == nil:
		fmt.Fprintln(out, "restarted the hub connector")
	case errors.As(err, &ce) && ce.Reason == "no_service":
	default:
		fmt.Fprintf(out, "! restart the hub connector yourself (%v)\n", err)
	}
}

func lifecycle(cmd string, clis []string, yes, skipBinary bool, args []string, stdin io.Reader, out io.Writer) error {
	var failed []string
	step := func(name string, err error) {
		if err != nil {
			failed = append(failed, name)
			fmt.Fprintf(out, "! %s failed: %v\n", name, err)
		}
	}
	steps := &setup.Steps{In: stdin, Out: out, Yes: yes, Step: step, Failed: func(what string) { failed = append(failed, what) }}
	switch cmd {
	case "install":
		setup.Install(clis, steps)
	case "update":
		switch {
		case skipBinary:
		case version == "dev":
			fmt.Fprintln(out, "development build: skipping the binary update")
		default:
			if latest, err := setup.LatestVersion(); err != nil {
				step("check latest release", err)
			} else if setup.ShouldUpdate(version, latest) {
				fmt.Fprintf(out, "updating sunstack %s -> %s\n", version, latest)
				if err := setup.SelfUpdate(latest); err != nil {
					step("binary update", err)
				} else if exe, err := os.Executable(); err == nil {
					// Let the new binary update the plugin and apply its own rules.
					c := exec.Command(exe, append([]string{"update", "--skip-binary"}, args...)...)
					c.Stdin, c.Stdout, c.Stderr = stdin, out, out
					if err := c.Run(); err != nil {
						return &core.Error{Code: core.ExitFail, Reason: "update_failed", Msg: "the new binary could not finish the update: " + err.Error()}
					}
					return nil
				}
			} else if latest != version {
				fmt.Fprintf(out, "sunstack %s is newer than the latest release %s; not downgrading\n", version, latest)
			} else {
				fmt.Fprintf(out, "sunstack %s is the latest release\n", version)
			}
		}
		// An install from before the dashboard shipped has none, and so does
		// one an older sunstack just updated (it installs sunstack alone):
		// this release's archive carries it.
		if _, err := dashboardPath(); err != nil && version != "dev" {
			fmt.Fprintf(out, "installing sunstack-dashboard %s\n", version)
			step("dashboard install", setup.SelfUpdate(version))
		}
		setup.Update(clis, steps)
		// The side panel is gone: an older install's tmux file and hooks go too.
		tmuxMigrate(out)
		// Bring the teams on this host up to this version: safe steps now,
		// the rest is offered by the as and health skills.
		core.ThisHost()
		asks := 0
		// An update another host asked for updates this host only: team files
		// sync through git, so their migration stays with the user (§34.9).
		hostOnly := os.Getenv("SUNSTACK_SERVICE") != "" || os.Getenv("SUNSTACK_HOST_ONLY") == "1"
		if hostOnly {
			fmt.Fprintln(out, "host-only update: team migrations wait for sunstack update or migrate run by you on this host")
		}
		for _, p := range core.IndexedProjects() {
			if hostOnly {
				break
			}
			done, err := p.Migrate(false)
			if err != nil {
				step("migrate "+p.Root, err)
				continue
			}
			for _, d := range done {
				fmt.Fprintf(out, "migrated %s: %s\n", p.Root, d)
			}
			asks += len(p.PendingAsks())
		}
		if asks > 0 {
			fmt.Fprintf(out, "%d team change(s) wait for your OK (protocol, README, AGENTS.md): run sunstack migrate --host, or /sunstack:health\n", asks)
		}
		// --skip-binary: the binary was just replaced, and this is the new one
		// finishing the update, so an older updater needs no restart of its own.
		if skipBinary {
			restartConnector(out, hub.RestartService)
		}
	case "uninstall":
		setup.Uninstall(clis, steps)
	}
	if len(failed) > 0 {
		return &core.Error{Code: core.ExitFail, Reason: cmd + "_failed", Msg: strings.Join(failed, ", ")}
	}
	fmt.Fprintf(out, "sunstack: %s done\n", cmd)
	return nil
}

// followLog prints the event log, then keeps printing new lines with --follow.
func followLog(p *core.Project, id string, follow bool, out io.Writer) error {
	seen := 0
	for {
		lines := p.Events(id)
		for _, l := range lines[min(seen, len(lines)):] {
			fmt.Fprintln(out, l)
		}
		seen = len(lines)
		if !follow {
			return nil
		}
		time.Sleep(time.Second)
	}
}

// health prints project checks (when inside a project) and install checks.
func health(root string, out io.Writer) error {
	var cs []core.Check
	if p, err := core.FindProject(root); err == nil {
		cs = p.Health()
	} else {
		cs = append(cs, core.Check{Level: "fail", Area: "project", Msg: "no sunstack/ here or above", Fix: "sunstack init (sets up sunstack/ in the current folder)"})
	}
	cs = append(cs, installChecks()...)
	versions := []core.VersionInfo{core.TmuxVersion()}
	if cfg, err := core.LoadLaunch(); err == nil {
		versions = append(versions, cfg.LauncherVersions()...)
	} else {
		cs = append(cs, core.Check{Level: "warn", Area: "launch", Msg: err.Error()})
	}
	for _, v := range versions {
		level := "ok"
		if v.Warning != "" {
			level = "warn"
		}
		cs = append(cs, core.Check{Level: level, Area: "version", Msg: v.String()})
	}
	if c, ok := core.TriageCheck(time.Now()); ok {
		cs = append(cs, c)
	}
	cs = append(cs, core.DuplicateChecks()...)
	counts := core.IssueCounts(time.Now().Add(-24 * time.Hour))
	for _, code := range sortedCodes(counts) {
		if n := counts[code]; n >= 5 {
			cs = append(cs, core.Check{Level: "warn", Area: "issues", Msg: fmt.Sprintf("%s %d times in the last day", code, n), Fix: "sunstack issues --code " + code})
		}
	}
	failedN := 0
	for _, c := range cs {
		fmt.Fprintf(out, "%-4s %-8s %s\n", c.Level, c.Area, c.Msg)
		if c.Fix != "" {
			fmt.Fprintf(out, "              fix: %s\n", c.Fix)
		}
		if c.Level == "fail" {
			failedN++
		}
	}
	fmt.Fprintf(out, "\nwhat to do next: sunstack next\n")
	if failedN > 0 {
		return &core.Error{Code: core.ExitFail, Reason: "health", Msg: fmt.Sprintf("%d check(s) failed", failedN)}
	}
	return nil
}

// installChecks checks this host's install: the version and the CLIs'
// permission rules. health prints them; next ranks the failing ones.
func installChecks() []core.Check {
	var cs []core.Check
	cs = append(cs, core.Check{Level: "ok", Area: "install", Msg: "sunstack " + version})
	return append(cs, setup.Checks()...)
}

// nextCommand prints sunstack next: inside a team (or with --root) that
// team's ranked list; outside a team, what waits on this session (its host
// inbox and the tasks it sent) and a count of the rest; for hostWide (org
// --attention), what waits on the user across this host and the other hosts
// of its org. All add this host's install problems, a newer release and mail
// held on the hub.
func nextCommand(a *args, hostWide bool, stdout io.Writer) error {
	var items []core.Issue
	caller, all, scoped := "", "", false
	var own []core.Issue // a free session's own items, kept first
	var grants []core.GrantView
	p, err := core.FindProject(a.flags["root"])
	if err != nil && a.flags["root"] != "" {
		return err
	}
	switch {
	case err == nil && !hostWide:
		_, session := detectTool()
		if held := p.HeldBy(session, tmuxPane(), tmuxSocket()); len(held) > 0 {
			caller = held[0].ID
		}
		items = p.Next(caller, time.Now())
		// Work this session sent that now waits at a prompt in its recipient's pane.
		waits := p.WaitingOn(caller, "")
		if caller == "" {
			waits = p.WaitingOn("user", session)
		}
		items = append(waits, items...) // first among the user's items: work stands still until answered
		sessions, _ := core.ScanSessions()
		if is, ok := core.IdleIssue(p.IdleSessions(sessions, time.Now())); ok {
			items = append(items, is)
		}
		// The windows of this team's sessions: named after a program, or a folder gone.
		items = append(items, core.WindowIssues(sessions, func(s *core.HostSession) bool { return s.TeamRoot == p.Root })...)
		// A session (§39) sees its own work first (its agent's items, or a
		// free session's own inbox and open tasks), then its team's.
		if !a.has("team") && a.flags["root"] == "" && (caller != "" || core.IsSessionID(session)) {
			scoped, all = true, "sunstack next --all"
			if caller == "" {
				own = core.SessionNext(session)
				items = append(own, items...)
				own = append(own, waits...)
			}
		} else if a.flags["root"] != "" {
			all = fmt.Sprintf("sunstack next --root %q --all", a.flags["root"])
		} else if a.has("team") {
			all = "sunstack next --team --all"
		}
	case hostWide:
		grants = core.GrantViews(false)
		items, all = append(orgNext(), core.GrantIssues(grants)...), "sunstack org --attention --all"
	default:
		_, session := detectTool()
		items, all = core.SessionNext(session), "sunstack next --all"
	}
	if hostWide || a.has("host") {
		items = append(items, hostNext()...)
	}
	// This folder's formal checks whose covered files moved on (§44), and
	// the team root's when that is another folder.
	if !hostWide {
		roots := []string{}
		if wd, err := os.Getwd(); err == nil {
			roots = append(roots, wd)
		}
		if err == nil && (len(roots) == 0 || filepath.Clean(p.Root) != filepath.Clean(roots[0])) {
			roots = append(roots, p.Root)
		}
		for _, r := range roots {
			items = append(items, core.VerifyDrift(r)...)
		}
	}
	core.Rank(items, caller)
	if len(own) > 0 {
		// A free session's own inbox and tasks come right after the broken
		// checks, whatever their tier, so the team's items cannot push them
		// out of the top five.
		mine := map[string]bool{}
		for _, it := range own {
			mine[it.Text+"\x00"+it.Do] = true
		}
		var broken, first, rest []core.Issue
		for _, it := range items {
			switch {
			case it.Kind == "broken":
				broken = append(broken, it)
			case mine[it.Text+"\x00"+it.Do]:
				first = append(first, it)
			default:
				rest = append(rest, it)
			}
		}
		items = append(append(broken, first...), rest...)
	}
	if scoped && caller != "" {
		// This session's own next entry follows only the broken checks (a
		// halt among them stops new work).
		at := 0
		for at < len(items) && items[at].Kind == "broken" {
			at++
		}
		for i := at; i < len(items); i++ {
			if it := items[i]; it.Kind == "yours" && it.Owner == caller {
				copy(items[at+1:i+1], items[at:i])
				items[at] = it
				break
			}
		}
	}
	rename, renameOK := core.Issue{}, false
	if !hostWide {
		rename, renameOK = renameIssue(p)
	}
	if a.has("json") {
		if renameOK {
			items = append(items, rename)
		}
		if items == nil {
			items = []core.Issue{}
		}
		// The live grants follow the items, in a tier of their own.
		type row struct {
			core.Issue
			Grant *core.GrantView `json:"grant,omitempty"`
		}
		rows := []row{}
		for _, it := range items {
			rows = append(rows, row{Issue: it})
		}
		for i, g := range grants {
			rows = append(rows, row{core.Issue{Kind: "grant", Text: g.Text(), Do: g.EndCommand()}, &grants[i]})
		}
		b, _ := json.MarshalIndent(rows, "", "  ")
		fmt.Fprintln(stdout, string(b))
		return nil
	}
	max := 5
	if a.has("all") {
		max = 0
	}
	if len(items) == 0 && all == "sunstack next --all" {
		fmt.Fprint(stdout, "Nothing waits on this session.\n")
	} else {
		fmt.Fprint(stdout, core.NextText(items, max, all))
	}
	if len(grants) > 0 {
		fmt.Fprintf(stdout, "\nLive grants on this host: %d (for your information; end one you did not give)\n", len(grants))
	}
	for _, g := range grants {
		fmt.Fprintf(stdout, "  %s\n   end it: %s\n", g.Text(), g.EndCommand())
	}
	if renameOK {
		fmt.Fprintf(stdout, "This session: %s\n", rename.Text)
		if rename.Do != "" {
			fmt.Fprintf(stdout, "   do: %s\n", rename.Do)
		}
	}
	return nil
}

// hostNext is what concerns this whole host, not one session or team: the
// install, the issue log, duplicate sessions, a newer release and messages
// held on the hub. It is listed only when asked (next --host, org --attention).
func hostNext() []core.Issue {
	var items []core.Issue
	checks := installChecks()
	if c, ok := core.TriageCheck(time.Now()); ok {
		checks = append(checks, c)
	}
	checks = append(checks, core.DuplicateChecks()...)
	for _, c := range checks {
		if is, ok := core.CheckIssue(c); ok {
			items = append(items, is)
		}
	}
	// Every window on this host that holds a session.
	sessions, _ := core.ScanSessions()
	items = append(items, core.WindowIssues(sessions, nil)...)
	if latest := setup.CachedLatest(); latest != "" && setup.Older(version, latest) {
		items = append(items, core.Issue{Kind: "user", Owner: "user", Text: "sunstack " + latest + " is out; this host runs " + version, Do: "sunstack update"})
	}
	if held, err := hub.Held(); err == nil && len(held) > 0 {
		items = append(items, core.Issue{Kind: "user", Owner: "user", Text: fmt.Sprintf("%d message(s) from managed hosts are held on the hub", len(held)), Do: "sunstack hub held"})
	}
	return items
}

// killIdle (clean, kill --idle) closes the team's idle agent and free sessions, the panes
// whose CLI exited or whose session released its agent, and drops claims whose pane is
// closed (§16, §51), after one confirmation for the whole list.
//
// In a folder outside any team (no --root), it closes the free sessions of
// the folder's group instead: idle ones and those whose CLI exited.
func killIdle(a *args, stdin io.Reader, stdout io.Writer) error {
	var (
		list     func() []core.IdleSession
		closeOne func(core.IdleSession) (string, error)
		where    string // what the plan code is bound to
		rootFlag string // what the rerun command adds
		nothing  string
	)
	p, err := core.FindProject(a.flags["root"])
	var ce *core.Error
	switch {
	case err == nil:
		list = func() []core.IdleSession {
			sessions, _ := core.ScanSessions()
			return p.IdleSessions(sessions, time.Now())
		}
		closeOne = p.CloseIdle
		where, rootFlag = p.Root, " --root "+core.ShellQuote(p.Root)
		nothing = "sunstack: nothing to close (idle: an agent or free session at its prompt over 24h with nothing taken or staged, a pane sunstack opened whose CLI exited, a spawned session that released its agent, or a claim whose pane is closed)"
	case a.flags["root"] == "" && errors.As(err, &ce) && ce.Reason == "no_root":
		dir, werr := os.Getwd()
		if werr != nil {
			return err
		}
		scope := core.GroupScope(dir)
		list = func() []core.IdleSession {
			sessions, _ := core.ScanSessions()
			return core.FreeIdleSessions(scope, sessions, time.Now())
		}
		closeOne = core.CloseFreeIdle
		where = scope
		nothing = "sunstack: nothing to close here (no team: free sessions of this folder's group at their prompt over 24h with nothing taken, or whose CLI exited)"
	default:
		return err
	}
	idle, running := core.LeaveRunning(list())
	left := []string{}
	for _, s := range running {
		left = append(left, s.Name+" (pane "+s.Pane+"): a command still runs in its background, and closing it would end that")
		if !a.has("json") {
			fmt.Fprintln(stdout, "sunstack: left alone "+left[len(left)-1])
		}
	}
	preview := func(items []string, plan string) error {
		return json.NewEncoder(stdout).Encode(map[string]any{
			"schema": 1, "items": items, "plan": plan, "left_alone": left,
			"idle_after_seconds":     int(core.IdleAfter.Seconds()),
			"released_after_seconds": int(core.ReleasedAfter.Seconds()),
		})
	}
	if len(idle) == 0 {
		if a.has("json") {
			return preview([]string{}, "")
		}
		fmt.Fprintln(stdout, nothing)
		return nil
	}
	var names []string
	for _, s := range idle {
		switch {
		case s.Kind == core.IdleStale:
			names = append(names, s.Name) // its name already says the pane
		case s.For >= core.IdleAfter:
			names = append(names, fmt.Sprintf("%s (pane %s, idle %dd)", s.Name, s.Pane, int(s.For.Hours())/24))
		default:
			names = append(names, fmt.Sprintf("%s (pane %s)", s.Name, s.Pane))
		}
	}
	plan := "close " + strconv.Itoa(len(idle)) + " idle session(s), exited pane(s) or stale claim(s): " + strings.Join(names, ", ")
	code := idlePlanCode(where, idle)
	if a.has("json") {
		return preview(names, code)
	}
	rerun := "sunstack clean" + rootFlag + " --yes --plan " + code
	if want := a.flags["plan"]; want != "" && want != code {
		return &core.Error{Code: core.ExitClaim, Reason: "changed", Msg: "the list changed since it was shown, so nothing was closed; it now would " + plan + "; show the user this list, and on their yes run " + rerun}
	}
	if !a.has("yes") {
		if !setup.IsTerminal(os.Stdin) {
			return &core.Error{Code: core.ExitUsage, Reason: "confirm", Msg: "this will " + plan + "; rerun with " + rerun + " once the user has confirmed"}
		}
		if !setup.Confirm(stdin, stdout, "This will "+plan+". Continue?", false) {
			fmt.Fprintln(stdout, "sunstack: nothing closed")
			return nil
		}
	}
	// The user may have taken a while: close each only if it is still on the list.
	stillIdle := func(s core.IdleSession) bool {
		now, _ := core.LeaveRunning(list())
		for _, n := range now {
			if n.Key() == s.Key() {
				return true
			}
		}
		return false
	}
	var failed []string
	closed := 0
	for _, s := range idle {
		if !stillIdle(s) {
			fmt.Fprintf(stdout, "sunstack: left alone %s (no longer idle)\n", s.Name)
			continue
		}
		msg, err := closeOne(s)
		if err != nil {
			failed = append(failed, s.Name+": "+err.Error())
			continue
		}
		closed++
		fmt.Fprintf(stdout, "sunstack: %s\n", msg)
	}
	if len(failed) > 0 {
		// A kill can close the pane and still fail to drop its claim or put
		// its messages back: the error itself says which.
		return &core.Error{Code: core.ExitFail, Reason: "kill", Msg: fmt.Sprintf("%d of %d done; problems: %s", closed, len(idle), strings.Join(failed, "; "))}
	}
	return nil
}

// idlePlanCode names clean's list by what each entry is and where, so a
// later clean --yes --plan closes only the list the user saw.
func idlePlanCode(root string, idle []core.IdleSession) string {
	keys := make([]string, len(idle))
	for i, s := range idle {
		keys[i] = s.Key()
	}
	sort.Strings(keys)
	h := sha256.Sum256([]byte(root + "\n" + strings.Join(keys, "\n")))
	return hex.EncodeToString(h[:4])
}

// orgNext is what waits on the user across this host's teams and the org's
// other hosts.
func orgNext() []core.Issue {
	o := core.BuildOrg()
	items := o.Next()
	if v := hub.LoadView(time.Now()); v != nil {
		for _, h := range v.Hosts {
			if h.You || h.Org == nil {
				continue
			}
			own, _ := hub.Split(h.Org, o)
			for _, t := range own.Attention {
				items = append(items, core.Issue{Kind: "user", Owner: "user", Text: t, Do: "on " + h.Name})
			}
		}
	}
	return items
}

// whoamiText prints the session state of each claim this session holds.
func whoamiText(p *core.Project, held []core.Held) string {
	var b strings.Builder
	for _, h := range held {
		if h.ByPane {
			fmt.Fprintf(&b, "This tmux pane holds %s, claimed from a different CLI session ID (for example before /clear). If that was this session, it is yours; otherwise ask the user.\n", h.L.Label(h.ID))
		} else {
			fmt.Fprintf(&b, "This session holds %s.\n", h.L.Label(h.ID))
		}
		b.WriteString(strings.TrimPrefix(p.StateText(h.ID, h.L.Token, h.L.Task), "\n"))
	}
	return b.String()
}

// haltFirst puts the halt banner ahead of everything a hook says.
func haltFirst(p *core.Project) string {
	if h := p.HaltLine(); h != "" {
		return h + "\n"
	}
	return ""
}

// pillarCap bounds each agent's pillar text in the SessionStart hook.
const pillarCap = 4096

// rulesText gives back each held agent's effective pillars and unaligned
// directives after compaction (§16.3), so an agent that acts before it
// reloads its identity still has its rules.
func rulesText(p *core.Project, held []core.Held) string {
	var b strings.Builder
	boards := p.LoadBoards()
	seen := map[string]bool{}
	for _, h := range held {
		if seen[h.ID] {
			continue
		}
		seen[h.ID] = true
		pillars, err := p.Pillars(h.ID)
		if err != nil {
			continue
		}
		if len(pillars) > pillarCap {
			cut := strings.LastIndex(pillars[:pillarCap], "\n")
			pillars = pillars[:cut+1] + fmt.Sprintf("... run sunstack pillar %s for the rest\n", h.ID)
		}
		fmt.Fprintf(&b, "===== pillars of %s (follow them now, before the reload) =====\n%s", h.ID, pillars)
		for _, d := range boards.Unaligned(h.ID) {
			fmt.Fprintf(&b, "not aligned: %s %s %s\n", d.Key, d.Date, d.Text)
		}
	}
	return b.String()
}

// migrateNote runs a team's safe migration steps at as, and tells the session
// what it changed and which steps wait for the user.
func migrateNote(p *core.Project) string {
	done, err := p.Migrate(false)
	asks := p.PendingAsks()
	if err == nil && len(done) == 0 && len(asks) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n===== migration (this team was made by an older sunstack) =====\n")
	if err != nil {
		fmt.Fprintf(&b, "warning: %v\n", err)
	}
	for _, d := range done {
		fmt.Fprintf(&b, "done: %s\n", d)
	}
	for _, a := range asks {
		fmt.Fprintf(&b, "needs the user's OK: %s\n", a)
	}
	if len(asks) > 0 {
		b.WriteString("Ask the user once; on yes run: sunstack migrate --apply all --root \"" + p.Root + "\"\n")
	}
	if len(done) > 0 || len(asks) > 0 {
		b.WriteString("Then tell the user which files changed, to commit them.\n")
	}
	return b.String()
}

// printWaiting tells a sender which recipients of its work wait at a prompt
// in their pane, so it can tell the user at once.
func printWaiting(w io.Writer, is []core.Issue) {
	for _, it := range is {
		fmt.Fprintf(w, "===== waiting on the user: %s; %s =====\n", it.Text, it.Do)
	}
}

func printMessages(w io.Writer, ms []*core.Message) {
	// Messages come from other agents and hosts: control characters are
	// made visible, never passed to the terminal.
	var b strings.Builder
	stdout := &b
	defer func() { io.WriteString(w, core.VisibleControls(b.String())) }()
	if len(ms) == 0 {
		fmt.Fprintln(stdout, "no messages")
	}
	for _, m := range ms {
		from := m.From
		if m.Via != "" {
			from += " (via " + m.Via + ")"
		}
		fmt.Fprintf(stdout, "===== %s (%s) =====\nfrom: %s\ntype: %s\nat: %s\n", m.ID, m.State, from, m.Type, m.At)
		if m.FromSession != "" {
			fmt.Fprintf(stdout, "from_session: %s\n", m.FromSession)
		}
		if m.ReplyTo != "" {
			fmt.Fprintf(stdout, "reply_to: %s\n", m.ReplyTo)
		}
		if m.Follows != "" {
			fmt.Fprintf(stdout, "follows: %s\n", m.Follows)
		}
		if m.Replaces != "" {
			fmt.Fprintf(stdout, "replaces: %s (close it once this is taken)\n", m.Replaces)
		}
		if m.ReplacedBy != "" {
			fmt.Fprintf(stdout, "replaced by %s: its sender says this one no longer holds\n", m.ReplacedBy)
		}
		if m.Returned != "" {
			label, at := m.ReturnedBy()
			fmt.Fprintf(stdout, "returned: by %s, %s ago, unfinished\n", label, core.Ago(at))
		}
		fmt.Fprintf(stdout, "\n%s\n", strings.TrimRight(m.Body, "\n"))
	}
}

func sessionStartContext(stdout io.Writer, ctx string) {
	writeHookContext(stdout, "SessionStart", ctx, "For more, run sunstack whoami, then sunstack pillar <id> and sunstack board before continuing.")
}

func hookContext(stdout io.Writer, ctx string) {
	writeHookContext(stdout, "UserPromptSubmit", ctx, "For more, run sunstack whoami, then sunstack inbox <id> for each agent and sunstack check --session.")
}

// Leave room under the hook's 10,000-character limit even after JSON escaping.
func writeHookContext(stdout io.Writer, event, ctx, more string) {
	if encoded, _ := json.Marshal(ctx); len(encoded) > 9800 {
		r := []rune(ctx)
		n := sort.Search(min(len(r), 9501), func(i int) bool {
			b, _ := json.Marshal(string(r[:i]))
			return len(b) > 9500
		})
		ctx = string(r[:n-1])
		if i := strings.LastIndexAny(ctx, "\n;"); i > 0 {
			ctx = ctx[:i]
		}
		ctx += "\n… " + more
	}
	b, _ := json.Marshal(map[string]any{"hookSpecificOutput": map[string]string{"hookEventName": event, "additionalContext": ctx}})
	fmt.Fprintln(stdout, string(b))
}

// attach brings a session's pane forward on its tmux server, then switches
// to it inside tmux on that server, attaches outside tmux on a terminal,
// and otherwise prints the command: it never nests tmux.
func attach(at *core.AttachPlace, stdout io.Writer) error {
	tm := func(args ...string) error {
		return exec.Command("tmux", append([]string{"-S", at.Socket}, args...)...).Run()
	}
	_ = tm("select-window", "-t", at.Pane)
	_ = tm("select-pane", "-t", at.Pane)
	same := func(a, b string) bool {
		ra, _ := filepath.EvalSymlinks(a)
		rb, _ := filepath.EvalSymlinks(b)
		return a == b || (ra != "" && ra == rb)
	}
	command := "tmux -S " + at.Socket + " attach -t " + at.Session
	switch mine := tmuxSocket(); {
	case mine != "" && same(mine, at.Socket):
		to := []string{"switch-client", "-t", at.Pane}
		if client := core.UserClient(at.Socket, os.Getenv("TMUX_PANE")); client != "" {
			to = append(to, "-c", client)
		}
		if err := tm(to...); err != nil {
			return &core.Error{Code: core.ExitFail, Reason: "tmux", Msg: "could not switch to " + at.Pane + ": " + err.Error()}
		}
		fmt.Fprintf(stdout, "sunstack: switched to %s (%s, pane %s)\n", at.Label, at.Session, at.Pane)
	case mine == "" && term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd())):
		cmd := exec.Command("tmux", "-S", at.Socket, "attach", "-t", at.Session)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
		return cmd.Run()
	default:
		fmt.Fprintf(stdout, "sunstack: %s is in %s, pane %s, on another tmux server; to open it:\n  %s\n", at.Label, at.Session, at.Pane, command)
	}
	return nil
}

// remoteSpawn reads a spawn on another host (§20.4) from the arguments:
// <host>:<team>/<agent>, --free --team <host>:<team>, or --free --beside
// <host>:<session ID>. ok is false for a spawn on this host.
func remoteSpawn(a *args) (string, hub.SpawnArgs, bool, error) {
	sa := hub.SpawnArgs{Tool: a.flags["tool"], Task: a.flags["task"], Name: a.flags["name"], Note: a.flags["note"], Dir: a.flags["dir"], Free: a.has("free")}
	var host string
	switch {
	case !sa.Free && len(a.pos) == 1:
		h, addr, ok := hub.SplitAddress(a.pos[0])
		if !ok {
			return "", sa, false, nil
		}
		team, agent, ok := strings.Cut(addr, "/")
		if !ok || core.IsSessionID(addr) {
			return "", sa, true, &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "spawn on another host as <host>:<team>/<agent>"}
		}
		host, sa.Team, sa.Agent = h, team, agent
		if a.has("brief") {
			b, err := readBody(a.flags["brief"])
			if err != nil {
				return "", sa, true, err
			}
			if err := core.CheckBrief(b); err != nil {
				return "", sa, true, err
			}
			sa.Brief = b
		}
	case sa.Free && strings.Contains(a.flags["team"], ":"):
		h, team, _ := strings.Cut(a.flags["team"], ":")
		host, sa.Team = h, team
	case sa.Free && strings.Contains(a.flags["beside"], ":"):
		h, sid, _ := strings.Cut(a.flags["beside"], ":")
		if !core.IsSessionID(sid) {
			return "", sa, true, &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "beside a session on another host: --beside <host>:<session ID>"}
		}
		host, sa.Beside = h, sid
	default:
		return "", sa, false, nil
	}
	if a.has("place") || a.has("window") || a.has("over-cap") || a.has("root") {
		return "", sa, true, &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "a spawn on another host always goes to the team's home, within its cap"}
	}
	for _, flag := range []string{"read-only", "full-auto", "model", "effort", "title"} {
		if a.has(flag) {
			return "", sa, true, &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "--" + flag + " is not supported for a spawn on another host"}
		}
	}
	return host, sa, true, nil
}

// spawnOnHost asks another host to start a session, after the user's yes:
// it starts a paid session.
func spawnOnHost(host string, sa hub.SpawnArgs, yes, asJSON bool, stdin io.Reader, stdout io.Writer) error {
	if err := hub.CanAsk(host, "spawn"); err != nil {
		return err
	}
	what := "a free " + orDefault(sa.Tool, core.DefaultCLI()) + " session"
	switch {
	case sa.Agent != "":
		what = sa.Agent + " of " + sa.Team
	case sa.Beside != "":
		what += " beside session " + sa.Beside
	default:
		what += " in " + sa.Team
	}
	if !yes {
		if !setup.IsTerminal(os.Stdin) {
			return &core.Error{Code: core.ExitUsage, Reason: "confirm", Msg: "this starts " + what + " on " + host + "; rerun with --yes once the user has confirmed"}
		}
		if !setup.Confirm(stdin, stdout, "Start "+what+" on "+host+"? It starts a paid session.", false) {
			fmt.Fprintln(stdout, "sunstack: nothing started")
			return nil
		}
	}
	r, err := hub.Spawn(host, sa, core.NewOpInfo("user"))
	if err != nil {
		return err
	}
	if asJSON {
		return json.NewEncoder(stdout).Encode(r)
	}
	fmt.Fprintf(stdout, "sunstack: started %s on %s in %s, pane %s\n", r.Label, host, r.Place, r.Pane)
	if !r.Running {
		fmt.Fprintf(stdout, "warning: it was not seen running a few seconds after launch; it may be at a login or trust prompt there (sunstack peek %s:%s)\n", host, r.Label)
	}
	return nil
}

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

// hostWaitingLines are the prompt hook's lines for a session's host inbox:
// new messages, and taken ones not finished.
func hostWaitingLines(sid string) []string {
	fresh, taken, oldest := core.HostWaiting(sid)
	var out []string
	if fresh > 0 {
		out = append(out, fmt.Sprintf("%d new message(s) are waiting for this session", fresh))
	}
	if taken > 0 {
		out = append(out, fmt.Sprintf("%d message(s) taken for this session are not finished%s", taken, core.TakenAge(oldest)))
	}
	return out
}

// agentSession says whether this runs from an agent's CLI session.
func agentSession() bool { return core.CallerCLI().Agent }

// sessionNameLine names this session for the prompt hook (§36): its claim in
// the team, from the claim files alone, else the label sunstack gave a free
// session. Only that label needs tmux, under a hard one-second bound, so a
// stalled tmux never holds up a prompt. Outside a team it names only a
// labeled free session.
func sessionNameLine(p *core.Project, sid string) string {
	team := ""
	if p != nil {
		team = filepath.Base(p.Root)
		if tf, ok := p.Team(); ok && tf.Name != "" {
			team = tf.Name
		}
		if names := claimNames(p, sid); len(names) > 0 {
			more := ""
			if len(names) > 1 {
				more = fmt.Sprintf(" and %d more", len(names)-1)
			}
			return "[sunstack] this session: " + names[0] + more + " in " + team + ". "
		}
	}
	label := paneLabel()
	switch {
	case p == nil && label == "":
		return ""
	case p == nil:
		return "[sunstack] this session: " + label + " (no agent). "
	case label != "":
		return "[sunstack] this session: " + label + " (no agent) in " + team + ". "
	}
	return "[sunstack] this session holds no agent in " + team + ". "
}

// claimNames are the <id>_<task> names of this session's claims in the
// team, by session ID, else by pane for a claim with no session ID.
func claimNames(p *core.Project, sid string) []string {
	pane := tmuxPane()
	var names []string
	for _, id := range p.Agents() {
		claims, _ := p.Claims(id)
		for _, c := range claims {
			if (sid != "" && c.Session == sid) || (c.Session == "" && pane != "" && c.TmuxPane == pane && c.TmuxSocket == tmuxSocket()) {
				names = append(names, c.Label(id))
			}
		}
	}
	return names
}

// claimTitles are the titles (§48) of this session's claims in the team,
// found as claimNames finds them.
func claimTitles(p *core.Project, sid string) []string {
	pane := tmuxPane()
	var titles []string
	for _, id := range p.Agents() {
		claims, _ := p.Claims(id)
		for _, c := range claims {
			if (sid != "" && c.Session == sid) || (c.Session == "" && pane != "" && c.TmuxPane == pane && c.TmuxSocket == tmuxSocket()) {
				titles = append(titles, c.Title(p, id))
			}
		}
	}
	return titles
}

// sessionLink uses the caller's own claim or pane, never a destination
// supplied by --root. A plain terminal has no session to link.
// resumeSend is sunstack send <session id> --resume: a session that does
// not run is started again in a tmux pane and given the message, in one
// step. A free session gets the text as drive types a prompt; an agent
// session gets the message in its inbox and the check line. --temp waits
// for the reply and closes the pane this call opened.
func resumeSend(a *args, sid string, opts core.SendOptions, who string, waitFor time.Duration, stdout, stderr io.Writer) error {
	fail := func(reason, format string, v ...any) error {
		return &core.Error{Code: core.ExitFail, Reason: reason, Msg: fmt.Sprintf(format, v...)}
	}
	d, err := core.SessionFacts(sid, false)
	if err != nil {
		return err
	}
	if d.Reach != "resume" {
		return fail(orDefault(d.ReachReason, "running"), "session %s is not resumed (reach %s): %s", d.ID, d.Reach, d.ReachFix)
	}
	temp, wait := a.has("temp"), a.has("wait") || a.has("temp")
	if temp && d.Agent != "" {
		return &core.Error{Code: core.ExitUsage, Reason: "agent_session", Msg: fmt.Sprintf("%s works as %s: --temp is for a session with no agent. Resume it without --temp, and end it with sunstack dismiss", d.ID, d.Agent)}
	}
	if who != "" {
		if err := core.UseGrant(who, a.flags["grant"], "resume", core.LocalTarget(d.ID, d.Folder)); err != nil {
			return err
		}
	}
	// Never silent: it says what it starts before it starts it.
	fmt.Fprintf(stderr, "sunstack: resuming %s session %s (%s): this starts a paid model session\n", d.Tool, d.ID, d.Folder)
	r, err := core.Reopen(core.ReopenOptions{SessionID: d.ID, Socket: tmuxSocket(), Server: tmuxServer(), Caller: tmuxPane(), Place: a.flags["place"], Near: a.flags["near"]})
	if e, ok := err.(*core.Error); ok && e.Reason == "unconfirmed" {
		e.Msg += ". " + core.ResumeTextLost
	}
	if err != nil {
		return err
	}
	result := map[string]any{"schema": 1, "to": d.ID, "delivery": "after_resume", "pane": r.Pane, "where": r.Where, "tool": r.Tool, "temp": temp}
	finish := func(err error) error {
		if e, ok := err.(*core.Error); ok {
			// The session runs in its pane now, whatever happened after.
			e.Msg += fmt.Sprintf("; the session was resumed in pane %s (%s) and stays there", r.Pane, orDefault(r.Where, "an unverified location"))
			return e
		}
		if err != nil {
			return err
		}
		if a.has("json") {
			return json.NewEncoder(stdout).Encode(result)
		}
		fmt.Fprintf(stdout, "sunstack: resumed %s session %s in tmux pane %s at %s\n", r.Tool, d.ID, r.Pane, orDefault(r.Where, "an unverified location"))
		fmt.Fprintf(stdout, "delivery: after_resume\n")
		if reply, _ := result["reply"].(string); reply != "" {
			fmt.Fprintln(stdout, reply)
		}
		if note, _ := result["pane_closed"].(string); note != "" {
			fmt.Fprintf(stdout, "sunstack: %s\n", note)
		}
		return nil
	}
	id, dr, err := core.ResumeDeliver(r, opts, wait, waitFor, tmuxSocket(), tmuxPane(), sessionLink())
	if id != "" {
		result["id"] = id
	}
	if dr != nil && dr.Note != "" {
		fmt.Fprintf(stderr, "sunstack: %s\n", dr.Note)
	}
	if err != nil {
		return finish(err)
	}
	if wait {
		result["reply"] = dr.Reply
	}
	if temp {
		if closed, why := core.CloseTempPane(r.Socket, r.Pane, r.Tool); closed {
			result["pane_closed"] = "the temporary pane " + r.Pane + " was closed; the session's record stays, and it can be resumed again"
			result["closed"] = true
		} else {
			result["pane_closed"] = "the temporary pane " + r.Pane + " was left open: " + why
			result["closed"] = false
		}
	}
	return finish(nil)
}

// trustOwn is sunstack prompts trust-own <pane>: at Codex's hook review in
// that one pane of the caller's tmux server, trust Sunstack's own hooks and
// leave every other hook as it is (core.TrustOwnHooks). It changes no host
// setting: --codex-hooks stays the user's.
func trustOwn(a *args, stdout io.Writer) error {
	if len(a.pos) != 2 || !strings.HasPrefix(a.pos[1], "%") || a.has("codex-hooks") || a.has("claude-folders") || a.has("claude-picks") || a.has("codex-picks") {
		return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "usage: sunstack prompts trust-own <pane> [--json], with the tmux pane ID (%N) of the Codex session at its hook review"}
	}
	r, err := core.TrustOwnHooks(tmuxSocket(), a.pos[1])
	if r != nil {
		if a.has("json") {
			_ = json.NewEncoder(stdout).Encode(r)
		} else {
			for _, h := range r.Hooks {
				line := fmt.Sprintf("%-7s %s %d  %s  %s", h.Result, h.Event, h.Index, h.Source, h.Command)
				if h.Why != "" {
					line += "  (" + h.Why + ")"
				}
				fmt.Fprintln(stdout, core.VisibleControls(line))
			}
			fmt.Fprintf(stdout, "sunstack: %d hook(s) trusted, %d left untrusted in pane %s\n", r.Trusted, r.Left, r.Pane)
			if r.Closed {
				fmt.Fprintln(stdout, "sunstack: the hook review was closed, so the session goes on. A hook left untrusted does not run until the user reviews it there (/hooks)")
			}
		}
	}
	return err
}

// killRemote is sunstack kill <host>:<session id> --yes: the other host
// closes that one session's pane, or says why it closed nothing. It travels
// as a spawn request, so that host accepts it only from a host its user
// trusted (org trust) and did not restrict, and it runs kill's own checks
// itself (core.CloseSession). Like kill here, it closes the pane at once,
// whatever the session is doing. A Claude Code or Codex session asks under a
// grant that covers resume for that host: what may start a session there
// may close one.
func killRemote(a *args, host, sid string, stdin io.Reader, stdout io.Writer) error {
	to := host + ":" + sid
	if !core.IsSessionID(sid) {
		return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "kill on another host takes <host>:<session ID> (sunstack sessions --host " + host + " lists them)"}
	}
	if a.has("idle") || a.has("root") || a.has("plan") || a.has("expect") {
		return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "kill on another host takes --yes, and --grant from a Claude Code or Codex session: the address names the session, and " + host + " checks it"}
	}
	plan := "ask " + host + " to close the tmux pane of session " + sid + " at once (unsaved work in it is lost)"
	if !a.has("yes") {
		if !setup.IsTerminal(os.Stdin) {
			return &core.Error{Code: core.ExitUsage, Reason: "confirm", Msg: "this will " + plan + "; rerun with --yes once the user has confirmed"}
		}
		if !setup.Confirm(stdin, stdout, "This will "+plan+". Continue?", false) {
			fmt.Fprintln(stdout, "sunstack: nothing closed")
			return nil
		}
	}
	who, _ := asker()
	if who != "" {
		if err := core.UseGrant(who, a.flags["grant"], "resume", core.GrantTarget{Host: host, Session: sid}); err != nil {
			if e, ok := err.(*core.Error); ok {
				e.Msg = "closing a session on another host goes under a grant that covers resume for it. " + e.Msg
			}
			return err
		}
	}
	r, err := hub.Close(host, sid, core.NewOpInfo(core.OpBasis(who, a.flags["grant"])))
	if err != nil {
		if e, ok := err.(*core.Error); ok && a.has("json") {
			_ = json.NewEncoder(stdout).Encode(map[string]any{"schema": 1, "to": to, "result": "refused", "reason": e.Reason, "message": e.Msg})
		}
		return err
	}
	if a.has("json") {
		return json.NewEncoder(stdout).Encode(map[string]any{"schema": 1, "to": to, "result": "closed", "session": r.Session, "tool": r.Tool, "pane": r.Pane, "where": r.Where})
	}
	fmt.Fprintf(stdout, "sunstack: closed session %s on %s (pane %s); its record stays, and it can be resumed again\n", sid, host, r.Pane)
	return nil
}

// resumeRemote is sunstack send <host>:<session id> --resume: the other
// host resumes the session in its folder's home there and gives it the
// text. It travels as a spawn request, so that host accepts it only from a
// host its user trusted (org trust) and did not restrict.
func resumeRemote(a *args, to, body string, stdout, stderr io.Writer) error {
	host, sid, _ := hub.SplitAddress(to)
	if !core.IsSessionID(sid) {
		return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "--resume on another host takes <host>:<session ID> (sunstack sessions --host " + host + " lists them)"}
	}
	if a.has("wait") || a.has("near") || a.has("place") {
		return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "on another host a session is resumed in its folder's home there, with no --wait, --near or --place: read its reply with sunstack session " + to + " --chat (--temp makes that host close the pane after the reply)"}
	}
	temp := a.has("temp")
	if strings.TrimSpace(body) == "" {
		return &core.Error{Code: core.ExitUsage, Reason: "missing_arguments", Msg: "the message text is empty"}
	}
	// The user's yes: a grant for a Claude Code or Codex session, the
	// command itself for the user in a terminal.
	who, _ := asker()
	if who != "" {
		if err := core.UseGrant(who, a.flags["grant"], "resume", core.GrantTarget{Host: host, Session: sid}); err != nil {
			return err
		}
	}
	fmt.Fprintf(stderr, "sunstack: resuming session %s on %s: this starts a paid model session there\n", sid, host)
	r, err := hub.Resume(host, sid, body, temp, core.NewOpInfo(core.OpBasis(who, a.flags["grant"])))
	if err != nil {
		return err
	}
	// A host before --temp across hosts resumes and leaves the pane.
	left := ""
	if temp && !r.Temp {
		left = host + " does not close the pane after the reply (a version before --temp across hosts, or a managed host): close it with sunstack kill " + to + " --yes once its reply is in"
	}
	if a.has("json") {
		out := map[string]any{"schema": 1, "to": to, "delivery": "after_resume", "pane": r.Pane, "where": r.Place, "temp": r.Temp}
		if left != "" {
			out["pane_left"] = left
		}
		return json.NewEncoder(stdout).Encode(out)
	}
	fmt.Fprintf(stdout, "sunstack: resumed session %s on %s in %s, pane %s\ndelivery: after_resume (sunstack session %s --chat reads its reply)\n", sid, host, r.Place, r.Pane, to)
	if r.Temp {
		fmt.Fprintf(stdout, "sunstack: %s closes pane %s once the reply is in and its input box is empty; the session's record stays\n", host, r.Pane)
	}
	if left != "" {
		fmt.Fprintf(stdout, "warning: %s\n", left)
	}
	return nil
}

// asker is the calling CLI session when the caller is one: it acts outside
// its own team and folder only under a grant. Empty for the user in a
// terminal. A CLI session whose ID is not known yet is "-", which no grant
// names.
func asker() (session, dir string) {
	c := core.Caller()
	if !c.Agent {
		return "", ""
	}
	dir, _ = os.Getwd()
	if core.IsSessionID(c.Session) {
		return c.Session, dir
	}
	return "-", dir
}

func sessionLink() *core.SessionLink {
	tool, sid := detectTool()
	if !core.IsSessionID(sid) {
		return nil
	}
	name := ""
	if p, err := core.FindProject(""); err == nil {
		if names := claimNames(p, sid); len(names) == 1 {
			name = names[0]
		}
	}
	if name == "" {
		name = paneLabel()
	}
	if name == "" {
		name, _ = core.SessionTitle(tool, sid)
	}
	return &core.SessionLink{SessionID: sid, Name: name}
}

// paneTitle is the title sunstack gave a pane's free session (§48), else
// its label, for one named before titles existed.
func paneTitle(pane, socket string) string {
	if t := paneOptionAt(pane, socket, "@sunstack_title"); t != "" {
		return t
	}
	return paneOptionAt(pane, socket, "@sunstack_label")
}

// paneLabel is the label sunstack gave this pane's free session, read under
// a hard one-second bound so a stalled tmux never holds anything up. It runs
// on every prompt (the hook), so it never scans the host for the pane.
func paneLabel() string { return paneMarks().Name }

// paneMarks are this pane's @sunstack_label and @sunstack_launcher, read
// once in one tmux call under the same bound.
var paneMarks = sync.OnceValue(func() core.Ran {
	pane := tmuxPane()
	if pane == "" {
		return core.Ran{}
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "tmux", core.TmuxArgs(tmuxSocket(), "display-message", "-p", "-t", pane, "#{@sunstack_label}\t#{@sunstack_launcher}\t#{@sunstack_started_by}\t"+core.PlaceFormat)...)
	cmd.WaitDelay = 200 * time.Millisecond
	out, err := cmd.Output()
	if err != nil {
		return core.Ran{}
	}
	label, rest, _ := strings.Cut(string(out), "\t")
	launcher, rest, _ := strings.Cut(rest, "\t")
	starter, raw, _ := strings.Cut(rest, "\t")
	tool, _ := detectTool()
	r := core.Ran{Name: strings.TrimSpace(label), Pane: pane, Launcher: core.LauncherMark(strings.TrimSpace(launcher)), Place: core.ParsePlace(tmuxSocket(), pane, tool, raw)}
	if r.Launcher != "" {
		r.StartedBy = core.StarterMark(starter, launcher)
	}
	return r
})

// recordRan keeps what this session is while it runs (its name, its pane
// on this host's tmux, the launcher sunstack started it with), so the closed
// list still has them after it ends. The prompt hook calls it.
func recordRan(sid string) {
	pane := os.Getenv("TMUX_PANE") // the hook runs in the session's own pane
	if sid == "" || pane == "" {
		return
	}
	core.RecordRan(sid, paneMarks())
}

// callerPlace is this session's pane and tmux socket. A Codex command runs
// away from its pane's terminal, so when the tmux variables and the parent
// processes do not tell, the host scan's pairing of the thread with its
// pane does (v0.19.17). The scan is slow: only name and next use this.
var callerPlace = sync.OnceValues(func() (pane, socket string) {
	if pane = tmuxPane(); pane != "" {
		return pane, tmuxSocket()
	}
	if tool, sid := detectTool(); core.CLICommandsApart(tool) {
		return core.PaneOfSession(sid)
	}
	return "", ""
})

// paneOptionAt reads one of a pane's options under the same bound.
func paneOptionAt(pane, socket, option string) string {
	if pane == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "tmux", core.TmuxArgs(socket, "show-options", "-p", "-v", "-t", pane, option)...)
	cmd.WaitDelay = 200 * time.Millisecond // never wait on a stalled tmux's pipes
	if out, err := cmd.Output(); err == nil {
		return strings.TrimSpace(string(out))
	}
	return ""
}

// renameIssue suggests renaming this session to its Sunstack name when its
// title differs (§38). Only the user can rename a session.
func renameIssue(p *core.Project) (core.Issue, bool) {
	tool, sid := detectTool()
	name := ""
	if p != nil {
		if titles := claimTitles(p, sid); len(titles) > 0 {
			name = titles[0]
		}
	}
	if name == "" {
		name = paneTitle(callerPlace())
	}
	if name == "" {
		return nameIssue(tool, sid)
	}
	text, do, ok := renameStep(tool, sid, name)
	if !ok {
		// Nothing to do, but the next skill still checks that the name
		// fits the work and the naming standard, so it is shown.
		if title, known := core.SessionTitle(tool, sid); known && title == name {
			return core.Issue{Kind: "info", Owner: "user", Text: "named " + name + " (the CLI title matches)"}, true
		}
		return core.Issue{}, false
	}
	return core.Issue{Kind: "yours", Owner: "user", Text: text, Do: do}, true
}

// sunstackTitle is the title Sunstack gives this session: its claim's, else
// its pane's.
func sunstackTitle(p *core.Project, sid, pane, socket string) string {
	if p != nil {
		if titles := claimTitles(p, sid); len(titles) > 0 {
			return titles[0]
		}
	}
	return paneTitle(pane, socket)
}

// renameLine is the /rename line that titles this session as Sunstack would
// with that label: <project>/<id>:<label> for an agent session, else
// <project>/<label>, the project being that of dir.
func renameLine(p *core.Project, sid, dir, label string) string {
	if p != nil {
		if titles := claimTitles(p, sid); len(titles) > 0 {
			who, _, _ := strings.Cut(titles[0], ":")
			return "/rename " + who + ":" + label
		}
	}
	return "/rename " + core.Title(core.FolderSlug(dir), label, "")
}

// retitleLater starts the detached step that types /rename <title> in this
// session's own pane after its turn, once the pane is proven to be its own.
func retitleLater(p *core.Project, sid, pane, socket, title string) error {
	own, err := core.OwnPane(sid, pane, socket, title)
	if err != nil {
		var e *core.Error
		if errors.As(err, &e) {
			return errors.New(e.Msg)
		}
		return err
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	args := []string{"name", "--typing", title, "--pane", pane, "--socket", socket, "--pid", strconv.Itoa(own.PID)}
	if p != nil {
		args = append(args, "--root", p.Root)
	}
	cmd := exec.Command(self, args...)
	// The step must not depend on this variable: Codex gives it to no command.
	cmd.Env = slices.DeleteFunc(os.Environ(), func(e string) bool { return strings.HasPrefix(e, "TMUX_PANE=") })
	detach(cmd)
	return cmd.Start()
}

// nameIssue suggests a name for a Claude Code or Codex session Sunstack has
// no name for. In tmux that is sunstack name, with the CLI title when it is
// a free label, else a <label> for the model to pick from the session's
// work. Where no pane can be seen Sunstack cannot keep a name, so only the
// /rename line is given, and the text says what was not checked.
func nameIssue(tool, sid string) (core.Issue, bool) {
	if tool == "" {
		return core.Issue{}, false
	}
	title, known := core.SessionTitle(tool, sid)
	pane, socket := callerPlace()
	dir, _ := os.Getwd()
	if pane == "" {
		where := "no tmux pane of it was found, so only the CLI title names it"
		if core.CLISandboxed(tool) {
			where = "the " + core.CLILabel(tool) + " sandbox hides its tmux pane, so whether sunstack has a name for it was not checked"
		}
		if core.OwnTitle(core.FolderSlug(dir), title) {
			return core.Issue{Kind: "info", Owner: "user", Text: fmt.Sprintf("titled %q (%s)", title, where)}, true
		}
		text := "this session has no title"
		switch {
		case title != "":
			text = fmt.Sprintf("this session is titled %q", title)
		case !known:
			text = "this session's title could not be read"
		}
		label := "<label>"
		if core.ValidLabel(title) {
			label = title
		}
		return core.Issue{Kind: "yours", Owner: "user", Text: text + " (" + where + ")", Do: renameLine(nil, "", dir, label)}, true
	}
	if paneOptionAt(pane, socket, "@sunstack") != "" {
		return core.Issue{}, false // an agent's pane, named in its own team
	}
	label := "<label>"
	if core.ValidLabel(title) && core.LabelFree(socket, pane, title) {
		label = title
	}
	text := "this session has no Sunstack name"
	if title != "" {
		text += fmt.Sprintf(" (titled %q)", title)
	}
	return core.Issue{Kind: "yours", Owner: "user", Text: text + "; its title in the CLI is then set with " + renameLine(nil, "", dir, label), Do: "sunstack name " + label}, true
}

// renameStep says how the user renames the CLI session sid to name, when
// its title is known and differs; ok is false when there is nothing to do.
// Claude Code and Codex (0.166 and later) both take /rename <name>.
func renameStep(tool, sid, name string) (text, do string, ok bool) {
	if name == "" || tool == "" {
		return "", "", false
	}
	title, known := core.SessionTitle(tool, sid)
	if !known || title == name {
		return "", "", false
	}
	text = "this session has no title"
	if title != "" {
		text = fmt.Sprintf("this session is titled %q", title)
	}
	return text + "; Sunstack calls it " + name, "/rename " + name, true
}

// printPrompt shows what the trust watch did, if anything (§37).
func printPrompt(w io.Writer, line string) {
	if line != "" {
		fmt.Fprintln(w, "sunstack: "+line)
	}
}

// printLaunch says which launcher started a session and why, and any
// launcher name skipped on the way.
func printLaunch(out io.Writer, c *core.LaunchChoice) {
	if c == nil {
		return
	}
	for _, n := range c.Notes {
		fmt.Fprintf(out, "sunstack: %s\n", n)
	}
	if c.Why == "built-in" && len(c.Notes) == 0 {
		return // the plain CLI, as always
	}
	fmt.Fprintf(out, "sunstack: launcher %s (%s): %s\n", c.Name, c.Why, c.Launcher.Prefix())
}

// launchCommand is sunstack launch: this host's launchers (host-only, in
// ~/.sunstack/launch.json) and the launcher names projects carry.
func launchCommand(rest []string, stdout io.Writer) error {
	sub := "list"
	if len(rest) > 0 && !strings.HasPrefix(rest[0], "--") {
		sub, rest = rest[0], rest[1:]
	}
	usage := &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "usage: sunstack launch [list] | set NAME --tool claude|codex|agy [--cmd \"WORDS\"] [--args \"WORDS\"] [--env \"K=V ...\"] [--model M | --models \"M1,M2\"] (quote a word with spaces) | unset NAME | default claude|codex|agy NAME | use NAME --project"}
	c, err := core.LoadLaunch()
	if err != nil {
		return err
	}
	switch sub {
	case "list":
		a, err := parse(rest, "root", "json")
		if err != nil {
			return err
		}
		if len(a.pos) > 0 {
			return usage
		}
		names := make([]string, 0, len(c.Launchers))
		for n := range c.Launchers {
			names = append(names, n)
		}
		sort.Strings(names)
		versions := c.LauncherVersions()
		if a.has("json") {
			rows := make([]map[string]any, 0, len(names))
			for _, name := range names {
				l := c.Launchers[name]
				l.Env = nil // the dashboard needs command names, never environment values
				rows = append(rows, map[string]any{"name": name, "tool": l.Tool, "command": l.Prefix(), "model": l.Model, "models": l.Models})
			}
			return json.NewEncoder(stdout).Encode(map[string]any{"schema": 1, "launchers": rows, "defaults": c.Default, "versions": versions})
		}
		for _, v := range versions {
			fmt.Fprintln(stdout, v.String())
		}
		if len(names) == 0 {
			fmt.Fprintln(stdout, "No launchers on this host: sessions start with the plain claude or codex.")
		}
		for _, n := range names {
			fmt.Fprintf(stdout, "%s (%s): %s; %s\n", n, c.Launchers[n].Tool, c.Launchers[n].Prefix(), c.Launchers[n].Describe())
		}
		for _, tool := range core.CLINames() {
			if d := c.Default[tool]; d != "" {
				fmt.Fprintf(stdout, "default for %s: %s\n", tool, d)
			}
		}
		dir, _ := os.Getwd()
		var team *core.Project
		if p, err := core.FindProject(a.flags["root"]); err == nil {
			team, dir = p, p.Root
		} else if a.flags["root"] != "" {
			return err
		}
		project := core.ProjectLauncher(dir)
		for _, tool := range core.CLINames() {
			ch, err := core.ResolveLauncher(tool, core.LaunchAsks{Project: project})
			if err != nil {
				return err
			}
			fmt.Fprintf(stdout, "here, %s starts with launcher %s (%s)\n", tool, ch.Name, ch.Why)
		}
		var missing []string
		if project != "" && !core.CLISupported(project) {
			if _, ok := c.Launchers[project]; !ok {
				missing = append(missing, project+" (this project's sunstack.json)")
			}
		}
		if p := team; p != nil {
			for _, id := range p.Agents() {
				n, _ := core.AgentLauncher(p, id)
				if _, ok := c.Launchers[n]; n != "" && !core.CLISupported(n) && !ok {
					missing = append(missing, n+" ("+id+")")
				}
			}
		}
		if len(missing) > 0 {
			fmt.Fprintf(stdout, "not defined on this host (sessions fall back): %s\n", strings.Join(missing, ", "))
		}
		return nil
	case "set":
		a, err := parse(rest, "tool cmd args env model models", "")
		if err != nil {
			return err
		}
		if len(a.pos) != 1 {
			return usage
		}
		l := core.Launcher{Tool: a.flags["tool"], Model: a.flags["model"], Models: core.ParseNames(a.flags["models"])}
		var envWords []string
		for _, f := range []struct {
			flag string
			to   *[]string
		}{{"cmd", &l.Cmd}, {"args", &l.Args}, {"env", &envWords}} {
			if *f.to, err = core.SplitWords(a.flags[f.flag]); err != nil {
				return err
			}
		}
		for _, kv := range envWords {
			k, v, ok := strings.Cut(kv, "=")
			if !ok {
				return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "--env takes K=V words: " + kv}
			}
			if l.Env == nil {
				l.Env = map[string]string{}
			}
			l.Env[k] = v
		}
		if err := core.CheckLauncher(a.pos[0], l); err != nil {
			return err
		}
		if err := core.UpdateLaunch(func(c *core.LaunchConfig) error {
			if c.Launchers == nil {
				c.Launchers = map[string]core.Launcher{}
			}
			c.Launchers[a.pos[0]] = l
			return nil
		}); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "sunstack: launcher %s (%s) on this host: %s; %s\n", a.pos[0], l.Tool, l.Prefix(), l.Describe())
		return nil
	case "unset":
		if len(rest) != 1 {
			return usage
		}
		if err := core.UpdateLaunch(func(c *core.LaunchConfig) error {
			if _, ok := c.Launchers[rest[0]]; !ok {
				return &core.Error{Code: core.ExitFail, Reason: "not_found", Msg: "no launcher " + rest[0] + " on this host"}
			}
			delete(c.Launchers, rest[0])
			for tool, d := range c.Default {
				if d == rest[0] {
					delete(c.Default, tool)
				}
			}
			return nil
		}); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "sunstack: removed launcher %s\n", rest[0])
		return nil
	case "default":
		if len(rest) != 2 || !core.CLISupported(rest[0]) {
			return usage
		}
		tool, name := rest[0], rest[1]
		if err := core.UpdateLaunch(func(c *core.LaunchConfig) error {
			if c.Default == nil {
				c.Default = map[string]string{}
			}
			switch l, ok := c.Launchers[name]; {
			case name == tool:
				delete(c.Default, tool)
			case !ok:
				return &core.Error{Code: core.ExitFail, Reason: "not_found", Msg: "no launcher " + name + " on this host (sunstack launch set)"}
			case l.Tool != tool:
				return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "launcher " + name + " is for " + l.Tool + ", not " + tool}
			default:
				c.Default[tool] = name
			}
			return nil
		}); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "sunstack: %s on this host starts with launcher %s\n", tool, name)
		return nil
	case "use":
		a, err := parse(rest, "root", "project")
		if err != nil {
			return err
		}
		if len(a.pos) != 1 || !a.has("project") {
			return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "usage: sunstack launch use NAME --project (for an agent: launcher: NAME in its role.md, through sunstack amend)"}
		}
		dir, _ := os.Getwd()
		if p, err := core.FindProject(a.flags["root"]); err == nil {
			dir = p.Root
		} else if a.flags["root"] != "" {
			return err // never write next to the wrong project
		}
		path, err := core.SetProjectLauncher(dir, a.pos[0])
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "sunstack: %s names launcher %s; commit it with the project. Hosts that do not define it start the plain CLI.\n", path, a.pos[0])
		return nil
	}
	return usage
}

// peekChat prints a session's recent conversation (peek --chat): its
// prompts after a "›" and its replies, or as JSON.
func peekChat(a *args, stdout io.Writer) error {
	usage := func(m string) error { return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: m} }
	switch {
	case !a.has("chat"):
		return usage("--json and --turns go with --chat")
	case a.flags["lines"] != "":
		return usage("--lines reads the pane; --chat reads the conversation")
	}
	if _, _, ok := hub.SplitAddress(a.pos[0]); ok {
		return usage("peek --chat reads this host's sessions only")
	}
	n := 10
	if v := a.flags["turns"]; v != "" {
		var err error
		if n, err = strconv.Atoi(v); err != nil || n < 1 || n > 200 {
			return usage("--turns must be 1 to 200")
		}
	}
	p, _ := core.FindProject(a.flags["root"])
	sid, tool, turns, err := core.SessionChat(p, a.pos[0], n)
	if err != nil {
		return err
	}
	if a.has("json") {
		if turns == nil {
			turns = []core.ChatTurn{}
		}
		b, _ := json.MarshalIndent(map[string]any{"schema": 1, "session_id": sid, "tool": tool, "turns": turns}, "", "  ")
		fmt.Fprintln(stdout, string(b))
		return nil
	}
	if len(turns) == 0 {
		fmt.Fprintf(stdout, "no conversation recorded for %s\n", sid)
	}
	for i, t := range turns {
		if i > 0 {
			fmt.Fprintln(stdout)
		}
		if t.Role == "user" {
			fmt.Fprintln(stdout, "› "+strings.ReplaceAll(t.Text, "\n", "\n  "))
		} else {
			fmt.Fprintln(stdout, t.Text)
		}
	}
	return nil
}
