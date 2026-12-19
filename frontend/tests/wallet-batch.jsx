import React from 'react'
import { createRoot } from 'react-dom/client'
import { BatchTasks } from '../src/wallet/BatchTasks'
import { parseRecipients, exportResult, rentalBudget, totalAmount } from '../src/wallet/BatchRows'
import { readBatchFile } from '../src/wallet/BatchWorkbook'
import '../src/crystal.css'
import '../src/wallet/wallet.css'

const addr = '0x' + '11'.repeat(20)
const peer = '0x' + '22'.repeat(20)
const owner = '0x' + '33'.repeat(20)
const chain = { ID: 'bsc', Name: 'BSC', Native: 'BNB', Tron: false }
const wallet = { Open: { ID: 'fixture', Name: '测试钱包' }, Number: 1, Network: 'bsc', RouteID: 'local', RouteState: 'ready', PINSet: true }
const check = (condition, label) => { if (!condition) throw new Error(label) }
const wait = async test => {
  for (let i = 0; i < 150; i++) {
    if (test()) return
    await new Promise(resolve => setTimeout(resolve, 12))
  }
  throw new Error('等待界面超时 ' + document.body.innerText.slice(-800))
}
const button = (name, parent = document) => [...parent.querySelectorAll('button')].find(b => b.textContent.trim() === name)
function press(name, parent) {
  const element = button(name, parent)
  check(element && !element.disabled, '操作不可用 ' + name)
  element.click()
}
function fill(selector, text) {
  const field = document.querySelector(selector)
  check(field, '缺少输入框 ' + selector)
  const prototype = field instanceof HTMLTextAreaElement ? HTMLTextAreaElement.prototype : HTMLInputElement.prototype
  Object.getOwnPropertyDescriptor(prototype, 'value').set.call(field, text)
  field.dispatchEvent(new Event('input', { bubbles: true }))
}
const dlg = () => document.querySelector('[role="dialog"]:not(.batch-window)')
const entries = () => document.querySelectorAll('.batch-rows tr[data-selected]')

async function checkTaskScroll(root, base) {
  const rows = Array.from({ length: 36 }, (_, i) => ({ To: addr, Amount: '1', State: 'waiting', Note: '收款人 ' + i }))
  const tasks = Array.from({ length: 32 }, (_, i) => ({ ...base, Name: '清单 ' + i, ID: 'id-' + i, State: 'draft', Rows: rows, Total: '36' }))
  root.render(<BatchTasks key="scroll" wallet={wallet} network={chain} request={async () => tasks} />)
  const list = () => document.querySelector('.batch-list-scroll')
  const rowsPane = () => document.querySelector('.batch-rows-scroll')
  function scroll(element) {
    element.scrollTop = element.scrollHeight
    check(element.scrollTop > 0 && element.offsetWidth - element.clientWidth >= 10, '清单缺少独立的滚动条')
  }
  await wait(() => button('清单 31'))
  scroll(list())
  const last = list().scrollTop
  press('清单 31')
  await wait(() => entries().length === 20)
  const pager = document.querySelector('[aria-label="付款明细分页"]')
  const top = pager.offsetTop
  scroll(rowsPane())
  check(pager.offsetTop === top, '分页栏随明细滚动')
  press('下一页', pager)
  await wait(() => entries().length === 16)
  check(rowsPane().scrollTop === 0, '翻页后明细未回到顶部')
  press('核对并开始')
  await wait(dlg)
  scroll(dlg().querySelector('.batch-review'))
  press('取消', dlg())
  await wait(() => !dlg())
  check(entries().length === 16, '关闭授权页丢失明细页码')
  press('返回列表')
  await wait(list)
  check(list().scrollTop === last, '返回列表丢失原位置')
  fill('[aria-label="搜索任务名称"]', '清单 23')
  await wait(() => document.querySelectorAll('.batch-list tbody tr').length === 1 && button('清单 23'))
  press('新建任务')
  await wait(dlg)
  fill('#batch-text', rows.map(row => row.To + ',1').join('\n'))
  scroll(dlg().querySelector('#batch-text'))
  press('取消', dlg())
  await wait(() => !dlg())
}

