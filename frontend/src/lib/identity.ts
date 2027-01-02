import { reactive } from 'vue'
import { getBiliBridge, waitForBiliBridge, type ScriptIdentity } from './biliBridge'
import { identityBackup } from './identityBackup'

export const PRIVATE_ID_KEY = 'biliup_sb_private_user_id'
export const NICKNAME_KEY = 'biliup_sb_nickname'
const changed = '身份已在其他页面变更，请重新检查'
const check = '无法确认已有身份，请检查站点存储权限或在身份中心恢复备份'
type ScriptState = ScriptIdentity['state'] | 'absent' | 'outdated' | 'failed' | 'conflict'
export const identityStatus = reactive({
  ready: false, local: false, backup: false, conflict: false, warning: '', script: 'absent' as ScriptState,
})

function valid(value: string) {
  return value.trim().length >= 8 && !/[\x00-\x1f\x7f\u0100-\uffff]/.test(value)
}
function local() {
  return localStorage.getItem(PRIVATE_ID_KEY)?.trim() || ''
}

// 串行处理当前页面的请求。跨标签页优先用 Web Locks，无此接口时由 IDB 事务做比较后写入。
let queue = Promise.resolve()
function exclusive<T>(fn: () => Promise<T>): Promise<T> {
  const job = queue.then(() => navigator.locks?.request
    ? navigator.locks.request(PRIVATE_ID_KEY, fn)
    : fn())
  queue = job.then(() => {}, () => {})
  return job
}

async function scriptCopy(): Promise<{ state: ScriptState; id: string }> {
  const bridge = getBiliBridge()
  if (!bridge?.readIdentity) return { state: bridge ? 'outdated' : 'absent', id: '' }
  let timer: number | undefined
  try {
    const info = await Promise.race([
      bridge.readIdentity(),
      new Promise<never>((_, fail) => { timer = window.setTimeout(fail, 1800) }),
    ])
    if (info.state === 'linked' && valid(info.privateUserId)) return { state: 'linked', id: info.privateUserId }
    if (info.state === 'available' || info.state === 'unlinked') return { state: info.state, id: '' }
  } catch { /* 脚本异常不能触发身份重建 */ } finally { clearTimeout(timer) }
  return { state: 'failed', id: '' }
}

async function readCopies(allowRepair = false) {
  const [backup, script] = await Promise.all([
    identityBackup().catch(() => null), scriptCopy(),
  ])
  const primary = local()
  if (!allowRepair && ((primary && !valid(primary)) || (backup && !valid(backup)))) throw new Error('已有密钥格式异常，已保留原数据，请手动导入有效密钥')
  return { primary, backup, script }
}
type Copies = Awaited<ReturnType<typeof readCopies>>

function publish(c: Copies) {
  const id = c.primary
  const conflict = Boolean(id && c.backup && id !== c.backup)
  const scriptConflict = Boolean(id && c.script.id && id !== c.script.id)
  Object.assign(identityStatus, {
    local: Boolean(id), backup: Boolean(id && id === c.backup), ready: true,
    conflict, script: scriptConflict ? 'conflict' : c.script.state,
    warning: conflict ? '浏览器和本地备份中的身份不同，请选择要保留的身份'
      : scriptConflict ? '网页与脚本身份不同，请选择同步方向或解除授权'
      : c.backup === null ? 'IndexedDB 备份不可用，请检查站点存储权限'
      : c.script.state === 'failed' ? '油猴身份读取失败，请重试' : '',
  })
}

// 浏览器与备份都更换成功后才通知 UI。另一个标签页先写入时，禁止以旧值覆盖。
async function persist(c: Copies, id: string) {
  if (!valid(id)) throw new Error('密钥至少需要 8 位有效字符')
  if (local() !== c.primary) throw new Error(changed)
  const previous = c.backup
  if (previous !== null && previous !== id) {
    await identityBackup({ expected: previous, next: id })
  }
  try {
    if (local() !== c.primary) throw new Error(changed)
    if (c.primary !== id) {
      localStorage.setItem(PRIVATE_ID_KEY, id)
      if (local() !== id) throw new Error(changed)
    }
  } catch (err) {
    if (previous !== null && previous !== id) {
      await identityBackup({ expected: id, next: previous }).catch(() => {})
    }
    throw err
  }
  if (c.primary && c.primary !== id) localStorage.removeItem(NICKNAME_KEY)
  c.primary = id
  if (previous !== null) c.backup = id
}

async function resolveCopies(beforeCreation = false) {
  let c = await readCopies()
  // 扩展可能晚于 Vue 注入。仅在即将创建身份前等待，普通浏览不受影响。
  if (beforeCreation && !c.primary && c.backup === '' && c.script.state === 'absent') {
    await waitForBiliBridge()
    c = await readCopies()
  }
  const id = c.primary || c.backup || c.script.id
  if (id && (!c.primary || c.backup === '')) {
    // 只补缺，不覆盖不一致的副本。已有本地 ID 在备份写入失败时仍可沿用。
    try { await persist(c, id) } catch (e) {
      if (!c.primary || local() !== c.primary) throw e
      c.backup = null
    }
  }
  publish(c)
  return c
}

