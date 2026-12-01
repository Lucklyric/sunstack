package main

const pageHTML = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Sunstack docs</title>
<meta name="description" content="Sunstack {{.Version}}: the agent-team layer for Claude Code and Codex. Commands, skills and how it works.">
<style>
:root {
  --bg: #fbfaf7; --panel: #ffffff; --ink: #1d1b16; --muted: #6b665c; --line: #e6e1d6;
  --accent: #c2570c; --accent-soft: #fdf0e4; --code-bg: #f3f0e8; --mark: #ffe8a3;
  --mono: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  --sans: -apple-system, BlinkMacSystemFont, "Segoe UI", Inter, Helvetica, Arial, sans-serif;
}
@media (prefers-color-scheme: dark) {
  :root { --bg: #14130f; --panel: #1c1a15; --ink: #ece7dc; --muted: #a39d90; --line: #2e2b24;
    --accent: #f08a3e; --accent-soft: #2a1d12; --code-bg: #24211b; --mark: #5a4710; }
}
* { box-sizing: border-box; }
html { scroll-padding-top: 72px; }
body { margin: 0; background: var(--bg); color: var(--ink); font: 15px/1.6 var(--sans); }
a { color: var(--accent); text-decoration: none; }
a:hover { text-decoration: underline; }
code, pre { font-family: var(--mono); font-size: 13px; }
:not(pre) > code { background: var(--code-bg); padding: 1px 5px; border-radius: 4px; }
pre { background: var(--code-bg); padding: 12px 14px; border-radius: 8px; overflow-x: auto; max-width: 100%; }
main, .prose, .skills, details.skill, details.skill .body { min-width: 0; overflow-wrap: anywhere; }
header { position: sticky; top: 0; z-index: 5; display: flex; align-items: center; gap: 16px;
  padding: 12px 24px; background: color-mix(in srgb, var(--bg) 88%, transparent);
  backdrop-filter: blur(8px); border-bottom: 1px solid var(--line); }
.brand { font-weight: 700; font-size: 17px; color: var(--ink); display: flex; align-items: center; gap: 8px; }
.brand .sun { width: 18px; height: 18px; border-radius: 50%; background: radial-gradient(circle at 35% 35%, #ffd27a, var(--accent)); }
.ver { font: 12px var(--mono); color: var(--muted); border: 1px solid var(--line); padding: 2px 8px; border-radius: 99px; }
header .spacer { flex: 1; }
#q { width: min(340px, 50vw); padding: 7px 12px; border: 1px solid var(--line); border-radius: 8px;
  background: var(--panel); color: var(--ink); font: inherit; }
#q:focus { outline: 2px solid var(--accent); outline-offset: -1px; }
.wrap { display: grid; grid-template-columns: 250px minmax(0, 1fr); max-width: 1240px; margin: 0 auto; }
nav { position: sticky; top: 58px; align-self: start; height: calc(100vh - 58px); overflow-y: auto;
  padding: 20px 12px 40px 24px; border-right: 1px solid var(--line); font-size: 14px; }
nav h4 { margin: 18px 0 6px; font-size: 11px; letter-spacing: .08em; text-transform: uppercase; color: var(--muted); }
nav a { display: block; padding: 3px 8px; border-radius: 6px; color: var(--ink); }
nav a:hover { background: var(--accent-soft); text-decoration: none; }
main { padding: 24px 40px 80px; min-width: 0; }
h1 { font-size: 30px; margin: 8px 0 4px; letter-spacing: -.01em; }
h2 { font-size: 22px; margin: 44px 0 12px; padding-top: 8px; border-top: 1px solid var(--line); }
h3 { font-size: 17px; margin: 28px 0 8px; }
.lede { color: var(--muted); font-size: 16px; margin: 0 0 8px; }
.prose { max-width: 78ch; }
.group { margin-top: 28px; }
.group h3 { color: var(--accent); margin-bottom: 2px; }
.note { margin: 0 0 8px; color: var(--muted); font-size: 14px; }
.cmd { padding: 10px 14px; margin: 8px 0; background: var(--panel); border: 1px solid var(--line); border-radius: 10px; }
.cmd pre { margin: 0; padding: 0; background: none; white-space: pre-wrap; word-break: break-word; font-weight: 600; }
.cmd p { margin: 6px 0 0; color: var(--muted); }
.skills { display: grid; gap: 10px; }
details.skill { background: var(--panel); border: 1px solid var(--line); border-radius: 10px; padding: 0 16px; }
details.skill summary { cursor: pointer; list-style: none; padding: 12px 0; }
details.skill summary::-webkit-details-marker { display: none; }
details.skill summary .name { font: 600 14px var(--mono); color: var(--accent); }
details.skill summary .inv { font: 12px var(--mono); color: var(--muted); margin-left: 8px; }
details.skill summary p { margin: 4px 0 0; }
details.skill[open] summary { border-bottom: 1px solid var(--line); }
details.skill .body { padding: 4px 0 12px; max-width: 80ch; }
.hidden { display: none !important; }
.empty { color: var(--muted); }
footer { margin-top: 48px; color: var(--muted); font-size: 13px; }
@media (max-width: 860px) {
  .wrap { grid-template-columns: minmax(0, 1fr); }
  header { gap: 10px; }
  header .spacer { display: none; }
  #q { flex: 1; min-width: 0; width: auto; }
  nav { display: none; }
  main { padding: 16px; }
  header { padding: 10px 16px; }
  .brand span.full { display: none; }
}
</style>
</head>
<body>
<header>
  <a class="brand" href="#top"><span class="sun"></span>Sunstack <span class="full">docs</span></a>
  <span class="ver">v{{.Version}}</span>
  <span class="spacer"></span>
  <input id="q" type="search" placeholder="Search commands and skills  ( / )" autocomplete="off">
</header>
<div class="wrap" id="top">
<nav>
  <h4>Guide</h4>
  <a href="#overview">Overview</a>
  <a href="#commands">Commands</a>
  <a href="#skills">Skills</a>
  <h4>Commands</h4>
  {{range .Groups}}<a href="#{{.ID}}">{{.Title}}</a>
  {{end}}
  <h4>Skills</h4>
  {{range .Skills}}<a href="#s-{{.Name}}">{{.Name}}</a>
  {{end}}
</nav>
<main>
  <h1>Sunstack</h1>
  <p class="lede">The agent-team layer for Claude Code and Codex. Version {{.Version}}.</p>
  <section id="overview" class="prose">{{.Overview}}</section>

  <h2 id="commands">Commands</h2>
  <div class="prose">{{.Intro}}</div>
  {{range .Groups}}
  <section class="group" id="{{.ID}}">
    <h3>{{.Title}}</h3>{{if .Note}}<p class="note">{{.Note}}</p>{{end}}
    {{range .Entries}}<div class="cmd" id="{{.ID}}" data-text="{{.Text}}"><pre>{{.Sig}}</pre>{{if .Desc}}<p>{{.Desc}}</p>{{end}}</div>
    {{end}}
  </section>
  {{end}}
  <p class="prose">{{.Footer}}</p>

  <h2 id="skills">Skills</h2>
  <p class="prose">Each skill runs as <code>/sunstack:&lt;name&gt;</code> in Claude Code and <code>$sunstack:&lt;name&gt;</code> in Codex. Open one to read the instructions the agent follows.</p>
  <div class="skills">
  {{range .Skills}}<details class="skill" id="s-{{.Name}}" data-text="{{.Text}}">
    <summary><span class="name">{{.Name}}</span><span class="inv">/sunstack:{{.Name}}</span><p>{{.Summary}}</p></summary>
    <div class="body">{{.Body}}</div>
  </details>
  {{end}}
  </div>
  <p id="none" class="empty hidden">Nothing matches.</p>
  <footer>Generated from the Sunstack {{.Version}} sources: the CLI's help, each skill's SKILL.md and the README. Releases: <a href="https://github.com/Lucklyric/sunstack/releases">GitHub</a>.</footer>
</main>
</div>
<script>
(function () {
  var q = document.getElementById('q');
  var items = Array.prototype.slice.call(document.querySelectorAll('[data-text]'));
  var groups = Array.prototype.slice.call(document.querySelectorAll('.group'));
  var none = document.getElementById('none');
  var overview = document.getElementById('overview');
  function apply() {
    var words = q.value.toLowerCase().split(/\s+/).filter(Boolean);
    var shown = 0;
    items.forEach(function (el) {
      var t = el.getAttribute('data-text');
      var ok = words.every(function (w) { return t.indexOf(w) >= 0; });
      el.classList.toggle('hidden', !ok);
      if (ok) shown++;
    });
    groups.forEach(function (g) {
      g.classList.toggle('hidden', !g.querySelector('.cmd:not(.hidden)'));
    });
    overview.classList.toggle('hidden', words.length > 0);
    none.classList.toggle('hidden', shown > 0);
  }
  q.addEventListener('input', apply);
  document.addEventListener('keydown', function (e) {
    if (e.key === '/' && document.activeElement !== q) { e.preventDefault(); q.focus(); }
    if (e.key === 'Escape' && document.activeElement === q) { q.value = ''; apply(); q.blur(); }
  });
  if (location.hash.indexOf('#s-') === 0) {
    var d = document.getElementById(location.hash.slice(1));
    if (d) d.open = true;
  }
})();
</script>
</body>
</html>
`
