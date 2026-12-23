/**
 * 客户端分层缓存模块（S 级 IndexedDB + A 级内存/WebStorage SWR + 并发请求去重 + 写操作自动失效）
 *
 * 设计原则：
 * 1. 历史不变的大体积数据（B站雪碧图索引、分P元信息）→ IndexedDB LRU（7天 TTL，上限 40 场）
 * 2. 高频跨页大 JSON（游戏陈列馆、游戏详情、回放场次、油猴回放列表、帮认列表、Steam 搜索）→ 内存 / WebStorage SWR + 请求去重
 * 3. 实时协作数据（单场切片/投票、留言板、身份信息、后台接口）→ 绝不做强缓存
 * 4. 任何站内写操作（打标、投票、认领、新建游戏、对齐等）自动清理对应缓存前缀，杜绝旧数据回弹
 */

export type StorageKind = 'memory' | 'session' | 'local'

interface CacheRecord<T = unknown> {
  value: T
  savedAt: number
}

const STORAGE_PREFIX = 'biliup_cache_v1:'
const memoryStore = new Map<string, CacheRecord>()
const inflightRequests = new Map<string, Promise<unknown>>()
const MAX_MEMORY_ENTRIES = 180

function getWebStorage(kind: StorageKind): Storage | null {
  if (typeof window === 'undefined') return null
  try {
    if (kind === 'session') return window.sessionStorage
    if (kind === 'local') return window.localStorage
  } catch {
    return null
  }
  return null
}

function readRecord<T>(key: string, storage: StorageKind): CacheRecord<T> | null {
  const mem = memoryStore.get(key) as CacheRecord<T> | undefined
  if (mem) return mem
  const ws = getWebStorage(storage)
  if (!ws) return null
  try {
    const raw = ws.getItem(STORAGE_PREFIX + key)
    if (!raw) return null
    const parsed = JSON.parse(raw) as CacheRecord<T>
    if (!parsed || typeof parsed.savedAt !== 'number') return null
    memoryStore.set(key, parsed)
    return parsed
  } catch {
    return null
  }
}

function writeRecord<T>(key: string, value: T, storage: StorageKind): void {
  const rec: CacheRecord<T> = { value, savedAt: Date.now() }
  if (memoryStore.size >= MAX_MEMORY_ENTRIES) {
    const firstKey = memoryStore.keys().next().value
    if (firstKey) memoryStore.delete(firstKey)
  }
  memoryStore.set(key, rec)

  const ws = getWebStorage(storage)
  if (!ws) return
  try {
    ws.setItem(STORAGE_PREFIX + key, JSON.stringify(rec))
  } catch {
    // Quota exceeded: evict oldest biliup_cache_v1 entries in this storage and retry once
    try {
      const keys: Array<{ k: string; t: number }> = []
      for (let i = 0; i < ws.length; i++) {
        const k = ws.key(i)
        if (!k || !k.startsWith(STORAGE_PREFIX)) continue
        try {
          const parsed = JSON.parse(ws.getItem(k) || '{}')
          keys.push({ k, t: Number(parsed?.savedAt) || 0 })
        } catch {
          keys.push({ k, t: 0 })
        }
      }
      keys.sort((a, b) => a.t - b.t)
      for (const victim of keys.slice(0, Math.max(3, Math.ceil(keys.length / 2)))) {
        ws.removeItem(victim.k)
      }
      ws.setItem(STORAGE_PREFIX + key, JSON.stringify(rec))
    } catch {
      // ignore storage quota errors; in-memory cache remains active
    }
  }
}

/**
 * 同步读取仍处于可用窗口（maxStaleMs）内的缓存数据，供页面挂载时 0ms 首屏直出。
 */
export function peekCache<T>(key: string, storage: StorageKind = 'memory', maxStaleMs = 15 * 60_000): T | null {
  const rec = readRecord<T>(key, storage)
  if (!rec) return null
  if (Date.now() - rec.savedAt > maxStaleMs) return null
  return rec.value
}

export function setCacheValue<T>(key: string, value: T, storage: StorageKind = 'memory'): void {
  writeRecord(key, value, storage)
}

export interface CachedFetchOptions<T> {
  key: string
  fetcher: () => Promise<T>
  /** 新鲜期：期内直接命中缓存不发网络请求 */
  ttlMs: number
  /** 允许陈旧直出并后台静默刷新的最大时长（默认 5 * ttlMs） */
  maxStaleMs?: number
  storage?: StorageKind
  /** 跳过缓存强制拉取最新 */
  force?: boolean
  /** 若返回 false 则不写入缓存（如避免缓存空搜索结果） */
  shouldCache?: (val: T) => boolean
  /** SWR 后台刷新拿到新数据后的回调 */
  onRevalidated?: (val: T) => void
}

/**
 * 统一 SWR + 并发请求去重获取函数
 */
export async function cachedFetch<T>(opts: CachedFetchOptions<T>): Promise<T> {
  const {
    key,
    fetcher,
    ttlMs,
    maxStaleMs = ttlMs * 5,
    storage = 'memory',
    force = false,
    shouldCache,
    onRevalidated,
  } = opts

  const runNetwork = (): Promise<T> => {
    const existing = inflightRequests.get(key) as Promise<T> | undefined
    if (existing) return existing
    const p = fetcher()
      .then((val) => {
        if (!shouldCache || shouldCache(val)) {
          writeRecord(key, val, storage)
        }
        return val
      })
      .finally(() => {
        inflightRequests.delete(key)
      })
    inflightRequests.set(key, p)
    return p
  }

  if (!force) {
    const rec = readRecord<T>(key, storage)
    if (rec) {
      const age = Date.now() - rec.savedAt
      if (age < ttlMs) {
        return rec.value
      }
      if (age < maxStaleMs) {
        // SWR：立即返回缓存，同时后台静默刷新
        runNetwork()
          .then((fresh) => {
            onRevalidated?.(fresh)
          })
          .catch(() => {
            // 后台静默刷新失败不影响当前已展示数据
          })
        return rec.value
      }
    }
  }

  return runNetwork()
}

