import { batchLimit, csvRow } from './BatchRows'

const maxFile = 4 * 1024 * 1024
const utf8 = new TextDecoder('utf-8', { fatal: true })
const malformed = '无法读取工作簿，请另存为标准 XLSX 或 UTF-8 CSV'

// Open only the XML parts used by a single sheet, in memory. Bound actual inflated bytes
// as well as the declared sizes, and check the ZIP CRC before accepting payment data.
function workbook(bytes: Uint8Array) {
  const fields = new DataView(bytes.buffer)
  const short = (at: number) => fields.getUint16(at, true)
  const long = (at: number) => fields.getUint32(at, true)
  let end = bytes.length - 22
  while (end >= 0 && long(end) !== 0x06054b50) end--
  if (end < 0 || short(end + 10) > 1024) throw new Error(malformed)
  const files = new Map<string, number>()
  let offset = long(end + 16)
  for (let i = 0; i < short(end + 10); i++) {
    if (long(offset) !== 0x02014b50) throw new Error(malformed)
    const nameSize = short(offset + 28)
    const name = utf8.decode(bytes.subarray(offset + 46, offset + 46 + nameSize))
    if (files.has(name)) throw new Error(malformed)
    files.set(name, offset)
    offset += 46 + nameSize + short(offset + 30) + short(offset + 32)
  }
  async function xml(name: string) {
    const file = files.get(name)
    if (file === undefined || short(file + 8) & 1) throw new Error(malformed)
    const method = short(file + 10), size = long(file + 24), local = long(file + 42)
    if (size > maxFile || (method !== 0 && method !== 8) || long(local) !== 0x04034b50) throw new Error(malformed)
    const start = local + 30 + short(local + 26) + short(local + 28)
    const source = new Blob([bytes.slice(start, start + long(file + 20))]).stream()
    const reader = (method === 8 ? source.pipeThrough(new DecompressionStream('deflate-raw')) : source).getReader()
    const data = new Uint8Array(size)
    let count = 0
    while (true) {
      const { value, done } = await reader.read()
      if (done) break
      if (count + value.length > size) {
        await reader.cancel()
        throw new Error(malformed)
      }
      data.set(value, count)
      count += value.length
    }
    let crc = -1
    for (const byte of data) {
      crc ^= byte
      for (let i = 0; i < 8; i++) crc = crc & 1 ? (crc >>> 1) ^ 0xedb88320 : crc >>> 1
    }
    if (count !== size || (~crc >>> 0) !== long(file + 16)) throw new Error(malformed)
    const text = utf8.decode(data)
    if (/<!DOCTYPE|<!ENTITY/i.test(text)) throw new Error(malformed)
    const document = new DOMParser().parseFromString(text, 'application/xml')
    if (document.querySelector('parsererror')) throw new Error(malformed)
    return document
  }
  return { files, xml }
}

