// Writes public/THIRD-PARTY-LICENSES.txt: the license of each package the built app contains (run after changing
// the dependencies; `pnpm build` copies it into dist/, served at /THIRD-PARTY-LICENSES.txt).
import { execSync } from 'node:child_process'
import { existsSync, readdirSync, readFileSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'

const list = JSON.parse(execSync('pnpm licenses list --prod --json', { encoding: 'utf8' }))
const out = ['Third-party software in the ycode-platform web app (web/dist)\n']
for (const [license, pkgs] of Object.entries(list)) {
  for (const p of pkgs) {
    if (p.name.startsWith('@types/') || p.name === 'csstype') continue   // (types: not in the built app)
    const dir = p.paths?.[0]
    const file = dir && existsSync(dir) ? readdirSync(dir).find(f => /^licen[cs]e/i.test(f)) : null
    out.push(`\n==== ${p.name} ${p.versions?.join(', ') ?? ''} (${license})\n`)
    out.push(file ? readFileSync(join(dir, file), 'utf8').trim() + '\n' : `${license}: see https://www.npmjs.com/package/${p.name}\n`)
  }
}
// (a dev dependency whose stylesheet is built in: shadcn/tailwind.css)
for (const name of ['shadcn']) {
  const dir = join('node_modules', name)
  const file = existsSync(dir) ? readdirSync(dir).find(f => /^licen[cs]e/i.test(f)) : null
  out.push(`\n==== ${name} (MIT; its stylesheet)\n`)
  out.push(file ? readFileSync(join(dir, file), 'utf8').trim() + '\n' : 'MIT: see https://github.com/shadcn-ui/ui\n')
}
writeFileSync('public/THIRD-PARTY-LICENSES.txt', out.join(''))
console.log('public/THIRD-PARTY-LICENSES.txt:', out.filter(l => l.startsWith('\n====')).length, 'packages')
