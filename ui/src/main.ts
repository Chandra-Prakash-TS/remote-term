import { Terminal } from '@xterm/xterm'
import { FitAddon } from '@xterm/addon-fit'
import '@xterm/xterm/css/xterm.css'
import './style.css'

interface Session {
  id: string
  name: string
  title?: string
  cwd: string
  cmd: string
  cols: number
  rows: number
  waiting: boolean
  note?: string
  started: number
}

interface ServerMsg {
  t: 'sessions' | 'replay' | 'out' | 'notify' | 'spawn_result'
  id?: string
  d?: string
  text?: string
  ok?: boolean
  sessions?: Session[]
  recent?: string[]
}

const $ = <T extends HTMLElement = HTMLElement>(id: string) => document.getElementById(id) as T

const store = {
  get(k: string): string | null {
    try { return localStorage.getItem(k) } catch { return null }
  },
  set(k: string, v: string) {
    try { localStorage.setItem(k, v) } catch { /* private mode */ }
  },
}

// The link from `rt url` carries the token in the hash; keep it and clean the URL.
function readToken(): string | null {
  const m = location.hash.match(/token=([0-9a-f]+)/)
  if (m) {
    store.set('rt.token', m[1])
    history.replaceState(null, '', location.pathname)
    return m[1]
  }
  return store.get('rt.token')
}

const token = readToken()
let sessions: Session[] = []
let current: string | null = store.get('rt.current')
let attached: string | null = null
let fit = store.get('rt.fit') !== 'off'
let ws: WebSocket | null = null
let retry = 0
let recent: string[] = []
// After "+", switch to the first session that wasn't there before.
let pending: { known: Set<string>; until: number } | null = null

const term = new Terminal({
  fontFamily: 'Menlo, "SF Mono", ui-monospace, monospace',
  fontSize: 12,
  scrollback: 5000,
  cursorBlink: true,
  theme: { background: '#0d1117', foreground: '#e6edf3' },
})
const fitAddon = new FitAddon()
term.loadAddon(fitAddon)
term.open($('term'))

function send(msg: object) {
  if (ws?.readyState === WebSocket.OPEN) ws.send(JSON.stringify(msg))
}

function input(text: string) {
  if (current) send({ t: 'in', id: current, text })
}

term.onData(input)

function decode(b64: string): Uint8Array {
  const bin = atob(b64)
  const out = new Uint8Array(bin.length)
  for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i)
  return out
}

const currentSession = () => sessions.find((s) => s.id === current)
const basename = (p: string) => p.split(/\s+/)[0].split(/[\\/]/).pop() || p

// Fit: the phone dictates the PTY size. Otherwise mirror the laptop's size and scroll.
function applySize() {
  const s = currentSession()
  if (!s) return
  document.body.classList.toggle('unfit', !fit)
  if (fit) {
    fitAddon.fit()
    send({ t: 'resize', id: s.id, cols: term.cols, rows: term.rows })
  } else if (term.cols !== s.cols || term.rows !== s.rows) {
    term.resize(s.cols, s.rows)
  }
}

function attach(id: string) {
  current = id
  attached = id
  cancelAnimationFrame(glide)
  store.set('rt.current', id)
  term.reset()
  send({ t: 'attach', id })
  render()
}

function render() {
  const tabs = $('tabs')
  const add = document.createElement('button')
  add.className = 'tab add'
  add.textContent = '+'
  add.title = 'New terminal'
  add.onclick = openSheet
  tabs.replaceChildren(
    ...sessions.map((s) => {
      const b = document.createElement('button')
      b.className = 'tab' + (s.id === current ? ' active' : '') + (s.waiting ? ' waiting' : '')
      const label = document.createElement('span')
      label.className = 'label'
      label.textContent = s.title || basename(s.cmd)
      const sub = document.createElement('span')
      sub.className = 'sub'
      sub.textContent = s.name
      b.append(label, sub)
      b.title = `${s.cmd} — ${s.cwd}`
      b.onclick = () => {
        if (s.id !== current) attach(s.id)
        term.focus()
      }
      return b
    }),
    add,
  )
  tabs.querySelector('.active')?.scrollIntoView({ inline: 'nearest', block: 'nearest' })

  const s = currentSession()
  const banner = $('banner')
  banner.hidden = !s?.waiting
  banner.textContent = s?.waiting ? `⚠ ${s.note || 'Waiting for your input'}` : ''

  $('empty').hidden = sessions.length > 0
  $('term').style.visibility = sessions.length > 0 ? 'visible' : 'hidden'
  fitButton.classList.toggle('on', fit)
}