// XLSX stores dates and percentages as ordinary numbers. Only accept numeric
// formats that show the stored amount without scaling or rounding it.
function amountPrecisions(styles?: Document) {
  if (!styles) return [Infinity]
  const formats = new Map<number, number>([
    [0, Infinity], [1, 0], [2, 2], [3, 0], [4, 2],
    [37, 0], [38, 0], [39, 2], [40, 2], [49, Infinity],
  ])
  for (const format of styles.querySelectorAll('numFmts > numFmt')) {
    const id = Number(format.getAttribute('numFmtId'))
    const code = format.getAttribute('formatCode')?.split(';')[0] || ''
    const decimal = /^(?:#,##)?0(?:\.([0#]+))?$/.exec(code)
    if (/^general$/i.test(code)) formats.set(id, Infinity)
    else if (decimal) formats.set(id, decimal[1]?.length || 0)
    else formats.delete(id)
  }
  const bases = styles.querySelectorAll('cellStyleXfs > xf')
  const cells = styles.querySelectorAll('cellXfs > xf')
  if (!cells.length) return [Infinity]
  return Array.from(cells, style => {
    const base = bases[Number(style.getAttribute('xfId'))]?.getAttribute('numFmtId')
    const own = style.getAttribute('numFmtId')
    const inherited = /^(0|false)$/i.test(style.getAttribute('applyNumberFormat') || '')
    return formats.get(Number(inherited ? base ?? own : own ?? base ?? 0))
  })
}

// A conditional number format can override the ordinary cell style. Check
// only the affected B cells, leaving colour rules and other columns alone.
function conditionalAmounts(sheet: Document, styles?: Document) {
  const formats = styles?.querySelectorAll('dxfs > dxf')
  const ranges: [number, number][] = []
  for (const group of sheet.querySelectorAll('conditionalFormatting')) {
    const numeric = Array.from(group.querySelectorAll('cfRule')).some(rule => {
      const id = rule.getAttribute('dxfId')
      return rule.querySelector('numFmt') || (id !== null && formats?.[Number(id)]?.querySelector('numFmt'))
    })
    if (!numeric) continue
    const refs = group.getAttribute('sqref') || group.querySelector('sqref')?.textContent || ''
    for (const ref of refs.trim().toUpperCase().replace(/\$/g, '').split(/\s+/)) {
      const range = /^([A-Z]+)(\d+)?(?::([A-Z]+)(\d+)?)?$/.exec(ref)
      if (!range) throw new Error(malformed)
      if ((range[1] === 'A' || range[1] === 'B') && (range[3] || range[1]) !== 'A') {
        ranges.push([Number(range[2] || 1), Number(range[4] || range[2] || Infinity)])
      }
    }
  }
  return ranges
}

async function readSheet(bytes: Uint8Array) {
  const { files, xml } = workbook(bytes)
  const sheets = (await xml('xl/workbook.xml')).querySelectorAll('sheets > sheet')
  if (sheets.length !== 1) throw new Error('请单独保存要转账的工作表，或复制所需行粘贴')
  const hidden = '工作表有隐藏明细，请核对后删除或取消隐藏'
  if (/^(hidden|veryHidden)$/i.test(sheets[0].getAttribute('state') || '')) throw new Error(hidden)
  const id = sheets[0].getAttribute('r:id')
  const relations = await xml('xl/_rels/workbook.xml.rels')
  const path = Array.from(relations.querySelectorAll('Relationship')).find(entry => entry.getAttribute('Id') === id)?.getAttribute('Target')
  if (!id || !path || !/^(?:\/xl\/)?worksheets\/[^/]+\.xml$/.test(path)) throw new Error(malformed)
  const sheet = await xml(path.startsWith('/') ? path.slice(1) : 'xl/' + path)
  if (sheet.querySelector('f')) throw new Error('清单含公式，请先复制并粘贴为值')
  const defaultHidden = sheet.querySelector('sheetFormatPr')?.getAttribute('zeroHeight') || ''
  const styles = files.has('xl/styles.xml') ? await xml('xl/styles.xml') : undefined
  const precision = amountPrecisions(styles)
  const conditional = conditionalAmounts(sheet, styles)
  const hiddenColumns = new Set<number>()
  let amountStyle: string | null = null
  for (const column of sheet.querySelectorAll('cols > col')) {
    const min = Number(column.getAttribute('min')), max = Number(column.getAttribute('max'))
    if (min <= 2 && max >= 2) amountStyle = column.getAttribute('style')
    if (/^(1|true)$/i.test(column.getAttribute('hidden') || '') || Number(column.getAttribute('width') ?? 1) === 0) {
      for (let i = 1; i <= 3; i++) if (min <= i && i <= max) hiddenColumns.add(i)
    }
  }
  const stringValue = (el: Element) => Array.from(el.querySelectorAll('si > t, is > t, r > t'), node => node.textContent).join('')
  const strings = files.has('xl/sharedStrings.xml')
    ? Array.from((await xml('xl/sharedStrings.xml')).querySelectorAll('si'), stringValue) : []
  const lines: string[] = []
  let length = 0
  for (const row of sheet.querySelectorAll('sheetData > row')) {
    const values = ['', '', '']
    for (const cell of row.querySelectorAll('c')) {
      const column = cell.getAttribute('r')?.replace(/\d+$/, '') || ''
      const type = cell.getAttribute('t') || 'n'
      let text = cell.querySelector('v')?.textContent ?? ''
      if (type === 'inlineStr') text = stringValue(cell)
      if (!text) continue
      if (type === 's') text = strings[Number(text)]
      if (!['n', 's', 'inlineStr', 'str'].includes(type) || typeof text !== 'string' || /[\t\r\n]/.test(text)) {
        throw new Error('请将收款地址、金额和备注保存为单行文本')
      }
      if (!/^[A-C]$/.test(column)) throw new Error('请仅保留地址、金额、备注三列')
      const index = column.charCodeAt(0) - 65
      if (hiddenColumns.has(index + 1)) throw new Error(hidden)
      if (column === 'B' && type === 'n') {
        const style = cell.getAttribute('s') ?? row.getAttribute('s') ?? amountStyle ?? '0'
        const places = precision[Number(style)]
        const fraction = text.trim().split('.')[1] || ''
        const number = Number(cell.getAttribute('r')?.slice(1))
        if (places === undefined || /[1-9]/.test(fraction.slice(places)) || conditional.some(([first, last]) => first <= number && number <= last)) {
          throw new Error(`请将 ${cell.getAttribute('r')} 的金额核对后保存为完整的十进制文本，避免日期、百分比或舍入造成误付`)
        }
      }
      if (values[index]) throw new Error(malformed)
      values[index] = text
    }
    if (values.every(value => !value)) continue
    const rowHidden = row.getAttribute('hidden') ?? defaultHidden
    if (/^(1|true)$/i.test(rowHidden) || Number(row.getAttribute('ht') ?? 1) === 0) throw new Error(hidden)
    const line = csvRow(values)
    length += line.length
    if (length > maxFile || lines.length > batchLimit) throw new Error('清单过大，请拆分任务')
    lines.push(line)
  }
  return lines.join('\n')
}

export async function readBatchFile(file: File) {
  if (file.size > maxFile) throw new Error('请选择 4 MB 以内的清单文件')
  const bytes = new Uint8Array(await file.arrayBuffer())
  try {
    if (/\.xlsx$/i.test(file.name)) return await readSheet(bytes)
    if (/\.(?:csv|tsv|txt)$/i.test(file.name)) return utf8.decode(bytes)
    throw new Error('请选择 XLSX 或 UTF-8 CSV、TSV、TXT 文件')
  } catch (err) {
    if (err instanceof TypeError || err instanceof RangeError) throw new Error(malformed)
    throw err
  }
}
