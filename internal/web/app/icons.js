// The pictures of the app, all drawn here: Sunstack's logo, a sign for each
// CLI (our own drawings, not the makers' logos), for each state and page.
const NS = 'http://www.w3.org/2000/svg'

function svg(cls, box, shapes) {
  const el = document.createElementNS(NS, 'svg')
  el.setAttribute('viewBox', box)
  el.setAttribute('class', cls)
  el.setAttribute('aria-hidden', 'true')
  for (const [tag, props] of shapes) {
    const s = document.createElementNS(NS, tag)
    for (const [k, v] of Object.entries(props)) s.setAttribute(k, v)
    el.append(s)
  }
  return el
}

const line = (d, width = 2) => ['path', { d, fill: 'none', stroke: 'currentColor', 'stroke-width': width, 'stroke-linecap': 'round', 'stroke-linejoin': 'round' }]
const solid = (d) => ['path', { d, fill: 'currentColor' }]

const rays = (n, from, to, x, y, start = 0, turn = 2 * Math.PI) => Array.from({ length: n }, (_, i) => {
  const a = start + (turn * i) / n, p = (r) => `${(x + r * Math.cos(a)).toFixed(2)} ${(y + r * Math.sin(a)).toFixed(2)}`
  return `M${p(from)}L${p(to)}`
}).join('')

// A sun that rises over a stack. The same drawing is icon.svg.
export const logo = () => svg('logo', '0 0 64 64', [
  ['path', { d: 'M18 31a14 14 0 0 1 28 0z', fill: '#FFB224' }],
  ['path', { d: 'M8 29h3M53 29h3M15 12l2.2 2.2M49 12l-2.2 2.2M32 5v4', fill: 'none', stroke: '#FFB224', 'stroke-width': 4, 'stroke-linecap': 'round' }],
  ...[36, 46, 56].map((y) => ['rect', { x: 8, y, width: 48, height: 6.5, rx: 3.25, fill: '#F4F4F5' }]),
])

const TOOLS = {
  claude: [line(rays(10, 2.6, 9.4, 12, 12, -Math.PI / 2), 2.5)],
  codex: [line('M5 6.5l5.5 5.5L5 17.5M13 18h6.5', 2.7)],
  agy: [line('M3.5 19.5C8 19.5 7.5 4.5 12 4.5s4 15 8.5 15', 3.2)],
}

// tool is the sign of a CLI. One that has none yet shows its first letters.
export const tool = (name, label) => (TOOLS[name] ? svg('glyph', '0 0 24 24', TOOLS[name]) : label.slice(0, 2))

const SIGNS = {
  pending: [line('M12 4.5v9', 4), ['circle', { cx: 12, cy: 19.5, r: 2.4, fill: 'currentColor' }]],
  active: [solid('M7 4.2c0-1 1-1.6 1.9-1.1l11 7.8c.8.5.8 1.7 0 2.2l-11 7.8c-.9.5-1.9-.1-1.9-1.1z')],
  idle: [line('M8.5 5.5v13M15.5 5.5v13', 4)],
  unknown: [line('M8 8.5a4 4 0 1 1 5.6 3.7c-1 .5-1.6 1.2-1.6 2.3', 3), ['circle', { cx: 12, cy: 19.5, r: 2, fill: 'currentColor' }]],
}
export const sign = (state) => svg('sign', '0 0 24 24', SIGNS[state] ?? SIGNS.unknown)

