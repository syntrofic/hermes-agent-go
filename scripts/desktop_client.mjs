// Adapt a private git archive, never the upstream checkout. The desktop's
// existing explicit launcher option takes priority over the shipped backend.
import assert from 'node:assert/strict'
import { createHash } from 'node:crypto'
import { existsSync, readFileSync, writeFileSync } from 'node:fs'
import { resolve } from 'node:path'
const root = resolve(process.argv[2])
assert(!existsSync(resolve(root,'.git')), 'expected an isolated git archive')
const electron = resolve(root,'apps/desktop/electron')
const bridge = readFileSync(resolve(electron,'local-gateway-python.ts'),'utf8')
const literal = bridge.split('const TICKET_SCRIPT = '+String.fromCharCode(96))[1].split(String.fromCharCode(96))[0]
const script = literal.replaceAll('\\\\', '\\')
assert.equal(createHash('sha256').update(script).digest('hex'), 'b581b5c7baed8242d3268a29eef4bcab55970693a0fdf00c261a33d0294f9d01')
const file = resolve(electron,'main.ts')
const source = readFileSync(file,'utf8')
const original = '  const hermesOverride: string | undefined = process.env.HERMES_DESKTOP_HERMES'
assert.equal(source.split(original).length,2)
const replacement = [
  "  const goBinary = path.join(process.resourcesPath, 'hermes-go', process.platform === 'win32' ? 'hermes.exe' : 'hermes')",
  original + ' ||',
  '    (IS_PACKAGED && fs.existsSync(goBinary) ? goBinary : undefined)'
].join('\n')
writeFileSync(file,source.replace(original,replacement))