async function checkEstimateRecovery(root, wallet, network, base) {
  const legacy = { ...base, Name: '旧版暂停任务', Message: '代币合约模拟执行失败' }
  const retry = { ...legacy, ID: 'retry', Name: '仅重试失败项', Rows: [{ ...base.Rows[1], State: 'failed' }] }
  const failure = '第 1 笔，租金已付，USDT 转账模拟回滚（REVERT）'
  let estimates = 0
  async function request(action, q) {
    if (action === 'batch-list') return [legacy, retry]
    check(action === 'batch-estimate' && q.TaskID === legacy.ID && !q.PIN, '复查只能估算原任务')
    if (++estimates === 2) throw Error(failure)
    return { Count: 1, Fee: estimates + ' TRX', Energy: 65000, Note: '沿用原租单' }
  }
  root.render(<BatchTasks key="estimate" wallet={wallet} network={network} request={request} focusID={legacy.ID} />)
  const overview = () => document.querySelector('.batch-overview')
  await wait(() => overview()?.innerText.includes(legacy.Message))
  check(overview().innerText.includes('上次暂停原因') && overview().innerText.includes('复查下一笔'), '旧版模拟错误缺少复查提示')
  press('估算费用')
  await wait(() => overview().innerText.includes('下一笔网络费上限 1 TRX'))
  press('估算费用')
  await wait(() => overview().querySelector('[role="alert"]')?.innerText.includes(failure))
  check(!overview().innerText.includes('上限 1 TRX') && overview().innerText.includes(legacy.Message), '估算失败后残留旧报价或丢失暂停原因')
  press('估算费用')
  await wait(() => overview().innerText.includes('下一笔网络费上限 3 TRX'))
  check(!overview().innerText.includes(failure) && overview().innerText.includes(legacy.Message), '重新估算后错误提示未更新')
  press('返回列表')
  await wait(() => button(retry.Name))
  press(retry.Name)
  await wait(() => button('重试失败项'))
  check(!button('估算费用') && !overview().innerText.includes('复查下一笔') && !overview().innerText.includes('上限 3 TRX'), '仅重试失败项时提示了不可用的估算操作')
}

