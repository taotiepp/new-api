import fs from 'node:fs/promises'
import path from 'node:path'

const LOCALES_DIR = path.resolve('src/i18n/locales')

function stableStringify(obj) {
  return JSON.stringify(obj, null, 2) + '\n'
}

const newKeys = {
  en: {
    'Failed to load source IPs': 'Failed to load source IPs',
    Location: 'Location',
    'Source IP': 'Source IP',
    'Source IPs': 'Source IPs',
    'Top 20 client IPs by request count. The list stays empty until request IP logging is on.':
      'Top 20 client IPs by request count. The list stays empty until request IP logging is on.',
    'Unknown location': 'Unknown location',
  },
  zh: {
    'Failed to load source IPs': '加载来源 IP 失败',
    Location: '归属地',
    'Source IP': '来源 IP',
    'Source IPs': '来源 IP',
    'Top 20 client IPs by request count. The list stays empty until request IP logging is on.':
      '按请求数排列的前 20 个客户端 IP。未开启请求 IP 记录时，此列表为空。',
    'Unknown location': '未知归属地',
  },
  'zh-TW': {
    'Failed to load source IPs': '載入來源 IP 失敗',
    Location: '歸屬地',
    'Source IP': '來源 IP',
    'Source IPs': '來源 IP',
    'Top 20 client IPs by request count. The list stays empty until request IP logging is on.':
      '依請求數排列的前 20 個客戶端 IP。未開啟請求 IP 記錄時，此列表為空。',
    'Unknown location': '未知歸屬地',
  },
}

async function main() {
  let totalAdded = 0

  for (const [locale, trans] of Object.entries(newKeys)) {
    const filePath = path.join(LOCALES_DIR, `${locale}.json`)
    const json = JSON.parse(await fs.readFile(filePath, 'utf8'))

    let count = 0
    for (const [key, value] of Object.entries(trans)) {
      if (!Object.prototype.hasOwnProperty.call(json.translation, key)) {
        json.translation[key] = value
        count++
      } else if (json.translation[key] !== value) {
        json.translation[key] = value
        count++
      }
    }

    if (count > 0) {
      json.translation = Object.fromEntries(
        Object.entries(json.translation).sort(([a], [b]) => a.localeCompare(b))
      )
      await fs.writeFile(filePath, stableStringify(json), 'utf8')
    }

    console.log(`${locale}: ${count} translations applied`)
    totalAdded += count
  }

  console.log(`\nTotal: ${totalAdded} translations applied`)
}

main().catch((err) => {
  console.error(err)
  process.exitCode = 1
})
