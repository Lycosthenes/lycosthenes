// 独立于有过期和淘汰策略的影音缓存。读不到与已确认空库必须区分。
export function identityBackup(change?: { expected: string; next: string }): Promise<string> {
  return new Promise((resolve, reject) => {
    const request = indexedDB.open('lycosthenes-identity', 1)
    let ended = false
    let tx: IDBTransaction | undefined
    const fail = () => {
      ended = true
      clearTimeout(timer)
      reject(new Error('身份备份不可用，请检查浏览器的站点存储权限'))
    }
    const timer = window.setTimeout(() => {
      try { tx?.abort() } catch { /* 已结束 */ }
      fail()
    }, 4000)
    request.onblocked = request.onerror = fail
    request.onupgradeneeded = () => request.result.createObjectStore('identity')
    request.onsuccess = () => {
      const db = request.result
      if (ended) { db.close(); return }
      try {
        tx = db.transaction('identity', change ? 'readwrite' : 'readonly')
        const store = tx.objectStore('identity')
        const read = store.get('active')
        let value = ''
        tx.onabort = fail
        tx.oncomplete = () => {
          clearTimeout(timer)
          resolve(value)
        }
        read.onsuccess = () => {
          value = read.result === undefined ? '' : read.result
          if (typeof value !== 'string' || (change && value !== change.expected)) {
            tx!.abort()
          } else if (change) {
            value = change.next
            store.put(value, 'active')
          }
        }
      } catch { fail() } finally { db.close() }
    }
  })
}