async function checkTronFees(root, wallet, network, base) {
  const [first, second] = base.Rows
  const legacy = {
    ...base, ID: 'legacy-fees', Total: '4.25', FeeLimit: '20', FeeUsed: '13.700001', FeeReview: true,
    FeePaid: '0', FeeReserved: '13.700001', RentalPaid: '2.2', Message: '本次签名将超出任务网络费用上限，已暂停',
    Rows: [{ ...first, State: 'confirmed', Hash: 'first', Fee: '13.700001' }, second,
      { To: 'T' + '8'.repeat(33), Amount: '1', State: 'waiting' }],
  }
  const pending = {
    ...legacy, Revision: legacy.Revision + 1, Message: '', PendingHash: 'second', FeeReview: false,
    FeePaid: '0.031001', FeeReserved: '13.4', FeeUsed: '13.431001', RentalPaid: '4.4',
    Rows: [legacy.Rows[0], { ...second, State: 'sending', Hash: 'second', RentalHash: 'rent-2' }, legacy.Rows[2]],
  }
  const note = '含 USDT 转账和租金交易的网络费，租金另计 2.2 TRX'
  let approval
  async function request(action, q) {
    if (action === 'batch-list') return [legacy]
    if (action === 'batch-estimate') return { Count: 1, Fee: '13.71 TRX', Energy: 65000, Note: note }
    if (action === 'batch-start') {
      approval = q
      return pending
    }
    if (action === 'batch-check') return {
      ...pending, Revision: pending.Revision + 1, PendingHash: '', FeePaid: '0.032001', FeeUsed: '0.032001', FeeReserved: '0',
      Rows: [pending.Rows[0], { ...pending.Rows[1], State: 'confirmed' }, pending.Rows[2]],
    }
    throw new Error('未预期的命令 ' + action)
  }
  function checkReview(parent) {
    const fees = parent.querySelector('.batch-fees')
    const container = parent.querySelector('.batch-toolbar, .wizard-body')
    check(fees.innerText.includes('已付租金 2.2 TRX') && fees.innerText.includes('已结算网络费 0 TRX') &&
      fees.innerText.includes('待核实预留 13.700001 TRX') && parent.innerText.includes('待补核'), '旧任务费用或补核提示错误')
    check(container.scrollWidth <= parent.clientWidth && fees.scrollWidth <= fees.clientWidth, '窄窗口的费用明细溢出')
  }
  root.render(<BatchTasks key="legacy-fees" wallet={wallet} network={network} request={request} focusID={legacy.ID} />)
  await wait(() => button('继续任务') && document.querySelector('.batch-fees')?.innerText.includes('13.700001'))
  const panel = document.querySelector('.batch-tasks')
  panel.style.width = '360px'
  checkReview(panel)
  check(panel.innerText.includes('已确认 1 / 3 笔') && panel.innerText.includes('网络费累计上限 20 TRX') &&
    panel.innerText.includes('上次暂停原因'), '旧任务的进度、上限或暂停信息有误')
  entries()[0].click()
  await wait(() => panel.innerText.includes('最近一次签名网络费上限　13.700001 TRX'))
  press('估算费用')
  await wait(() => panel.innerText.includes(note))
  check(panel.innerText.includes('下一笔网络费上限 13.71 TRX'), '下一笔估算未使用后台合并上限')
  press('继续任务')
  await wait(dlg)
  dlg().style.width = '360px'
  checkReview(dlg())
  check(dlg().innerText.includes('2.2 × 2 笔') && dlg().innerText.includes('自动核对历史回执') && dlg().innerText.includes('释放多余预留') &&
    dlg().querySelector('input[inputmode="decimal"]').value === '20', '继续任务应按原累计上限核对剩余明细')
  fill('.wallet-pin', '123456')
  press('确认并执行', dlg())
  await wait(() => button('核验原交易'))
  check(approval.Amount === '20' && approval.Revision === legacy.Revision, '确认时自动修改了累计上限或任务版本')
  check(panel.innerText.includes('已结算网络费 0.031001 TRX') && panel.innerText.includes('待核实预留 13.4 TRX') &&
    panel.innerText.includes('已付租金 4.4 TRX') && !panel.innerText.includes('待补核'), '补核后混淆了实付与预留')
  check(!button('核对资源消耗'), '任务有待核实交易时应先核验原交易')
  press('核验原交易')
  await wait(() => panel.innerText.includes('已确认 2 / 3 笔'))
  check(panel.innerText.includes('已结算网络费 0.032001 TRX') && panel.innerText.includes('待核实预留 0 TRX'), '核验后预留未释放')

  const completed = {
    ...legacy, ID: 'completed-fees', State: 'completed', Message: '', RentalPaid: '6.6',
    Rows: legacy.Rows.map(row => ({ ...row, State: 'confirmed' })),
  }
  const unresolved = { ...pending, Name: '待查原交易', FeeReview: true }
  let checks = 0
  async function review(action, q) {
    if (action === 'batch-list') return [completed, unresolved]
    check(action === 'batch-check' && q.TaskID === completed.ID && !('PIN' in q) && !('Amount' in q), '补核费用应只查询本任务回执')
    checks++
    if (checks === 1) return { ...completed, Revision: completed.Revision + 1, FeeReserved: '6', FeeUsed: '6.01', FeePaid: '0.01' }
    return { ...completed, Revision: completed.Revision + 2, FeeReserved: '0', FeeUsed: '0.02', FeePaid: '0.02', FeeReview: false }
  }
  root.render(<BatchTasks key="completed-fees" wallet={{ ...wallet, PINSet: false }} network={network} request={review} />)
  await wait(() => document.querySelector('.batch-list')?.innerText.includes('网络费待补核'))
  press(unresolved.Name)
  await wait(() => button('核验原交易'))
  check(!button('核对网络费'), '待核实交易应优先核验原交易')
  press('返回列表')
  await wait(() => button(completed.Name))
  press(completed.Name)
  await wait(() => button('核对网络费'))
  press('核对网络费')
  await wait(() => document.body.innerText.includes('待核实预留 6 TRX'))
  check(!dlg() && document.body.innerText.includes('待补核'), '分批核对中应保留补核提示')
  press('核对网络费')
  await wait(() => document.body.innerText.includes('已结算网络费 0.02 TRX'))
  check(checks === 2 && !button('核对网络费') && !document.body.innerText.includes('待补核'), '已完成的旧任务应可分批补核至结束')
}