let initialized: Promise<string> | undefined
export function refreshIdentity() {
  initialized = exclusive(resolveCopies).then(c => c.primary).catch(e => {
    Object.assign(identityStatus, { ready: true, local: Boolean(currentPrivateID()), backup: false, conflict: false, warning: e instanceof Error ? e.message : check })
    initialized = undefined
    return ''
  })
  return initialized
}

export function currentPrivateID(): string {
  try {
    const id = local()
    return valid(id) ? id : ''
  } catch { return '' }
}

function announce(id: string) {
  initialized = Promise.resolve(id)
  window.dispatchEvent(new CustomEvent('biliup:identity-changed'))
}
function openCenter(message: string): never {
  window.dispatchEvent(new CustomEvent('biliup:open-identity'))
  throw new Error(message)
}

export async function identityForRequest(contribution = false): Promise<string> {
  if (!contribution) {
    if (!initialized) return refreshIdentity()
    const id = await initialized
    return currentPrivateID() === id ? id : refreshIdentity()
  }
  return exclusive(async () => {
    const c = await resolveCopies(true)
    if (identityStatus.conflict || identityStatus.script === 'conflict') openCenter(identityStatus.warning)
    if (c.primary) return c.primary
    if (c.backup === null || c.script.state === 'failed') openCenter(check)
    if (c.script.state === 'available') openCenter('该站点有脚本身份，请先选择恢复或创建独立身份')
    if (!window.confirm('此浏览器还没有本站身份。确定创建新身份并继续？已有贡献请取消，在身份中心恢复。')) {
      openCenter('已取消创建身份')
    }
    return create(c)
  })
}

async function create(c: Copies) {
  if (c.primary || c.backup || c.script.id) throw new Error(changed)
  if (c.backup === null || c.script.state === 'failed') throw new Error(check)
  const bytes = crypto.getRandomValues(new Uint8Array(20))
  const id = Array.from(bytes, b => b.toString(16).padStart(2, '0')).join('')
  await persist(c, id)
  publish(c)
  announce(id)
  return id
}

// 从身份中心显式创建，允许用户选择与未授权的脚本身份分开使用。
export function createIdentity() {
  return exclusive(async () => {
    const c = await resolveCopies(true)
    if (c.primary) { announce(c.primary); return c.primary }
    return create(c)
  })
}

export type Choice = 'local' | 'backup' | 'script' | 'link' | 'unlink' | 'import'
export function chooseIdentity(action: Choice, expected: string, imported = '') {
  return exclusive(async () => {
    const c = await readCopies(action === 'import')
    if (expected !== (valid(c.primary) ? c.primary : '')) throw new Error(changed)
    const bridge = getBiliBridge()
    if (action === 'unlink') {
      if (!await bridge?.unlinkIdentity?.()) throw new Error('解除授权失败，请检查脚本')
      c.script = await scriptCopy()
      publish(c)
      return c.primary
    }
    let next = c.primary
    if (action === 'backup') next = c.backup || ''
    if (action === 'import') next = imported.trim()
    if (action === 'script' || action === 'link') {
      if (!bridge?.linkIdentity || (action === 'link' && !next)) throw new Error('请先确认网页和脚本身份')
      const reply = await bridge.linkIdentity(action === 'link' ? next : undefined)
      if (reply.state !== 'linked' || !valid(reply.privateUserId)) throw new Error('脚本未授权')
      if (action === 'link' && next !== reply.privateUserId) throw new Error(changed)
      c.script = { state: 'linked', id: reply.privateUserId }
      next = reply.privateUserId
    }
    if (!valid(next)) throw new Error('请输入至少 8 位可用于请求头的有效密钥，建议使用字母和数字')
    if (c.backup === null && next !== c.primary && action !== 'import') throw new Error(check)
    const sync = c.script.state === 'linked' && c.script.id === c.primary && next !== c.primary
    await persist(c, next)
    if (sync && bridge?.linkIdentity) {
      try {
        await bridge.linkIdentity(next)
      } catch { /* 保留脚本副本，显示冲突，用户决定同步方向 */ }
      c.script = await scriptCopy()
    }
    publish(c)
    announce(next)
    return next
  })
}

let listening = false
export function listenForIdentityChanges() {
  if (listening) return
  listening = true
  const update = async () => {
    const before = await initialized
    const now = await refreshIdentity()
    if (now !== before) announce(now)
  }
  window.addEventListener('storage', event => {
    if (event.key === PRIVATE_ID_KEY || event.key === null) void update()
  })
  window.addEventListener('biliup:bridge-ready', update)
  window.addEventListener('pageshow', event => { if (event.persisted) void update() })
}
