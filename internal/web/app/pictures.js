// Pictures that go with a message: made small enough here, and sent in parts,
// as the host that runs the session takes them.
export const MOST = 6
const SIDE = 2000 // pixels: the CLIs make larger ones smaller themselves
const KEEP = 1 << 20 // bytes: a file up to this size goes as it is
const PART = 120 << 10
const READ = ['image/jpeg', 'image/png', 'image/gif', 'image/webp']

function drawn(image, scale) {
  const c = document.createElement('canvas')
  c.width = Math.max(1, Math.round(image.width * scale))
  c.height = Math.max(1, Math.round(image.height * scale))
  const x = c.getContext('2d')
  x.fillStyle = '#fff' // a JPEG has no see-through parts
  x.fillRect(0, 0, c.width, c.height)
  x.drawImage(image, 0, 0, c.width, c.height)
  return c
}

// picture reads a file. It fails for one that the browser cannot show.
export async function picture(file) {
  const image = await createImageBitmap(file)
  const long = Math.max(image.width, image.height)
  const small = drawn(image, Math.min(1, 152 / image.height, 300 / image.width))
  let data = file
  if (!READ.includes(file.type) || file.size > KEEP || long > SIDE) data = await new Promise((done, no) => drawn(image, Math.min(1, SIDE / long)).toBlob((b) => (b ? done(b) : no(new Error('no picture'))), 'image/jpeg', 0.85))
  image.close()
  return { small, data, id: '' }
}

const base64 = (blob) => new Promise((done, no) => {
  const r = new FileReader()
  r.onload = () => done(r.result.slice(r.result.indexOf(',') + 1))
  r.onerror = no
  r.readAsDataURL(blob)
})

// upload sends a picture's parts, one after the other. It has its ID once it
// is whole there. One that failed starts again with a new ID.
export async function upload(p, send, tell) {
  const id = [...crypto.getRandomValues(new Uint8Array(16))].map((b) => b.toString(16).padStart(2, '0')).join('')
  const size = p.data.size
  for (let at = 0; at < size; at += PART) {
    tell(Math.floor((100 * at) / size))
    const v = await send({ part: { id, at, size, data: await base64(p.data.slice(at, at + PART)) } })
    if (!v.ok) return v
  }
  p.id = id
  return { ok: true }
}