async function checkTronResources(root, wallet, network, base) {
  const free = { EnergyTotal: 65000, EnergyUsed: 64000, OriginEnergy: 1000, EnergyFee: '0', BandwidthFee: '0.345' }
  const first = { ...base.Rows[0], State: 'confirmed', Hash: 'paid', RentalFee: '0.000001', TransferFee: '0.345', Resources: free }
  const second = { ...base.Rows[1], State: 'confirmed', Amount: '15', Hash: 'legacy-transfer', RentalHash: 'rent-2',
    Fee: '13.7', RentalFee: '0', TransferFee: '6.5' }
  const task = { ...base, State: 'completed', Rows: [first, second], Total: '16.25', FeePaid: '6.845001', FeeReserved: '0', RentalPaid: '4.4' }
  async function request(action, q) {
    if (action === 'batch-list') return [task]
    check(action === 'batch-resources' && q.ID === wallet.Open.ID && q.Number === wallet.Number && q.Network === network.ID &&
      q.TaskID === task.ID && q.Offset === 1 && !('PIN' in q) && !('Amount' in q), '核对资源消耗应按原明细序号查询，无需签名')
    const Resources = { EnergyTotal: 65000, EnergyUsed: 0, OriginEnergy: 0, EnergyFee: '6.5', BandwidthFee: '0' }
    return { ...task, Revision: task.Revision + 1, Rows: [first, { ...second, Resources }] }
  }
  const render = RouteState => root.render(<BatchTasks key="resources" wallet={{ ...wallet, RouteState, PINSet: false }}
    network={network} request={request} focusID={task.ID} />)
  render('offline')
  await wait(() => entries().length === 2)
  const panel = document.querySelector('.batch-tasks')
  panel.style.width = '360px'
  const detail = () => panel.querySelector('.batch-expanded')?.innerText || ''
  entries()[0].click()
  await wait(() => detail().includes('未额外燃烧 TRX'))
  check(detail().includes('本次实付 2.545001 TRX') && detail().includes('带宽费 0.345 TRX') && detail().includes('账户用量 64,000') &&
    detail().includes('合约分摊 1,000') && detail().includes('总能量消耗 65,000'), '未区分账户能量、合约分摊和带宽费用')
  fill('.batch-search', 'legacy-transfer')
  await wait(() => entries().length === 1)
  entries()[0].click()
  await wait(() => detail().includes('本次实付 8.7 TRX'))
  check(!button('核对资源消耗') && !detail().includes('能量费') && detail().includes('租金交易网络费 0 TRX') &&
    detail().includes('USDT 转账网络费 6.5 TRX') && detail().includes('上限　13.7 TRX'), '离线旧记录应区分结算金额、签名上限和未知明细')
  render('ready')
  await wait(() => button('核对资源消耗'))
  press('核对资源消耗')
  await wait(() => detail().includes('能量费 6.5 TRX'))
  check(!dlg() && !button('核对资源消耗') && detail().includes('本次实付 8.7 TRX') && detail().includes('带宽费 0 TRX') &&
    detail().includes('（额外燃烧 TRX）') && panel.scrollWidth <= panel.clientWidth, '核对后重复计费、丢失零费用或窄窗口明细溢出')
}

// Build a small workbook in-memory. Exercise both shared and inline cells without a binary fixture.
async function spreadsheet({ columns = '', row = '', amount = '1.25', style = '', styles = '', rules = '', inline = '' } = {}) {
  const parts = {
    'xl/workbook.xml': '<workbook xmlns:r="urn:fixture"><sheets><sheet r:id="sheet1"/></sheets></workbook>',
    'xl/_rels/workbook.xml.rels': '<Relationships><Relationship Id="sheet1" Target="worksheets/sheet1.xml"/></Relationships>',
    'xl/sharedStrings.xml': `<sst><si><t>${peer}</t><rPh sb="0" eb="1"><t>0</t></rPh></si></sst>`,
    'xl/worksheets/sheet1.xml': `<worksheet>${columns}<sheetData><row ${row}><c r="A1" t="s"><v>0</v></c><c r="B1" ${style}>${inline || `<v>${amount}</v>`}</c><c r="C1" t="inlineStr"><is><t>甲,乙</t></is></c></row></sheetData>${rules}</worksheet>`,
  }
  if (styles) parts['xl/styles.xml'] = `<styleSheet>${styles}</styleSheet>`
  const records = [], directory = []
  let offset = 0
  for (const [path, text] of Object.entries(parts)) {
    const name = new TextEncoder().encode(path), data = new TextEncoder().encode(text)
    const stream = new Blob([data]).stream().pipeThrough(new CompressionStream('deflate-raw'))
    const packed = await new Response(stream).arrayBuffer()
    let crc = -1
    for (const byte of data) {
      crc ^= byte
      for (let j = 0; j < 8; j++) crc = crc & 1 ? (crc >>> 1) ^ 0xedb88320 : crc >>> 1
    }
    const file = new DataView(new ArrayBuffer(30)), entry = new DataView(new ArrayBuffer(46))
    file.setUint32(0, 0x04034b50, true)
    file.setUint16(8, 8, true)
    file.setUint32(14, ~crc, true)
    file.setUint32(18, packed.byteLength, true)
    file.setUint32(22, data.byteLength, true)
    file.setUint16(26, name.length, true)
    entry.setUint32(0, 0x02014b50, true)
    new Uint8Array(entry.buffer, 6).set(new Uint8Array(file.buffer, 4))
    entry.setUint32(42, offset, true)
    records.push(file, name, packed)
    directory.push(entry, name)
    offset += 30 + name.length + packed.byteLength
  }
  const end = new DataView(new ArrayBuffer(22))
  end.setUint32(0, 0x06054b50, true)
  end.setUint16(10, Object.keys(parts).length, true)
  end.setUint32(16, offset, true)
  return new File([...records, ...directory, end], 'fixture.xlsx')
}

