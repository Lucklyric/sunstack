// What comes from outside while the user presses something waits for the
// release: it would put new things in place of what is pressed, or move it,
// and the click would be lost. It waits a second at most, since a browser can
// say nothing of a release.
const HOLD = 1000, CLICK = 300
const owed = new Map() // what -> the newest change of it
let press = 0, timer

// calm makes a change now, or after the release.
export function calm(what, change) {
  owed.set(what, change)
  run()
}

function run() {
  clearTimeout(timer)
  const left = press + HOLD - Date.now()
  if (left > 0) { timer = setTimeout(run, left); return }
  const all = [...owed.values()]
  owed.clear()
  all.forEach((change) => change())
}

const letGo = () => { press = 0; setTimeout(run) } // after what the click does
addEventListener('pointerdown', () => { press = Date.now() }, true)
// A finger's click comes some time after the release, when there is one.
addEventListener('pointerup', () => { press = Date.now() - HOLD + CLICK; run() }, true)
for (const end of ['click', 'pointercancel']) addEventListener(end, letGo, true)
