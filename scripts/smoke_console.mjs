// The server URL and its short-lived token come from the isolated harness over stdin.
import assert from 'node:assert/strict'
import fs from 'node:fs'
const { base, token, profileHome } = JSON.parse(fs.readFileSync(0, 'utf8'))
const url = new URL('/api/console', base)
url.protocol = 'ws:'
url.searchParams.set('token', token)
url.searchParams.set('profile', 'work')
const ws = new WebSocket(url)
const timer = setTimeout(() => { console.error('console timeout'); process.exit(1) }, 15000)
const pending = []
const queue = []
ws.addEventListener('message', event => {
  const frame = JSON.parse(event.data)
  if (pending.length) pending.shift()(frame)
  else queue.push(frame)
})
async function next(type, status) {
  const frame = queue.length ? queue.shift() : await new Promise(resolve => pending.push(resolve))
  assert.equal(frame.type, type)
  if (status) assert.equal(frame.status, status)
  return frame
}
const send = (type, command) => ws.send(JSON.stringify({type, command}))
try {
  assert.equal((await next('ready')).profile, 'work')
  send('input', 'config path')
  const path = (await next('output')).data
  assert.equal(fs.realpathSync(path), fs.realpathSync(profileHome+'/config.yaml'))
  await next('complete', 'ok')
  send('input', 'config set display.skin default')
  await next('confirm_required')
  await next('complete','confirm_required')
  send('confirm','config set display.skin impostor')
  await next('error')
  send('confirm')
  await next('output')
  await next('complete','ok')
  assert.match(fs.readFileSync(path,'utf8'), /skin: default/)
  send('input','exit')
  await next('complete','exit')
} finally {
  ws.close()
  clearTimeout(timer)
}