export async function run() {
  const passed = []
  const data = `收款地址,金额,备注\r\n${addr},0.000000000000000001,"甲,乙"\r\n${peer},1,=1+1\r\n${addr},1,重复`
  const input = parseRecipients(data, null, false)
  check(!input.errors.length && input.duplicates.length === 1 && input.rows[0].Note === '甲,乙', 'CSV 列或重复地址处理错误')
  check(input.total === '2.000000000000000001' && rentalBudget('1.000001', 1000) === '1000.001', '小数精度丢失')
  check(parseRecipients(`${addr}\t2\t甲\n${peer}`, '1.2345', false).total === '2.469', '统一金额错误')
  check(parseRecipients(`地址\n${addr}\n${peer}`, '1.25', false).total === '2.5', '单列地址统一付款错误')
  check(parseRecipients(`address,amount,note\n${addr},2,"1001"`, null, false).rows[0].Note === '1001', '数字备注丢失')
  check(parseRecipients(`${addr},2,"1001"`, null, false).total === '2', '带引号的数字备注被误读')
  check(parseRecipients(`${addr}\t1.234\t56`, null, false).total === '1.234', 'TSV 数字备注被误读')
  check(parseRecipients(`${addr},1.234,"56"`, null, false).rows[0].Note === '56', '显式数字备注被误读')
  for (const text of [
    `收款地址,备注,金额\n${addr},1001,2.5`, `address\tid\tamount\n${addr}\t1001\t2.5`,
    `地址,金额\n${addr},1,000`, `to,amount\n${addr},1,25`, `${addr},1,000.25`, `${addr},1.234,56`,
    `地址,金额,备注\n${addr},1,000.25`, `地址,金额,备注\n${addr},1,25`,
    `address,amount,note\n${addr},2,1001`, `地址,金额,备注\n${addr},1.234,567890`, `地址,金额,备注\n${addr},1,234567`,
  ]) check(parseRecipients(text, null, false).errors.length, '错误列序或含糊金额不应通过 ' + text)
  check(parseRecipients(`${addr},-1`, null, false).errors.length, '负金额不应通过')
  check(parseRecipients(`${addr},1e5`, null, false).errors.length, '科学计数不应通过')
  check(parseRecipients(`T${'1'.repeat(33)},0.0000001`, null, true).errors.length, 'TRON 小数精度不应通过')
  check(parseRecipients(`\t${peer}\t10`, null, false).errors.length, '空首列不应被跳过')
  check(parseRecipients(Array(1001).fill(addr + ',1').join('\n'), null, false).errors.length, '超长清单不应通过')
  check(await readBatchFile(new File([data], 'fixture.csv')) === data, 'CSV 文件读取错误')
  check(exportResult({ Rows: input.rows }).includes("'=1+1"), '导出备注应避免被解释为公式')
  const sheet = parseRecipients(await readBatchFile(await spreadsheet()), null, false)
  check(sheet.total === '1.25' && sheet.rows[0].To === peer && sheet.rows[0].Note === '甲,乙', '工作表地址或金额解析错误')
  const styles = '<numFmts><numFmt numFmtId="164" formatCode="0.000000"/><numFmt numFmtId="165" formatCode="yyyy-mm-dd"/></numFmts>' +
    '<cellXfs><xf numFmtId="0"/><xf numFmtId="14"/><xf numFmtId="10"/><xf numFmtId="2"/><xf numFmtId="164"/><xf numFmtId="165"/></cellXfs>' +
    '<dxfs><dxf><numFmt numFmtId="10" formatCode="0.00%"/></dxf><dxf><font><b/></font></dxf></dxfs>'
  const conditional = (range, index = 0) => `<conditionalFormatting sqref="${range}"><cfRule type="cellIs" dxfId="${index}" priority="1" operator="greaterThan"><formula>0</formula></cfRule></conditionalFormatting>`
  const inline = '<is><r><t>1</t></r><r><t>.25</t></r><rPh sb="0" eb="1"><t>0</t></rPh></is>'
  for (const options of [{ inline, style: 't="inlineStr"' }, { rules: conditional('B2:B4 C1') }, { rules: conditional('B1', 1) }]) {
    const parsed = parseRecipients(await readBatchFile(await spreadsheet({ styles, ...options })), null, false)
    check(!parsed.errors.length && parsed.rows[0].Amount === '1.25', '注音或无关条件格式影响了金额')
  }
  for (const [style, amount] of [['s="3"', '1.25'], ['s="4"', '2.000001'], ['', '0.000000000000000001']]) {
    const input = parseRecipients(await readBatchFile(await spreadsheet({ styles, style, amount })), null, false)
    check(!input.errors.length && input.total === amount, '小数格式丢失原始金额 ' + amount)
  }
  for (const [options, message] of [
    [{ row: 'hidden="true"' }, '隐藏'],
    [{ columns: '<sheetFormatPr zeroHeight="1"/>' }, '隐藏'],
    [{ columns: '<cols><col min="2" max="3" hidden="1"/></cols>' }, '隐藏'],
    [{ style: 's="1"', amount: '45659' }, 'B1'],
    [{ style: 's="2"', amount: '0.25' }, 'B1'],
    [{ style: 's="3"', amount: '1.251' }, 'B1'],
    [{ rules: conditional('B1'), amount: '0.25' }, 'B1'],
    [{ rules: conditional('C3 $A$1:$C$2'), amount: '0.25' }, 'B1'],
    [{ style: 's="5"', amount: '45659' }, 'B1'],
    [{ columns: '<cols><col min="2" max="2" style="2"/></cols>' }, 'B1'],
  ]) {
    let error = ''
    try { await readBatchFile(await spreadsheet({ styles, ...options })) } catch (err) { error = err.message }
    check(error.includes(message), '未提示隐藏明细或金额格式 ' + JSON.stringify(options))
  }
  passed.push('recipient header order, ambiguous separators, hidden worksheet cells and exact numeric formats')
  passed.push('exact amounts, duplicates, CSV import/escaping, XLSX shared and inline cells, row limits, formula-safe export')

  let task, history, lastAction, approved = 0
  async function request(action, q) {
    check(q.ID === wallet.Open.ID && q.Number === 1 && q.Network === chain.ID, '操作范围错误')
    lastAction = action
    if (action === 'batch-list') return task ? [task] : []
    if (action === 'batch-create') {
      check(q.Batch.Mode === 'direct' && q.Batch.FeeLimit === '0.004', '草稿字段丢失')
      task = { ...q.Batch, ID: 'fixture-task', Name: q.Name, Network: chain.ID, RouteID: wallet.RouteID, From: owner,
        Rows: q.Batch.Rows.map(row => ({ ...row, State: 'waiting' })), State: 'draft', Created: Date.now(),
        Total: totalAmount(q.Batch.Rows), Revision: 1 }
      return task
    }
    check(q.TaskID === task.ID, '任务编号错误')
    if (action === 'batch-estimate') return { Count: 1, Fee: '0.00001 BNB', Energy: 0, Note: '首笔交易费用上限' }
    if (action === 'batch-start' || action === 'batch-retry') {
      check(q.Revision === task.Revision && q.PIN?.length === 6, '未附带确认的版本和 PIN')
      check(q.Amount === (approved ? '0.009' : '0.004'), '新签名未带入重新确认的网络费用上限')
      approved++
      return (task = { ...task, State: 'running', Revision: task.Revision + 1 })
    }
    check(!q.PIN, '非签名命令含 PIN')
    if (action === 'batch-pause') {
      const [a, b, c] = task.Rows
      return (task = { ...task, State: 'paused', Revision: 3, PendingHash: 'pending',
        Rows: [{ ...a, State: 'confirmed' }, { ...b, State: 'failed' }, { ...c, State: 'sending', Hash: 'pending' }] })
    }
    if (action === 'batch-check') {
      const [a, b, c] = task.Rows
      return (task = { ...task, Revision: 4, PendingHash: '', Rows: [a, b, { ...c, State: 'confirmed' }] })
    }
    if (action === 'batch-stop') return (task = { ...task, State: 'stopped', Revision: 6 })
    throw new Error('未预期的命令 ' + action)
  }
  const root = createRoot(document.getElementById('root'))
  root.render(<React.StrictMode><BatchTasks wallet={wallet} network={chain} request={request} onUpdate={() => {}} onHistory={hash => { history = hash }} /></React.StrictMode>)
  await wait(() => button('新建任务') && !button('新建任务').disabled)
  press('新建任务')
  await wait(dlg)
  fill('#batch-draft input[placeholder^="例如"]', '测试任务')
  fill('#batch-text', data)
  fill('#batch-draft input[inputmode="decimal"]', '0.004')
  await wait(() => button('保存草稿')?.disabled && document.body.innerText.includes('地址重复'))
  document.querySelector('.batch-caution input').click()
  await wait(() => !button('保存草稿').disabled)
  press('保存草稿')
  await wait(() => button('核对并开始'))
  check(task.Total === input.total && entries().length === 3, '草稿明细错误')
  press('估算费用')
  await wait(() => document.body.innerText.includes('0.00001 BNB'))
  press('核对并开始')
  await wait(dlg)
  check(dlg().innerText.includes(input.total) && dlg().innerText.includes(owner), '审批未展示总额和付款地址')
  check(dlg().innerText.includes('网络费已预留 0 / 0.004 BNB') && !document.querySelector('.batch-fees'), 'BSC 预留显示错误')
  fill('.wallet-pin', '123456')
  press('确认并执行', dlg())
  await wait(() => button('暂停任务'))
  press('暂停任务')
  await wait(() => button('核验原交易'))
  check(!button('重试失败项') && !button('继续任务'), '未决交易允许重复付款')
  press('查看原交易')
  check(history === 'pending', '原交易跳转错误')
  press('核验原交易')
  await wait(() => button('重试失败项'))
  check(!button('继续任务'), '已无待付明细')
  const filter = document.querySelector('[aria-label="筛选付款状态"]')
  filter.value = 'failed'
  filter.dispatchEvent(new Event('change', { bubbles: true }))
  await wait(() => entries().length === 1)
  press('重试失败项')
  await wait(dlg)
  check(dlg().querySelectorAll('tbody tr').length === 1 && dlg().innerText.includes(peer), '重试范围包含已成功项')
  fill('.wallet-pin', '123456')
  fill('#batch-approve input[inputmode="decimal"]', '0.009')
  await wait(() => !dlg().querySelector('.wallet-pin').value)
  fill('.wallet-pin', '123456')
  press('重试失败项', dlg())
  await wait(() => button('暂停任务'))
  press('终止任务')
  await wait(dlg)
  press('终止任务', dlg())
  await wait(() => !dlg() && document.body.innerText.includes('已终止'))
  check(lastAction === 'batch-stop' && approved === 2, '执行次数错误')
  await checkTaskScroll(root, task)
  passed.push('task modal search, independent scrollbars, fixed pager and return to the previous list position')
  const tron = { ID: 'tron', Name: 'TRON', Native: 'TRX', Tron: true }
  const tronWallet = { ...wallet, Network: 'tron', Rental: { Address: 'T' + '2'.repeat(33), Amount: '2.2' } }
  const tronTask = {
    ...task, ID: 'tron-test', Network: 'tron', From: 'T' + '1'.repeat(33), Mode: 'rent', State: 'paused', FeeLimit: '100',
    RentalAddress: tronWallet.Rental.Address, RentalAmount: tronWallet.Rental.Amount,
    Rows: [{ To: 'T' + '7'.repeat(33), Amount: '1.25', State: 'energy', RentalHash: 'previous-rental' },
      { To: 'T' + '3'.repeat(33), Amount: '2', State: 'waiting' }], Total: '3.25',
  }
  const recover = { ...tronWallet, Rental: undefined, BatchTaskID: tronTask.ID, BatchBusy: true, BatchRentalRestore: tronWallet.Rental }
  let restored
  async function restore(action, q) {
    if (action === 'batch-list') return [tronTask]
    check(action === 'set-rental' && !q.PIN && q.To === tronWallet.Rental.Address && q.Amount === '2.2', '恢复预设超出原租单范围')
    return tronWallet
  }
  root.render(<BatchTasks key="restore" wallet={recover} network={tron} request={restore} focusID={tronTask.ID} onUpdate={view => { restored = view }} />)
  await wait(() => button('恢复任务租用设置'))
  check(button('继续任务').disabled, '未恢复原预设就允许继续')
  press('恢复任务租用设置')
  await wait(dlg)
  check(!dlg().querySelector('input:enabled') && !button('清除预设', dlg()), '恢复时可修改租金或清除预设')
  press('确认恢复', dlg())
  await wait(() => !dlg() && restored === tronWallet)
  passed.push('restoring a paused lease reviews the original preset without signing')
  await checkEstimateRecovery(root, tronWallet, tron, tronTask)
  passed.push('TRON manual estimate failure and recovery keep the previous pause reason separate')
  await checkTronFees(root, tronWallet, tron, tronTask)
  passed.push('TRON 1/3 resume with 20 TRX, next payment estimate, pending and settled costs in narrow views, PIN-free review of completed tasks')
  await checkTronResources(root, tronWallet, tron, tronTask)
  passed.push('TRON signed ceilings, settled rent and transfer fees, energy burn and PIN-free resource checks on filtered rows')
  async function verifyRent(action, q) {
    const [rental, waiting] = tronTask.Rows
    if (action === 'batch-list') return [{ ...tronTask, PendingHash: rental.RentalHash, PendingKind: 'rental',
      Rows: [{ ...rental, State: 'renting' }, waiting] }]
    check(action === 'batch-check' && !('PIN' in q), '核验已签租金时不应请求授权')
    return { ...tronTask, Rows: [{ ...rental, Message: '租金已确认，等待新增委托和可用能量' }, waiting] }
  }
  root.render(<BatchTasks wallet={tronWallet} network={tron} request={verifyRent} focusID={tronTask.ID} />)
  await wait(() => button('核验原交易'))
  press('核验原交易')
  await wait(() => button('继续任务') && entries().length === 2)
  entries()[0].click()
  await wait(() => document.querySelector('.batch-expanded'))
  check(entries()[0].innerText.includes('租金已付') && document.body.innerText.includes('能量检查已暂停') &&
    document.body.innerText.includes('沿用原租单') && !document.body.innerText.includes('等待新增委托'), '手动核验租金后应说明已暂停及如何继续')
  press('继续任务')
  await wait(dlg)
  check(dlg().querySelector('.wallet-pin') && dlg().innerText.includes('2.2 × 1 笔') && dlg().innerText.includes(tronWallet.Rental.Address),
    '继续任务时应授权新付款并排除已付租金')
  press('取消', dlg())
  await wait(() => !dlg())
  const tiers = [
    { Energy: 65000, Amount: '2.100001', Address: 'T' + '4'.repeat(33) },
    { Energy: 130000, Amount: '10.000001', Address: 'T' + '5'.repeat(33) },
    { Energy: 190000, Amount: '9.99', Address: 'T' + '6'.repeat(33) },
  ]
  const tieredWallet = { ...tronWallet, Rental: { ...tronWallet.Rental, Tiers: tiers } }
  const tieredTask = {
    ...tronTask, ID: 'tiered-task', Tiers: tiers, RentalAmount: '10.000001',
    Rows: [{ ...tronTask.Rows[0], RentalAddress: tiers[0].Address, RentalAmount: tiers[0].Amount },
      tronTask.Rows[1], { To: 'T' + '8'.repeat(33), Amount: '1', State: 'failed', RentalHash: 'failed-rental' }],
    Total: '4.25',
  }
  root.render(<BatchTasks key="tiers" wallet={tieredWallet} network={tron} request={async () => [tieredTask]} focusID={tieredTask.ID} />)
  await wait(() => button('复制任务') && document.body.innerText.includes('30.000003 TRX'))
  entries()[0].click()
  await wait(() => document.querySelector('.batch-expanded'))
  const detail = document.querySelector('.batch-expanded').innerText
  check(detail.includes('2.100001 TRX') && detail.includes(tiers[0].Address), '明细遗漏实际签名租金和服务商')
  const exportText = exportResult(tieredTask)
  check(exportText.includes(tiers[0].Amount) && exportText.includes(tiers[0].Address), 'CSV 遗漏租金详情')
  check(!exportText.includes(tieredTask.RentalAddress), '多档租金明细错误回退至单笔服务商')
  press('复制任务')
  await wait(dlg)
  check(dlg().innerText.includes('30.000003 TRX'), '草稿未以最高档单价计算首轮租金上限')
  check(dlg().innerText.includes('单笔签名上限') && dlg().innerText.includes('释放多余预留'), '草稿未说明签名预留与结算')
  press('取消', dlg())
  await wait(() => !dlg())
  check(button('重试失败项')?.disabled, '已付租金等待使用时应先处理原租单')
  for (const action of ['继续任务', '重试失败项']) {
    if (action === '重试失败项') {
      const settled = { ...tieredTask, Rows: [{ ...tieredTask.Rows[0], State: 'confirmed' }, ...tieredTask.Rows.slice(1)] }
      root.render(<BatchTasks key="settled" wallet={tieredWallet} network={tron} request={async () => [settled]} focusID={settled.ID} />)
      await wait(() => button(action) && !button(action).disabled)
    }
    press(action)
    await wait(dlg)
    const review = dlg().innerText
    check(review.includes('10.000001 × 1 笔') && !review.includes(tieredTask.RentalAddress), '本次授权包含错误的套餐或范围')
    for (const tier of tiers) {
      check(review.includes(tier.Energy.toLocaleString('zh-CN')) && review.includes(tier.Amount) && review.includes(tier.Address),
        '审批未完整展示各档的能量、租金和服务商地址')
    }
    press('取消', dlg())
    await wait(() => !dlg())
  }
  passed.push('tiered TRON rent ceilings, retry approval scope, actual signed provider and CSV details')
  const contractTask = { ...task, ID: 'bsc-contract', Mode: 'contract', Contract: '0x' + '44'.repeat(20), State: 'partial' }
  root.render(<BatchTasks wallet={wallet} network={chain} request={async () => [contractTask]} focusID={contractTask.ID} />)
  await wait(() => button('撤销剩余授权'))
  press('撤销剩余授权')
  await wait(dlg)
  check(dlg().innerText.includes(contractTask.Contract) && !dlg().querySelector('table') && dlg().querySelector('.wallet-pin'), '撤销授权范围错误')
  passed.push('resuming TRON reuses a paid rental, BSC revocation reviews the exact distribution contract')
  root.unmount()
  passed.push('draft, estimate, approval, pause, pending lookup, scoped retry, stop and strict-mode remount')
  return passed
}
