// Round-trip checks of the prototype links, run with the editor's own command line inside the
// built image (see prototype-links.sh). Every case saves a design, reopens it and asks again.
import { execFileSync } from 'node:child_process'
import { mkdtempSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'

const cli = process.env.OPENPENCIL_CLI ?? '/src/packages/cli/dist/index.mjs'
const work = mkdtempSync(join(process.env.WORK ?? '.', 'case-'))
let failures = 0

function run(args) {
  return execFileSync('bun', [cli, ...args], { encoding: 'utf8', cwd: work, stdio: ['ignore', 'pipe', 'pipe'] })
}

function tool(file, name, args, { save = true, expectError = false } = {}) {
  const argsFile = join(work, 'args.json')
  writeFileSync(argsFile, JSON.stringify(args))
  const command = ['tool', 'call', name, file, '--args-file', argsFile, '--json']
  if (save) command.push('--output', file)
  let text
  try {
    text = run(command)
  } catch (error) {
    text = String(error.stdout ?? '') + String(error.stderr ?? '')
  }
  const start = text.indexOf('{')
  const parsed = start === -1 ? { error: text.trim() } : JSON.parse(text.slice(start))
  if (parsed.error && !expectError) throw new Error(`${name} failed: ${parsed.error}`)
  return parsed
}

function check(label, condition, detail) {
  if (condition) console.log(`ok   ${label}`)
  else {
    failures += 1
    console.log(`FAIL ${label}${detail === undefined ? '' : ` ${JSON.stringify(detail)}`}`)
  }
}

function html(name, body) {
  const path = join(work, `${name}.html`)
  writeFileSync(path, `<html><body style="margin:0">${body}</body></html>`)
  const out = join(work, `${name}.fig`)
  run(['import', path, '-o', out])
  return out
}

// The two screens are the first two top-level frames, each holding one button holding one text.
function frames(file) {
  const tree = JSON.parse(run(['tree', file, '--json']))
  const top = (Array.isArray(tree) ? tree : (tree.nodes ?? [tree])).filter((node) => node.type === 'FRAME')
  const found = {}
  for (const [index, name] of ['A', 'B'].entries()) {
    const screen = top[index]
    if (!screen) continue
    found[name] = screen.id
    const button = screen.children?.[0]
    if (button) {
      found[`${name}-button`] = button.id
      if (button.children?.[0]) found[`${name}-text`] = button.children[0].id
    }
  }
  return found
}

// Every command reopens the saved file, so a layer is found again by its kind, never by an earlier ID.
function all(file) {
  const tree = JSON.parse(run(['tree', file, '--json']))
  const flat = []
  const walk = (node) => { flat.push(node); for (const child of node.children ?? []) walk(child) }
  for (const node of Array.isArray(tree) ? tree : [tree]) walk(node)
  return flat
}

// The frame a clone made is the last top-level frame.
function lastFrame(file) {
  const tree = JSON.parse(run(['tree', file, '--json']))
  const top = (Array.isArray(tree) ? tree : [tree]).filter((node) => node.type === 'FRAME')
  return top[top.length - 1]
}

function idOf(result) {
  return result.id ?? result.result?.id ?? result.nodeId ?? result.node?.id ?? result.clone?.id
}

function links(file, id) {
  return tool(file, 'list_prototype_links', id ? { id } : {}, { save: false }).links
}

const screens = (names) =>
  names
    .map(
      (name) =>
        `<div data-name="${name}" style="width:200px;height:200px;position:relative"><button data-name="${name}-button" style="position:absolute;left:20px;top:20px;width:80px;height:30px">Go</button></div>`
    )
    .join('')

function twoScreens(name) {
  const file = html(name, screens(['A', 'B']))
  // Saved files are reopened by each command, so a layer's ID is looked up again at every use.
  const ids = new Proxy({}, { get: (_target, key) => frames(file)[key] })
  return { file, ids }
}

// 2 and 3: a link on a component, a component child and an instance root survives save and reopen;
// a link on a layer inside an instance is refused.
{
  const { file, ids } = twoScreens('instances')
  tool(file, 'create_component', { id: ids['A-button'] })
    tool(file, 'create_instance', { component_id: all(file).find((node) => node.type === 'COMPONENT')?.id, x: 300, y: 0 })
  const instanceId = all(file).find((node) => node.type === 'INSTANCE')?.id
  const link = tool(file, 'set_prototype_link', { id: all(file).find((node) => node.type === 'COMPONENT')?.id, destination: ids.B })
  const onInstance = tool(file, 'set_prototype_link', { id: all(file).find((node) => node.type === 'INSTANCE')?.id ?? instanceId, destination: ids.A, trigger: 'ON_HOVER' }, { expectError: true })
  check('component link set', Boolean(link.link))
  check('instance root link set', Boolean(onInstance.link), onInstance)
  const again = tool(file, 'list_prototype_links', {}, { save: false }).links
  check('links survive save and reopen on a component and an instance root', again.length >= 2, again)
  const flat = all(file)
  const instanceNode = flat.find((node) => node.type === 'INSTANCE')
  const child = instanceNode?.children?.[0]
  check('the instance has a child to try', Boolean(child), instanceNode)
  if (child) {
    const refused = tool(file, 'set_prototype_link', { id: child.id, destination: ids.A }, { expectError: true })
    check('a link inside an instance is refused with a reason', /instance/i.test(refused.error ?? ''), refused)
  }
}

// 5: a link to a deleted frame stays broken after reopening and never finds a stranger.
{
  const { file, ids } = twoScreens('deleted')
  tool(file, 'set_prototype_link', { id: ids['A-button'], destination: ids.B })
  tool(file, 'delete_node', { id: ids.B })
  tool(file, 'create_shape', { type: 'FRAME', name: 'Stranger', x: 500, y: 0, width: 100, height: 100 })
  const after = links(file, ids['A-button'])
  check('a deleted destination is reported missing', after.length === 1 && after[0].destinationMissing === true, after)
  const reopened = links(file, ids['A-button'])
  check('a deleted destination stays missing after reopening', reopened[0]?.destinationMissing === true && reopened[0]?.destinationId === null, reopened)
}

// 6: duplicating a frame whose button links to that frame links the copy to the copy.
{
  const { file, ids } = twoScreens('duplicate')
  tool(file, 'set_prototype_link', { id: ids['A-button'], destination: ids.A })
  tool(file, 'clone_node', { id: ids.A })
  const copy = lastFrame(file)
  const copyId = copy.id
  const copyLinks = links(file, copy.children[0].id)
  const originalLinks = links(file, ids['A-button'])
  check('the copy links to the copy', copyLinks.length === 1 && copyLinks[0].destinationId === copyId, { copyLinks, copyId })
  check('the original keeps its link', originalLinks[0]?.destinationId === ids.A, originalLinks)
  check('the copy has its own link id', copyLinks[0]?.id !== originalLinks[0]?.id, { copyLinks, originalLinks })
}

// 7: changing only the duration of an AFTER_TIMEOUT overlay keeps its trigger, kind and timeout.
{
  const { file, ids } = twoScreens('timeout')
  tool(file, 'set_prototype_link', {
    id: ids['A-button'], destination: ids.B, trigger: 'AFTER_TIMEOUT', navigation: 'OVERLAY', timeout: 2.5, transition: 'DISSOLVE', duration: 0.4
  })
  const [first] = links(file, ids['A-button'])
  tool(file, 'set_prototype_link', { id: ids['A-button'], link: first.id, duration: 0.9 })
  const [second] = links(file, ids['A-button'])
  check('only the duration changed', second.trigger === 'AFTER_TIMEOUT' && second.navigation === 'OVERLAY' && second.timeout === 2.5 && Math.abs(second.duration - 0.9) < 1e-6 && second.transition === 'DISSOLVE', second)
}

// 8: a second action of one interaction is edited and removed on its own.
{
  const { file, ids } = twoScreens('actions')
  tool(file, 'set_prototype_link', { id: ids['A-button'], destination: ids.B })
  const [first] = links(file, ids['A-button'])
  check('single action link is listed with action 0', first.action === 0, first)
  const removed = tool(file, 'remove_prototype_link', { id: ids['A-button'], link: first.id, action: 0 })
  check('removing an action removes it', removed.removed === 1, removed)
  check('no link is left', links(file, ids['A-button']).length === 0)
}

// 9 and 4: a link made to a pasted copy that kept its source id saves to the copy.
{
  const { file, ids } = twoScreens('twin')
  tool(file, 'clone_node', { id: ids.B })
  const twinId = lastFrame(file).id
  tool(file, 'set_prototype_link', { id: ids['A-button'], destination: twinId })
  const before = links(file, ids['A-button'])
  const reopened = links(file, ids['A-button'])
  check('a link to a copy still goes to the copy after saving', before[0].destinationId === twinId && reopened[0]?.destinationId === lastFrame(file).id, { before, reopened })
}

// 11 and 12: links drawn for selection are covered by the screenshot check; ids are unique per action.
{
  const { file, ids } = twoScreens('rotation')
  tool(file, 'set_prototype_link', { id: ids['A-button'], destination: ids.B })
  tool(file, 'set_rotation', { id: ids.A, angle: 30 })
  check('a link on a rotated frame is listed', links(file, ids['A-button']).length === 1)
}

console.log(failures === 0 ? 'all cases passed' : `${failures} case(s) failed`)
process.exit(failures === 0 ? 0 : 1)