const PAGES = {
  now: [line('M3 12h4l3-7.5 4.5 15L17.5 12H21')],
  projects: [line('M3.5 7.5a2 2 0 0 1 2-2h4l2.5 2.5h6.5a2 2 0 0 1 2 2v7a2 2 0 0 1-2 2h-13a2 2 0 0 1-2-2z')],
  machines: [line('M4 5h16a1.5 1.5 0 0 1 1.5 1.5v9A1.5 1.5 0 0 1 20 17H4a1.5 1.5 0 0 1-1.5-1.5v-9A1.5 1.5 0 0 1 4 5zM12 5v12M8 20.5h8')],
  screens: [line('M4 4h6.5v6.5H4zM13.5 4H20v6.5h-6.5zM4 13.5h6.5V20H4zM13.5 13.5H20V20h-6.5z')],
  back: [line('M14.5 5L8 12l6.5 7', 2.4)],
  open: [line('M6 9.5l6 6 6-6', 2.4)],
  pin: [line('M9 3.5h6M10 3.5v6L7 13.5h10l-3-4v-6M12 13.5v7')],
  bell: [line('M6 10a6 6 0 0 1 12 0c0 5 2 6.5 2 6.5H4S6 15 6 10zM10 20a2.2 2.2 0 0 0 4 0')],
  more: [['circle', { cx: 5, cy: 12, r: 2, fill: 'currentColor' }], ['circle', { cx: 12, cy: 12, r: 2, fill: 'currentColor' }], ['circle', { cx: 19, cy: 12, r: 2, fill: 'currentColor' }]],
  close: [line('M6.5 6.5l11 11M17.5 6.5l-11 11')],
  send: [line('M12 19V5.5M6 11l6-6 6 6', 2.6)],
  stop: [solid('M7 7h10v10H7z')],
  keys: [line('M4 6h16a1.5 1.5 0 0 1 1.5 1.5v9A1.5 1.5 0 0 1 20 18H4a1.5 1.5 0 0 1-1.5-1.5v-9A1.5 1.5 0 0 1 4 6zM6.5 10h.01M10 10h.01M14 10h.01M17.5 10h.01M8 14h8')],
  rename: [line('M4 20l1-4.5L16.5 4a2 2 0 0 1 3 3L8 18.5zM14.5 6l3 3')],
  fit: [line('M4 9V4h5M20 9V4h-5M4 15v5h5M20 15v5h-5')],
  letters: [line('M2.5 18L7.5 6l5 12M4.2 14h6.6M21 11.5V18M21 14.75a3.1 3.25 0 1 1-6.2 0 3.1 3.25 0 1 1 6.2 0z')],
  picture: [line('M5 4.5h14A1.5 1.5 0 0 1 20.5 6v12a1.5 1.5 0 0 1-1.5 1.5H5A1.5 1.5 0 0 1 3.5 18V6A1.5 1.5 0 0 1 5 4.5zM4 17l5-5 4 4 2.5-2.5 4.5 4.5M15 9h.01')],
  plus: [line('M12 5v14M5 12h14', 2.4)],
  find: [line('M10.5 4a6.5 6.5 0 1 0 0 13 6.5 6.5 0 0 0 0-13zM15.5 15.5L20.5 20.5')],
}
export const icon = (name) => svg('icon', '0 0 24 24', PAGES[name])

const EVENTS = {
  needs_user: SIGNS.pending, turn_ended: [line('M5 12.5l4.5 4.5L19 7.5', 3)], answered: [line('M5 12h13M13 6.5l5.5 5.5-5.5 5.5', 2.6)], at_prompt: SIGNS.idle,
  appeared: [line('M12 5v14M5 12h14', 3)], gone: [line('M7 7h10v10H7z', 3)], pane_closed: [line('M6 6l12 12M18 6L6 18', 3)],
  host_lost: [line('M4 5h16v11H4zM4 20.5L20 2.5', 2)], host_back: [line('M4 5h16v11H4zM8.5 20.5h7', 2)], not_watched: SIGNS.unknown,
}
// event is the sign of something that happened. The words beside it say it.
export function event(name) {
  const el = document.createElement('span')
  el.className = `mark event-sign ${name}`
  el.setAttribute('aria-hidden', 'true')
  el.append(svg('sign', '0 0 24 24', EVENTS[name] ?? SIGNS.unknown))
  return el
}