export function invalidateCacheByPrefix(...prefixes: string[]): void {
  if (prefixes.length === 0) return

  for (const key of Array.from(memoryStore.keys())) {
    if (prefixes.some((p) => key.startsWith(p))) {
      memoryStore.delete(key)
    }
  }

  for (const kind of ['session', 'local'] as const) {
    const ws = getWebStorage(kind)
    if (!ws) continue
    const toRemove: string[] = []
    for (let i = 0; i < ws.length; i++) {
      const fullKey = ws.key(i)
      if (!fullKey || !fullKey.startsWith(STORAGE_PREFIX)) continue
      const logical = fullKey.slice(STORAGE_PREFIX.length)
      if (prefixes.some((p) => logical.startsWith(p))) {
        toRemove.push(fullKey)
      }
    }
    for (const k of toRemove) {
      try {
        ws.removeItem(k)
      } catch {
        // ignore
      }
    }
  }
}

// ==================== S 级 IndexedDB 大对象 LRU 缓存（雪碧图时间轴 & 分P元信息） ====================

const IDB_NAME = 'biliup_clip_cache_v1'
const IDB_STORE = 'kv'
const IDB_MAX_ENTRIES = 45

interface IDBRecord<T = unknown> {
  key: string
  value: T
  savedAt: number
  accessedAt: number
}

let dbPromise: Promise<IDBDatabase | null> | null = null
const idbMemoryFallback = new Map<string, IDBRecord>()

function openIDB(): Promise<IDBDatabase | null> {
  if (typeof indexedDB === 'undefined') return Promise.resolve(null)
  if (dbPromise) return dbPromise
  dbPromise = new Promise<IDBDatabase | null>((resolve) => {
    try {
      const req = indexedDB.open(IDB_NAME, 1)
      req.onupgradeneeded = () => {
        const db = req.result
        if (!db.objectStoreNames.contains(IDB_STORE)) {
          const store = db.createObjectStore(IDB_STORE, { keyPath: 'key' })
          store.createIndex('accessedAt', 'accessedAt', { unique: false })
        }
      }
      req.onsuccess = () => resolve(req.result)
      req.onerror = () => resolve(null)
    } catch {
      resolve(null)
    }
  })
  return dbPromise
}

export async function idbGet<T>(key: string, ttlMs: number): Promise<T | null> {
  const now = Date.now()
  const mem = idbMemoryFallback.get(key) as IDBRecord<T> | undefined
  if (mem) {
    if (now - mem.savedAt <= ttlMs) {
      mem.accessedAt = now
      return mem.value
    }
    idbMemoryFallback.delete(key)
  }

  const db = await openIDB()
  if (!db) return null

  return new Promise<T | null>((resolve) => {
    try {
      const tx = db.transaction(IDB_STORE, 'readwrite')
      const store = tx.objectStore(IDB_STORE)
      const getReq = store.get(key)
      getReq.onsuccess = () => {
        const rec = getReq.result as IDBRecord<T> | undefined
        if (!rec) {
          resolve(null)
          return
        }
        if (now - rec.savedAt > ttlMs) {
          try {
            store.delete(key)
          } catch {
            // ignore
          }
          resolve(null)
          return
        }
        rec.accessedAt = now
        try {
          store.put(rec)
        } catch {
          // ignore
        }
        idbMemoryFallback.set(key, rec)
        resolve(rec.value)
      }
      getReq.onerror = () => resolve(null)
    } catch {
      resolve(null)
    }
  })
}

export async function idbSet<T>(key: string, value: T): Promise<void> {
  const now = Date.now()
  const rec: IDBRecord<T> = { key, value, savedAt: now, accessedAt: now }
  if (idbMemoryFallback.size >= 16) {
    const first = idbMemoryFallback.keys().next().value
    if (first) idbMemoryFallback.delete(first)
  }
  idbMemoryFallback.set(key, rec)

  const db = await openIDB()
  if (!db) return

  await new Promise<void>((resolve) => {
    try {
      const tx = db.transaction(IDB_STORE, 'readwrite')
      const store = tx.objectStore(IDB_STORE)
      store.put(rec)
      // 超出容量上限时按最近访问时间 LRU 淘汰最老条目
      const countReq = store.count()
      countReq.onsuccess = () => {
        const excess = countReq.result - IDB_MAX_ENTRIES
        if (excess <= 0) return
        const idx = store.index('accessedAt')
        let removed = 0
        const cursorReq = idx.openCursor()
        cursorReq.onsuccess = () => {
          const cursor = cursorReq.result
          if (!cursor || removed >= excess) return
          cursor.delete()
          removed++
          cursor.continue()
        }
      }
      tx.oncomplete = () => resolve()
      tx.onerror = () => resolve()
    } catch {
      resolve()
    }
  })
}

export async function idbDelete(key: string): Promise<void> {
  idbMemoryFallback.delete(key)
  const db = await openIDB()
  if (!db) return
  await new Promise<void>((resolve) => {
    try {
      const tx = db.transaction(IDB_STORE, 'readwrite')
      tx.objectStore(IDB_STORE).delete(key)
      tx.oncomplete = () => resolve()
      tx.onerror = () => resolve()
    } catch {
      resolve()
    }
  })
}