function handle(m: ServerMsg) {
  switch (m.t) {
    case 'sessions': {
      sessions = m.sessions ?? []
      recent = m.recent ?? recent
      if (pending) {
        const p = pending
        const fresh = Date.now() < p.until ? sessions.find((s) => !p.known.has(s.id)) : undefined
        if (fresh || Date.now() >= p.until) pending = null
        if (fresh) current = fresh.id
      }
      if (!current || !sessions.some((s) => s.id === current)) current = sessions[0]?.id ?? null
      if (current && current !== attached) attach(current)
      else if (!fit) applySize()
      render()
      break
    }
    case 'replay':
      if (m.id !== current) break
      term.reset()
      applySize()
      term.write(decode(m.d ?? ''))
      break
    case 'out':
      if (m.id === current && m.d) term.write(decode(m.d))
      break
    case 'notify':
      if (m.id !== current || document.hidden) navigator.vibrate?.(200)
      break
    case 'spawn_result':
      toast(m.text ?? '', !!m.ok)
      if (!m.ok) pending = null
      break
  }
}

function setConn(text: string) {
  $('conn').textContent = text
}

function connect() {
  if (!token) {
    setConn('No access token — open the link from `rt url` on your laptop.')
    return
  }
  const proto = location.protocol === 'https:' ? 'wss' : 'ws'
  ws = new WebSocket(`${proto}://${location.host}/ws?token=${token}`)
  ws.onopen = () => {
    retry = 0
    attached = null
    setConn('')
  }
  ws.onmessage = (e) => handle(JSON.parse(e.data))
  ws.onclose = () => {
    ws = null
    setConn('Disconnected — reconnecting…')
    setTimeout(connect, Math.min(10000, 500 * 2 ** retry++))
  }
}

// xterm.js only scrolls on wheel events, so swipes are handled here. Pointer
// capture keeps a swipe alive when xterm re-renders the row under the finger.
const screen = $('screen')
const DRAG_START = 8 // px of movement before a tap becomes a swipe
let swipe: { id: number; x: number; y: number; t: number; vx: number; vy: number; moved: boolean } | null = null
let glide = 0
let partial = 0 // px not yet turned into a whole line

function scrollTermLines(lines: number, x: number, y: number) {
  if (term.buffer.active.type === 'normal' && term.modes.mouseTrackingMode === 'none') {
    term.scrollLines(lines)
    return
  }
  // Full-screen apps scroll themselves: let xterm turn wheel ticks into what they expect.
  const target = term.element?.querySelector('.xterm-screen')
  for (let i = 0; i < Math.abs(lines); i++) {
    target?.dispatchEvent(new WheelEvent('wheel', {
      deltaY: Math.sign(lines), deltaMode: WheelEvent.DOM_DELTA_LINE,
      clientX: x, clientY: y, bubbles: true, cancelable: true,
    }))
  }
}

// With Fit off the terminal can be bigger than the screen: pan that first, then the history.
function scrollScreen(dx: number, dy: number, x: number, y: number) {
  screen.scrollLeft += dx
  const top = screen.scrollTop
  screen.scrollTop += dy
  partial += dy - (screen.scrollTop - top)
  const rows = term.element?.querySelector('.xterm-screen')?.clientHeight ?? 0
  const lineHeight = rows / term.rows || 15
  const lines = Math.trunc(partial / lineHeight)
  if (!lines) return
  partial -= lines * lineHeight
  scrollTermLines(lines, x, y)
}

screen.addEventListener('pointerdown', (e) => {
  if (e.pointerType === 'mouse' || !e.isPrimary) return
  cancelAnimationFrame(glide)
  swipe = null
  if ((e.target as Element).closest('.scrollbar')) return
  partial = 0
  swipe = { id: e.pointerId, x: e.clientX, y: e.clientY, t: e.timeStamp, vx: 0, vy: 0, moved: false }
})

screen.addEventListener('pointermove', (e) => {
  if (!swipe || e.pointerId !== swipe.id) return
  const dx = swipe.x - e.clientX
  const dy = swipe.y - e.clientY
  if (!swipe.moved) {
    if (Math.hypot(dx, dy) < DRAG_START) return
    swipe.moved = true
    screen.setPointerCapture(e.pointerId)
  }
  const dt = Math.max(1, e.timeStamp - swipe.t)
  swipe.vx = 0.7 * (dx / dt) + 0.3 * swipe.vx
  swipe.vy = 0.7 * (dy / dt) + 0.3 * swipe.vy
  swipe.x = e.clientX
  swipe.y = e.clientY
  swipe.t = e.timeStamp
  scrollScreen(dx, dy, e.clientX, e.clientY)
})

screen.addEventListener('pointerup', (e) => {
  if (!swipe || e.pointerId !== swipe.id) return
  const { x, y, t, moved } = swipe
  let { vx, vy } = swipe
  swipe = null
  if (!moved || e.timeStamp - t > 80) return // finger rested before lifting
  let last = performance.now()
  const step = (now: number) => {
    const dt = Math.min(50, Math.max(0, now - last))
    last = now
    scrollScreen(vx * dt, vy * dt, x, y)
    const decay = Math.exp(-dt / 325)
    vx *= decay
    vy *= decay
    if (Math.hypot(vx, vy) > 0.03) glide = requestAnimationFrame(step)
  }
  glide = requestAnimationFrame(step)
})
screen.addEventListener('pointercancel', () => (swipe = null))

