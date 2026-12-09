// 生成 Wails 绑定 ByID → Go Service 方法名映射。
// 用法（仓库根）：node src/win7/scripts/gen-rpc-map.mjs
import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../../..')
const bindingsDir = path.join(root, 'src/frontend/bindings/yx-daq/internal/app')
const outFile = path.join(root, 'src/frontend/src/win7/rpcMap.ts')

const serviceByFile = {
  calibrationservice: 'CalibrationService',
  configservice: 'ConfigService',
  dataservice: 'DataService',
  deviceservice: 'DeviceService',
  fiveholeservice: 'FiveHoleService',
  logservice: 'LogService',
  motionservice: 'MotionService',
  pitotservice: 'PitotService',
  threeholeservice: 'ThreeHoleService',
}

const entries = []
for (const [file, service] of Object.entries(serviceByFile)) {
  const text = fs.readFileSync(path.join(bindingsDir, `${file}.ts`), 'utf8')
  const matches = [...text.matchAll(/export function (\w+)\s*\(/g)]
  for (let i = 0; i < matches.length; i++) {
    const start = matches[i].index
    const end = i + 1 < matches.length ? matches[i + 1].index : text.length
    const block = text.slice(start, end)
    const id = block.match(/\$Call\.ByID\((\d+)/)
    if (id) entries.push([Number(id[1]), service, matches[i][1]])
  }
}
entries.sort((a, b) => a[0] - b[0])

const lines = entries.map(([id, service, method]) => `  ${id}: { service: '${service}', method: '${method}' },`)
const output = `// 本文件由 win7/scripts/gen-rpc-map.mjs 生成，请勿手动编辑。\n// Wails 绑定里的 ByID 数字与 Go Service 方法名的映射。\nexport const rpcMap: Record<number, { service: string; method: string }> = {\n${lines.join('\n')}\n}\n`
fs.writeFileSync(outFile, output)
console.log(`Generated ${entries.length} RPC mappings -> ${outFile}`)