// Typing from the phone's own controls jumps back to the live output.
function userInput(text: string) {
  cancelAnimationFrame(glide)
  term.scrollToBottom()
  input(text)
}

// Extra keys a phone keyboard doesn't have. Arrows respect the app's cursor mode.
const arrow = (c: string) => (term.modes.applicationCursorKeysMode ? '\x1bO' : '\x1b[') + c
const keys: [string, () => string][] = [
  ['Esc', () => '\x1b'],
  ['Tab', () => '\t'],
  ['⇧Tab', () => '\x1b[Z'],
  ['↑', () => arrow('A')],
  ['↓', () => arrow('B')],
  ['←', () => arrow('D')],
  ['→', () => arrow('C')],
  ['⏎', () => '\r'],
  ['^C', () => '\x03'],
]

const keyBar = $('keys')
const keyButton = (label: string, onTap: () => void) => {
  const b = document.createElement('button')
  b.type = 'button'
  b.textContent = label
  // Keep focus (and the on-screen keyboard) where it is.
  b.addEventListener('pointerdown', (e) => e.preventDefault())
  b.addEventListener('click', onTap)
  keyBar.append(b)
  return b
}
for (const [label, seq] of keys) keyButton(label, () => userInput(seq()))
const fitButton = keyButton('Fit', () => {
  fit = !fit
  store.set('rt.fit', fit ? 'on' : 'off')
  if (!fit && current) send({ t: 'unfit', id: current })
  applySize()
  render()
})
keyButton('⌨', () => term.focus())

$('compose').addEventListener('submit', (e) => {
  e.preventDefault()
  const line = $<HTMLInputElement>('line')
  if (line.value) userInput(line.value)
  // Send Enter separately so TUIs (e.g. Claude Code) treat it as submit, not part of a paste.
  setTimeout(() => userInput('\r'), 60)
  line.value = ''
})

// Keep the layout above the on-screen keyboard (iOS doesn't resize the layout viewport).
let resizeTimer: number | undefined
function onViewportChange() {
  const h = window.visualViewport?.height
  if (h) document.documentElement.style.setProperty('--app-h', `${h}px`)
  clearTimeout(resizeTimer)
  resizeTimer = window.setTimeout(applySize, 150)
}
window.addEventListener('resize', onViewportChange)
window.visualViewport?.addEventListener('resize', onViewportChange)
onViewportChange()

render()
connect()

let toastTimer: number | undefined
function toast(text: string, ok = true) {
  const el = $('toast')
  el.textContent = text
  el.className = ok ? '' : 'bad'
  el.hidden = false
  clearTimeout(toastTimer)
  toastTimer = window.setTimeout(() => (el.hidden = true), 3500)
}

// "+" sheet: pick a folder and what to run; the laptop opens it in iTerm2/Terminal.
let preset = 'claude'
const dirInput = $<HTMLInputElement>('dir')
const cmdInput = $<HTMLInputElement>('cmd')

const shortDir = (d: string) => (d === '~' ? '~ home' : d.split(/[\\/]/).filter(Boolean).slice(-2).join('/'))

function chip(label: string, on: boolean, onTap: () => void, title?: string) {
  const b = document.createElement('button')
  b.type = 'button'
  b.textContent = label
  if (title) b.title = title
  b.classList.toggle('on', on)
  b.onclick = onTap
  return b
}

function renderSheet() {
  const dirs = [...new Set([...recent, '~'])]
  $('dirs').replaceChildren(
    ...dirs.map((d) =>
      chip(shortDir(d), dirInput.value === d, () => {
        dirInput.value = d
        renderSheet()
      }, d),
    ),
  )
  for (const b of $('presets').querySelectorAll<HTMLButtonElement>('button')) {
    b.classList.toggle('on', b.dataset.cmd === preset)
  }
  cmdInput.hidden = preset !== 'custom'
}

function openSheet() {
  dirInput.value = currentSession()?.cwd ?? recent[0] ?? '~'
  renderSheet()
  $('sheet').hidden = false
}

function closeSheet() {
  $('sheet').hidden = true
}

for (const b of $('presets').querySelectorAll<HTMLButtonElement>('button')) {
  b.onclick = () => {
    preset = b.dataset.cmd ?? ''
    renderSheet()
    if (preset === 'custom') cmdInput.focus()
  }
}
dirInput.addEventListener('input', renderSheet)
$('cancel').onclick = closeSheet
$('empty-new').onclick = openSheet
$('sheet').addEventListener('click', (e) => {
  if (e.target === e.currentTarget) closeSheet()
})

$('spawn').addEventListener('submit', (e) => {
  e.preventDefault()
  const cmd = preset === 'custom' ? cmdInput.value.trim() : preset
  if (preset === 'custom' && !cmd) return cmdInput.focus()
  if (ws?.readyState !== WebSocket.OPEN) return toast('Not connected to the laptop', false)
  send({ t: 'spawn', cwd: dirInput.value.trim() || '~', cmd })
  pending = { known: new Set(sessions.map((s) => s.id)), until: Date.now() + 20000 }
  closeSheet()
  toast('Opening on your laptop…')
})
